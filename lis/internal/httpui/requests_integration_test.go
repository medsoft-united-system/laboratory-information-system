package httpui

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/fhir"
	"laboratory-information-system/lis/internal/infrastructure/hisauth"
	"laboratory-information-system/lis/internal/infrastructure/hisrequests"
	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

const requestID = "11111111-1111-4111-8111-111111111111"
const nextRequestID = "11111111-1111-4111-8111-111111111112"
const queuePatientID = "22222222-2222-4222-8222-222222222222"
const queueDoctorID = "33333333-3333-4333-8333-333333333333"

type queueTest struct {
	accepted atomic.Pointer[[]byte]
	source   *hisrequests.Source
	handler  http.Handler
	service  *integration.Service
	deps     Dependencies
	medical  atomic.Int32
	posts    atomic.Int32
	calls    atomic.Int32
}

func queueFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "Fixtures", "Lab3", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func setupQueue(t *testing.T, mode string) *queueTest {
	t.Helper()
	test := &queueTest{}
	var base string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		test.calls.Add(1)
		if strings.HasPrefix(r.URL.Path, "/fhir/") {
			test.medical.Add(1)
			if r.Method != "GET" && !strings.HasPrefix(mode, "perform") {
				test.posts.Add(1)
				t.Error("view sent a medical write")
			}
		}
		if r.URL.Path == "/api/service-auth/token" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(integration.Tokens{Access: "queue-access-secret", Refresh: "queue-refresh-secret", AccessExpires: time.Now().Add(time.Hour), RefreshExpires: time.Now().Add(24 * time.Hour)})
			return
		}
		if r.Header.Get("Authorization") != "Bearer queue-access-secret" {
			t.Error("missing service bearer")
		}
		if r.URL.Path == "/api/testConnection" {
			w.Header().Set("Content-Type", "application/json")
			w.Write(queueFixture(t, "test-connection.json"))
			return
		}
		w.Header().Set("Content-Type", "application/fhir+json")
		if r.URL.Path == "/fhir/metadata" {
			w.Write([]byte(`{"resourceType":"CapabilityStatement","fhirVersion":"5.0.0"}`))
			return
		}
		if mode == "offline" {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			connection.Close()
			return
		}
		if mode == "unauthorized" || mode == "forbidden" {
			status := 401
			if mode == "forbidden" {
				status = 403
			}
			w.WriteHeader(status)
			w.Write(queueFixture(t, "operation-outcome-"+map[int]string{401: "401", 403: "403"}[status]+".json"))
			return
		}
		if (mode == "missing patient" && r.URL.Path == "/fhir/Patient/"+queuePatientID) || (mode == "missing doctor" && r.URL.Path == "/fhir/Practitioner/"+queueDoctorID) {
			w.WriteHeader(404)
			w.Write(queueFixture(t, "operation-outcome-404.json"))
			return
		}
		if r.Method == "POST" && r.URL.Path == "/fhir/Observation" && strings.HasPrefix(mode, "perform") {
			test.posts.Add(1)
			if mode == "perform conflict" {
				w.WriteHeader(409)
				w.Write(queueFixture(t, "operation-outcome-409.json"))
				return
			}
			if mode == "perform unknown" {
				w.WriteHeader(500)
				w.Write([]byte("broken response"))
				return
			}
			var observation map[string]any
			if err := json.NewDecoder(r.Body).Decode(&observation); err != nil {
				t.Error(err)
			}
			if _, ok := observation["id"]; ok {
				t.Error("client assigned observation ID")
			}
			observation["id"] = "44444444-4444-4444-8444-444444444444"
			if mode == "perform accepted disconnect" {
				raw, _ := json.Marshal(observation)
				test.accepted.Store(&raw)
				connection, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				connection.Close()
				return
			}
			w.Header().Set("Location", base+"/fhir/Observation/44444444-4444-4444-8444-444444444444")
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(observation)
			return
		}
		var name string
		switch r.URL.Path {
		case "/fhir/ServiceRequest":
			name = "service-requests-page-1.json"
			if r.URL.Query().Get("_cursor") != "" {
				if r.URL.Query().Get("_cursor") != "fixture-page-2" {
					t.Error("cursor changed")
				}
				name = "service-requests-page-2.json"
			}
			if mode == "empty" {
				name = "service-requests-empty.json"
			}
		case "/fhir/ServiceRequest/" + requestID, "/fhir/ServiceRequest/" + nextRequestID:
			name = "service-request-active.json"
			if mode == "completed" || mode == "recover database" || mode == "missing result" || mode == "many results" || test.accepted.Load() != nil {
				name = "service-request-completed.json"
			}
		case "/fhir/Patient/" + queuePatientID:
			name = "patient.json"
		case "/fhir/Practitioner/" + queueDoctorID:
			name = "practitioner.json"
		case "/fhir/Observation":
			name = "observations-found.json"
			if mode == "missing result" || mode == "active empty result" {
				name = "observations-empty.json"
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		raw := bytes.ReplaceAll(queueFixture(t, name), []byte("https://his-api:5201"), []byte(base))
		raw = bytes.ReplaceAll(raw, []byte("_count=1"), []byte("_count=20"))
		if r.URL.Path == "/fhir/ServiceRequest" && r.URL.Query().Get("status") == "completed" {
			raw = bytes.ReplaceAll(raw, []byte(`"status": "active"`), []byte(`"status": "completed"`))
		}
		if strings.HasPrefix(r.URL.Path, "/fhir/ServiceRequest/") && strings.HasSuffix(r.URL.Path, nextRequestID) {
			raw = bytes.ReplaceAll(raw, []byte(requestID), []byte(nextRequestID))
		}
		if mode == "external next" && r.URL.Path == "/fhir/ServiceRequest" {
			raw = bytes.ReplaceAll(raw, []byte(base+"/fhir/ServiceRequest?status=active&_count=20&_cursor=fixture-page-2"), []byte("https://evil.invalid/fhir/ServiceRequest?_cursor=x"))
		}
		if mode == "escaped name" && name == "patient.json" {
			raw = bytes.ReplaceAll(raw, []byte("Петров"), []byte("<script>alert(1)</script>"))
		}
		if name == "observations-found.json" {
			if accepted := test.accepted.Load(); accepted != nil {
				var bundle map[string]any
				json.Unmarshal(raw, &bundle)
				var observation any
				json.Unmarshal(*accepted, &observation)
				bundle["entry"].([]any)[0].(map[string]any)["resource"] = observation
				raw, _ = json.Marshal(bundle)
			}
			raw = bytes.ReplaceAll(raw, []byte(`"valueString": "5.6"`), []byte(`"valueString": "Отрицательно"`))
			if mode == "many results" {
				var bundle map[string]any
				json.Unmarshal(raw, &bundle)
				bundle["entry"] = append(bundle["entry"].([]any), bundle["entry"].([]any)[0])
				raw, _ = json.Marshal(bundle)
			}
		}
		w.Write(raw)
	}))
	t.Cleanup(server.Close)
	base = server.URL
	cipher, err := secrets.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	auth, err := hisauth.New(ca)
	if err != nil {
		t.Fatal(err)
	}
	repo := &formRepo{}
	service := integration.NewService(repo, cipher, auth)
	test.service = service
	if mode != "unconfigured" {
		if err = service.SaveSettings(context.Background(), base, "queue-api-key-secret", true, 0); err != nil {
			t.Fatal(err)
		}
		if err = service.Connect(context.Background(), 1); err != nil {
			t.Fatal(err)
		}
	}
	client, err := fhir.New(ca, service)
	if err != nil {
		t.Fatal(err)
	}
	test.source = hisrequests.New(client)
	test.deps = Dependencies{Store: fakeStorage{}, Connections: service, Requests: requests.NewService(service, test.source), NavigationCipher: cipher}
	test.handler = NewHandler(test.deps)
	return test
}

func queueGET(handler http.Handler, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
	return response
}
func findLink(t *testing.T, body, pattern string) string {
	t.Helper()
	found := regexp.MustCompile(pattern).FindStringSubmatch(body)
	if len(found) != 2 {
		t.Fatalf("link missing: %s", pattern)
	}
	return html.UnescapeString(found[1])
}

func TestRequestsUIReadsQueuePagingAndActiveCard(t *testing.T) {
	test := setupQueue(t, "active")
	first := queueGET(test.handler, "/requests")
	for _, text := range []string{"Петров Алексей Андреевич", "12.03.1985", "2345-7", "05.11.2026 10:00:00 UTC", "Ожидает результата", "Следующая страница"} {
		if !strings.Contains(first.Body.String(), text) {
			t.Errorf("queue missing %q", text)
		}
	}
	if first.Code != 200 || first.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("queue status/cache")
	}
	card := findLink(t, first.Body.String(), `href="([^"]*/requests/`+requestID+`\?state=[^"]+)"`)
	details := queueGET(test.handler, card)
	for _, text := range []string{"Петров Алексей Андреевич", "Иванов Иван Иванович", "Исторические данные", "Комментарий", "Учебное назначение", "Анализ ещё не выполнен"} {
		if !strings.Contains(details.Body.String(), text) {
			t.Errorf("card missing %q", text)
		}
	}
	if details.Code != 200 || strings.Contains(details.Body.String(), "/perform") {
		t.Fatal("active card status or unintended perform flow")
	}
	next := findLink(t, first.Body.String(), `rel="next" href="([^"]+)"`)
	second := queueGET(test.handler, next)
	if second.Code != 200 || !strings.Contains(second.Body.String(), nextRequestID) || strings.Contains(second.Body.String(), `rel="next"`) {
		t.Fatal("second page invalid")
	}
	// Tokens remain valid on a new handler instance with the same external key.
	if response := queueGET(NewHandler(test.deps), card); response.Code != 200 {
		t.Fatal("restart invalidated authenticated navigation")
	}
	if test.posts.Load() != 0 {
		t.Fatal("medical POST on read-only pages")
	}
}

func TestRequestsUICompletedIsReadOnly(t *testing.T) {
	test := setupQueue(t, "completed")
	list := queueGET(test.handler, "/requests?status=completed")
	card := findLink(t, list.Body.String(), `href="([^"]*/requests/`+requestID+`\?state=[^"]+)"`)
	response := queueGET(test.handler, card)
	for _, text := range []string{"Выполненный анализ · только чтение", "Отрицательно", "05.11.2026 10:05:00 UTC", "44444444-4444-4444-8444-444444444444"} {
		if !strings.Contains(response.Body.String(), text) {
			t.Errorf("completed missing %q", text)
		}
	}
	if response.Code != 200 || strings.Contains(response.Body.String(), `<form`) || test.posts.Load() != 0 {
		t.Fatal("completed card allows writes")
	}
}

func TestRequestsUIFailuresNeverShowAStaleQueue(t *testing.T) {
	for _, tc := range []struct {
		mode, path, want string
		status           int
	}{
		{"unconfigured", "/requests", "", 303},
		{"empty", "/requests", "Нет анализов", 200},
		{"offline", "/requests", "HIS недоступна", 503},
		{"unauthorized", "/requests", "Доступ к клинике прерван", 502},
		{"forbidden", "/requests", "Доступ к анализам запрещён", 502},
		{"external next", "/requests", "Клиника вернула несогласованные данные", 502},
		{"missing patient", "/requests/" + requestID, "пациент (404)", 502},
		{"missing doctor", "/requests/" + requestID, "назначивший врач (404)", 502},
		{"missing result", "/requests/" + requestID, "Клиника вернула несогласованные данные", 502},
		{"many results", "/requests/" + requestID, "Клиника вернула несогласованные данные", 502},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			test := setupQueue(t, tc.mode)
			response := queueGET(test.handler, tc.path)
			if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.want) {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if strings.Contains(response.Body.String(), "Петров Алексей") || test.posts.Load() != 0 {
				t.Fatal("failed read showed partial/stale patient data or wrote result")
			}
			if tc.mode == "unconfigured" && test.calls.Load() != 0 {
				t.Fatal("unconfigured queue called HIS")
			}
		})
	}
}

func TestRequestsUINavigationAndEscaping(t *testing.T) {
	test := setupQueue(t, "escaped name")
	response := queueGET(test.handler, "/requests")
	if strings.Contains(response.Body.String(), "<script>") || !strings.Contains(response.Body.String(), "&lt;script&gt;") {
		t.Fatal("patient name not escaped")
	}
	for _, secret := range []string{"queue-api-key-secret", "queue-access-secret", "queue-refresh-secret"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("credentials leaked")
		}
	}
	card := findLink(t, response.Body.String(), `href="([^"]*/requests/`+requestID+`\?state=[^"]+)"`)
	next := findLink(t, response.Body.String(), `rel="next" href="([^"]+)"`)
	before := test.medical.Load()
	parsed, _ := url.Parse(card)
	query := parsed.Query()
	query.Set("state", query.Get("state")+"x")
	parsed.RawQuery = query.Encode()
	if r := queueGET(test.handler, parsed.String()); r.Code != 400 {
		t.Fatal("tampered navigation accepted")
	}
	if r := queueGET(test.handler, "/requests?status=active&status=completed"); r.Code != 400 {
		t.Fatal("ambiguous filter accepted")
	}
	if r := queueGET(test.handler, "/requests/bad-id"); r.Code != 400 {
		t.Fatal("invalid order ID accepted")
	}
	if err := test.service.SaveSettings(context.Background(), "https://different.invalid", "new-key", true, 1); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{card, next} {
		if r := queueGET(test.handler, path); r.Code != 303 || r.Header().Get("Location") != "/connection" {
			t.Fatal("stale connection link accepted")
		}
	}
	if test.medical.Load() != before {
		t.Fatal("stale/tampered navigation reached HIS")
	}
}
