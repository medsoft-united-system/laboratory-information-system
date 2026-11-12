package tests

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

const orderID = "11111111-1111-4111-8111-111111111111"
const observationID = "44444444-4444-4444-8444-444444444444"
const apiSecret = "system-test-api-secret"
const accessSecret = "system-test-access-secret"
const refreshSecret = "system-test-refresh-secret"
const diagnosticSecret = "system-test-private-diagnostics"

type fakeHIS struct {
	t                       *testing.T
	server                  *httptest.Server
	mode                    string
	mu                      sync.Mutex
	observation             map[string]any
	posts, reads, refreshes atomic.Int32
	revoked                 atomic.Bool
	gate                    chan struct{}
	gateReads               atomic.Int32
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "Fixtures", "Lab3", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func newHIS(t *testing.T, mode string) *fakeHIS {
	h := &fakeHIS{t: t, mode: mode}
	h.server = httptest.NewTLSServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.server.Close)
	return h
}
func (h *fakeHIS) reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/fhir+json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		h.t.Error(err)
	}
}
func (h *fakeHIS) raw(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "application/fhir+json")
	w.Write(fixture(h.t, name))
}
func (h *fakeHIS) tokens(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(integration.Tokens{Access: accessSecret, Refresh: refreshSecret, AccessExpires: time.Now().Add(time.Hour), RefreshExpires: time.Now().Add(24 * time.Hour)})
}
func (h *fakeHIS) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/service-auth/token" || r.URL.Path == "/api/service-auth/refresh" {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
			h.t.Error("incorrect credential request")
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			h.t.Error("invalid credential JSON")
		}
		if r.URL.Path == "/api/service-auth/token" {
			if body["apiKey"] != apiSecret {
				h.t.Error("incorrect API key")
			}
		} else {
			h.refreshes.Add(1)
			if body["refreshToken"] != refreshSecret {
				h.t.Error("incorrect refresh")
			}
		}
		h.tokens(w)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+accessSecret {
		h.t.Error("missing bearer")
	}
	if r.URL.Path == "/api/testConnection" {
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture(h.t, "test-connection.json"))
		return
	}
	if r.Header.Get("Accept") != "application/fhir+json" {
		h.t.Error("missing FHIR Accept")
	}
	if r.URL.Path == "/fhir/metadata" {
		h.reply(w, 200, map[string]any{"resourceType": "CapabilityStatement", "fhirVersion": "5.0.0"})
		return
	}
	if r.Method == "POST" {
		h.create(w, r)
		return
	}
	if r.Method != "GET" {
		h.t.Error("unexpected medical method")
		http.Error(w, "method", 405)
		return
	}
	h.reads.Add(1)
	if h.revoked.Load() {
		var outcome map[string]any
		json.Unmarshal(fixture(h.t, "operation-outcome-401.json"), &outcome)
		outcome["issue"].([]any)[0].(map[string]any)["diagnostics"] = diagnosticSecret
		h.reply(w, 401, outcome)
		return
	}
	switch r.URL.Path {
	case "/fhir/ServiceRequest":
		var order map[string]any
		json.Unmarshal(fixture(h.t, "service-request-active.json"), &order)
		h.mu.Lock()
		if h.observation != nil {
			order["status"] = "completed"
		}
		h.mu.Unlock()
		entries := []any{}
		if r.URL.Query().Get("status") == order["status"] {
			entries = append(entries, map[string]any{"fullUrl": h.server.URL + "/fhir/ServiceRequest/" + orderID, "search": map[string]any{"mode": "match"}, "resource": order})
		}
		h.reply(w, 200, map[string]any{"resourceType": "Bundle", "type": "searchset", "link": []any{map[string]any{"relation": "self", "url": h.server.URL + r.URL.RequestURI()}}, "entry": entries})
	case "/fhir/ServiceRequest/" + orderID:
		if h.gate != nil {
			if h.gateReads.Add(1) == 2 {
				close(h.gate)
			}
			select {
			case <-h.gate:
			case <-r.Context().Done():
				return
			}
		}
		var order map[string]any
		json.Unmarshal(fixture(h.t, "service-request-active.json"), &order)
		// For the two-operator scenario both clients have already read active.
		h.mu.Lock()
		if h.observation != nil && h.gate == nil {
			order["status"] = "completed"
		}
		h.mu.Unlock()
		h.reply(w, 200, order)
	case "/fhir/Patient/22222222-2222-4222-8222-222222222222":
		h.raw(w, "patient.json")
	case "/fhir/Practitioner/33333333-3333-4333-8333-333333333333":
		h.raw(w, "practitioner.json")
	case "/fhir/Observation":
		if r.URL.Query().Get("based-on") != "ServiceRequest/"+orderID || r.URL.Query().Get("_count") != "20" || len(r.URL.Query()) != 2 {
			h.t.Error("incorrect Observation query")
		}
		entries := []any{}
		h.mu.Lock()
		if h.observation != nil {
			entries = append(entries, map[string]any{"fullUrl": h.server.URL + "/fhir/Observation/" + observationID, "search": map[string]any{"mode": "match"}, "resource": h.observation})
		}
		h.mu.Unlock()
		h.reply(w, 200, map[string]any{"resourceType": "Bundle", "type": "searchset", "link": []any{map[string]any{"relation": "self", "url": h.server.URL + r.URL.RequestURI()}}, "entry": entries})
	default:
		h.t.Errorf("unexpected HIS path: %s", r.URL.Path)
		http.NotFound(w, r)
	}
}
func (h *fakeHIS) create(w http.ResponseWriter, r *http.Request) {
	h.posts.Add(1)
	if r.URL.Path != "/fhir/Observation" || r.Header.Get("Content-Type") != "application/fhir+json" {
		h.t.Error("incorrect medical POST")
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.t.Error(err)
		return
	}
	var observation map[string]any
	if err = json.Unmarshal(body, &observation); err != nil {
		h.t.Error(err)
		return
	}
	if _, ok := observation["id"]; ok {
		h.t.Error("client assigned Observation.id")
	}
	issued, ok := observation["issued"].(string)
	timestamp, parseErr := time.Parse(time.RFC3339Nano, issued)
	if !ok || parseErr != nil || !strings.HasSuffix(issued, "Z") || time.Since(timestamp) > 15*time.Second || timestamp.After(time.Now().Add(time.Second)) {
		h.t.Error("issued was not generated at confirmation")
	}
	if observation["status"] != "final" || observation["valueString"] != "Отрицательно" {
		h.t.Error("incorrect result body")
	}
	if h.revoked.Load() {
		h.reply(w, 401, json.RawMessage(fixture(h.t, "operation-outcome-401.json")))
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.observation != nil {
		h.reply(w, 409, json.RawMessage(fixture(h.t, "operation-outcome-409.json")))
		return
	}
	observation["id"] = observationID
	h.observation = observation
	if h.mode == "disconnect" {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			h.t.Error(err)
			return
		}
		conn.Close()
		return
	}
	w.Header().Set("Location", h.server.URL+"/fhir/Observation/"+observationID)
	h.reply(w, 201, observation)
}
