package hisauth

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/fhirlog"
	"laboratory-information-system/lis/internal/integration"
)

func trusted(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	client, err := New(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestTechnicalContractAndProbe(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/api/service-auth/token", "/api/service-auth/refresh":
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "" {
				t.Error("invalid credential request")
			}
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if r.URL.Path == "/api/service-auth/token" && body["apiKey"] != "opaque-key" {
				t.Error("wrong key")
			}
			if r.URL.Path == "/api/service-auth/refresh" && body["refreshToken"] != "opaque-refresh" {
				t.Error("wrong refresh")
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(integration.Tokens{Access: "bearer", Refresh: "opaque-refresh", AccessExpires: time.Now().Add(time.Hour), RefreshExpires: time.Now().Add(24 * time.Hour)})
		case "/api/testConnection":
			if r.Header.Get("Authorization") != "Bearer bearer" {
				t.Error("probe without bearer")
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"status":"connected","serviceAccountId":"55555555-5555-4555-8555-555555555555","role":"LIS","fhirVersion":"5.0.0"}`))
		case "/fhir/metadata":
			if r.Header.Get("Accept") != "application/fhir+json" {
				t.Error("wrong FHIR accept")
			}
			w.Header().Set("Content-Type", "application/fhir+json")
			w.Write([]byte(`{"resourceType":"CapabilityStatement","fhirVersion":"5.0.0"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := trusted(t, server)
	journal := fhirlog.New(true)
	client = client.WithJournal(journal)
	origin, _ := integration.ParseOrigin(server.URL + "/fhir")
	tokens, err := client.Token(context.Background(), origin, "opaque-key")
	if err != nil || tokens.Access != "bearer" {
		t.Fatalf("token: %v", err)
	}
	if _, err = client.Refresh(context.Background(), origin, "opaque-refresh"); err != nil {
		t.Fatal(err)
	}
	if err = client.Probe(context.Background(), origin, tokens.Access); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 4 {
		t.Fatalf("calls=%d", calls.Load())
	}
	entries := journal.Snapshot().Entries
	if len(entries) != 1 || !strings.HasSuffix(entries[0].URL, "/fhir/metadata") || !strings.Contains(entries[0].ResponseBody.Text, "CapabilityStatement") {
		t.Fatal("journal omitted metadata or captured technical credentials")
	}
	raw, _ := json.Marshal(entries)
	for _, secret := range []string{"opaque-key", "opaque-refresh", "bearer"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("technical credentials retained by journal")
		}
	}
}

func TestTLSRedirectAndErrorBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		trust  bool
	}{
		{"untrusted CA", 200, `{}`, false},
		{"redirect", 307, `{}`, true},
		{"reflected secret", 401, `{"message":"opaque-secret"}`, true},
		{"malformed", 200, `{"accessToken":"opaque-secret"`, true},
		{"too large", 200, strings.Repeat("x", (4<<20)+1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", "/must-not-follow")
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, _ := New(nil)
			if tc.trust {
				client = trusted(t, server)
			}
			origin, _ := integration.ParseOrigin(server.URL)
			_, err := client.Token(context.Background(), origin, "opaque-secret")
			if err == nil || strings.Contains(err.Error(), "opaque-secret") {
				t.Fatalf("unsafe error: %v", err)
			}
			if tc.trust && calls.Load() != 1 {
				t.Fatalf("automatic retry/redirect: %d", calls.Load())
			}
		})
	}
}

func TestTimeoutDoesNotReplayCredentials(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); <-release }))
	defer server.Close()
	defer close(release)
	client := trusted(t, server)
	origin, _ := integration.ParseOrigin(server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := client.Refresh(ctx, origin, "refresh-secret"); !errors.Is(err, integration.ErrTimeout) || strings.Contains(err.Error(), "refresh-secret") {
		t.Fatalf("timeout: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("refresh count=%d", calls.Load())
	}
}

func TestWrongHostnameIsRejected(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached server with wrong TLS hostname")
	}))
	defer server.Close()
	client := trusted(t, server)
	client.http.Transport.(*http.Transport).TLSClientConfig.ServerName = "wrong-host.invalid"
	origin, _ := integration.ParseOrigin(server.URL)
	if _, err := client.Token(context.Background(), origin, "key"); err == nil || !strings.Contains(err.Error(), "Сертификат") {
		t.Fatalf("hostname verification: %v", err)
	}
}

func TestOpenMetadataDoesNotProveAuthentication(t *testing.T) {
	var metadata atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/testConnection" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		metadata.Add(1)
		w.Header().Set("Content-Type", "application/fhir+json")
		w.Write([]byte(`{"resourceType":"CapabilityStatement","fhirVersion":"5.0.0"}`))
	}))
	defer server.Close()
	client := trusted(t, server)
	origin, _ := integration.ParseOrigin(server.URL)
	if err := client.Probe(context.Background(), origin, "revoked-token"); !errors.Is(err, integration.ErrSessionRejected) {
		t.Fatal("unauthenticated connection accepted")
	}
	if metadata.Load() != 0 {
		t.Fatal("metadata used after authentication failed")
	}
}

func TestTransportFailureReasonsAreSafe(t *testing.T) {
	for _, test := range []struct {
		cause error
		want  integration.ConnectionError
	}{
		{&net.DNSError{Name: "private-key.invalid", Err: "remote-secret", IsNotFound: true}, integration.ErrDNS},
		{context.DeadlineExceeded, integration.ErrTimeout},
		{context.Canceled, integration.ErrCancelled},
		{errors.New("private-key remote-secret"), integration.ErrUnavailable},
	} {
		err := safeTransportError(test.cause)
		if !errors.Is(err, test.want) || strings.Contains(err.Error(), "private-key") || strings.Contains(err.Error(), "remote-secret") {
			t.Fatalf("unsafe or incorrect transport classification: %v", err)
		}
	}
}
