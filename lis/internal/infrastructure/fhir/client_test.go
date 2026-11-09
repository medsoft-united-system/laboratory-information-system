package fhir

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

const orderID = "11111111-1111-4111-8111-111111111111"
const patientID = "22222222-2222-4222-8222-222222222222"
const practitionerID = "33333333-3333-4333-8333-333333333333"
const observationID = "44444444-4444-4444-8444-444444444444"

type tokenStub struct {
	calls atomic.Int32
	err   error
}

func (t *tokenStub) Access(context.Context, integration.Snapshot) (string, error) {
	t.calls.Add(1)
	return "test-access", t.err
}
func clientFor(t *testing.T, server *httptest.Server) (*Client, integration.Snapshot, *tokenStub) {
	t.Helper()
	tokens := &tokenStub{}
	c, err := New(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), tokens)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := integration.ParseOrigin(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c, integration.Snapshot{EndpointID: "55555555-5555-4555-8555-555555555555", Origin: origin, Version: 1}, tokens
}
func serveFHIR(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/fhir+json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(raw)
}
func rewriteFixture(t *testing.T, name, origin string) []byte {
	t.Helper()
	return bytes.ReplaceAll(fixture(t, name), []byte("https://his-api:5201"), []byte(origin))
}
func orderFixture(t *testing.T) ServiceRequest {
	t.Helper()
	doc, err := document[ServiceRequest](fixture(t, "service-request-active.json"))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Value
}
func confirmTime() time.Time { return time.Date(2026, 11, 5, 10, 5, 0, 0, time.UTC) }

func assertBearer(t *testing.T, r *http.Request) {
	t.Helper()
	if r.Header.Get("Authorization") != "Bearer test-access" || r.Header.Get("Accept") != "application/fhir+json" {
		t.Error("missing bearer or FHIR Accept")
	}
}

func TestReadResourcesAndOriginalSnapshot(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertBearer(t, r)
		if r.Method != "GET" {
			t.Error("not a read")
		}
		switch r.URL.Path {
		case "/fhir/Patient/" + patientID:
			raw := bytes.Replace(fixture(t, "patient.json"), []byte(`"active": true`), []byte(`"active": true,"extension":[{"url":"urn:extra","valueString":"keep me"}]`), 1)
			serveFHIR(w, 200, raw)
		case "/fhir/Practitioner/" + practitionerID:
			serveFHIR(w, 200, fixture(t, "practitioner.json"))
		case "/fhir/ServiceRequest/" + orderID:
			serveFHIR(w, 200, fixture(t, "service-request-active.json"))
		case "/fhir/Observation/" + observationID:
			serveFHIR(w, 200, fixture(t, "observation-final.json"))
		case "/fhir/metadata":
			serveFHIR(w, 200, []byte(`{"resourceType":"CapabilityStatement","fhirVersion":"5.0.0","format":["json"]}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, snapshot, tokens := clientFor(t, server)
	ctx := context.Background()
	patient, err := c.GetPatient(ctx, snapshot, patientID)
	if err != nil || patient.Value.ID != patientID || !bytes.Contains(patient.JSON, []byte("keep me")) {
		t.Fatalf("patient snapshot: %v", err)
	}
	doctor, err := c.GetPractitioner(ctx, snapshot, practitionerID)
	if err != nil || doctor.Value.Active == nil || *doctor.Value.Active {
		t.Fatalf("historical practitioner: %v", err)
	}
	if _, err = c.GetServiceRequest(ctx, snapshot, orderID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.GetObservation(ctx, snapshot, observationID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.GetMetadata(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if tokens.calls.Load() != 5 {
		t.Fatalf("credential calls=%d", tokens.calls.Load())
	}
}

func TestSearchFollowsOpaqueNextWithoutTotal(t *testing.T) {
	var calls atomic.Int32
	var origin string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertBearer(t, r)
		calls.Add(1)
		if r.URL.Path != "/fhir/ServiceRequest" || r.URL.Query().Get("status") != "active" || r.URL.Query().Get("_count") != "1" {
			t.Error("invalid search")
		}
		name := "service-requests-page-1.json"
		if r.URL.Query().Get("_cursor") != "" {
			if r.URL.Query().Get("_cursor") != "fixture-page-2" {
				t.Error("cursor rebuilt")
			}
			name = "service-requests-page-2.json"
		}
		var body map[string]any
		json.Unmarshal(rewriteFixture(t, name, origin), &body)
		delete(body, "total")
		raw, _ := json.Marshal(body)
		serveFHIR(w, 200, raw)
	}))
	defer server.Close()
	origin = server.URL
	c, snapshot, _ := clientFor(t, server)
	results, err := c.SearchServiceRequests(context.Background(), snapshot, "active", 1)
	if err != nil || len(results) != 2 || results[0].Value.ID == results[1].Value.ID || calls.Load() != 2 {
		t.Fatalf("paging: count=%d calls=%d err=%v", len(results), calls.Load(), err)
	}
}

func TestEmptySearchAndObservationLookup(t *testing.T) {
	for _, found := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "found"}[found], func(t *testing.T) {
			var origin string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fhir/ServiceRequest" {
					serveFHIR(w, 200, rewriteFixture(t, "service-requests-empty.json", origin))
					return
				}
				if r.URL.Query().Get("based-on") != "ServiceRequest/"+orderID {
					t.Error("wrong based-on")
				}
				name := "observations-empty.json"
				if found {
					name = "observations-found.json"
				}
				serveFHIR(w, 200, rewriteFixture(t, name, origin))
			}))
			defer server.Close()
			origin = server.URL
			c, snapshot, _ := clientFor(t, server)
			orders, err := c.SearchServiceRequests(context.Background(), snapshot, "", 20)
			if err != nil || len(orders) != 0 {
				t.Fatalf("empty orders: %v", err)
			}
			result, err := c.FindObservationByServiceRequest(context.Background(), snapshot, orderFixture(t))
			if err != nil || (result != nil) != found {
				t.Fatalf("observation: %v", err)
			}
		})
	}
}

func TestCreateOneObservation(t *testing.T) {
	for _, value := range []string{"5.6", "Отрицательно"} {
		t.Run(value, func(t *testing.T) {
			var calls atomic.Int32
			var origin string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assertBearer(t, r)
				if r.Method != "POST" || r.URL.Path != "/fhir/Observation" || r.Header.Get("Content-Type") != "application/fhir+json" || r.Header.Get("Prefer") != "return=representation" {
					t.Error("wrong create headers")
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if _, ok := body["id"]; ok {
					t.Error("client supplied Observation.id")
				}
				if body["valueString"] != value || body["issued"] != "2026-11-05T10:05:00Z" {
					t.Error("wrong value/time")
				}
				raw := fixture(t, "observation-final.json")
				var result map[string]any
				json.Unmarshal(raw, &result)
				result["valueString"] = value
				raw, _ = json.Marshal(result)
				w.Header().Set("Location", origin+"/fhir/Observation/"+observationID)
				serveFHIR(w, 201, raw)
			}))
			defer server.Close()
			origin = server.URL
			c, snapshot, tokens := clientFor(t, server)
			order := orderFixture(t)
			input, err := NewObservation(order, "  "+value+"  ", confirmTime())
			if err != nil {
				t.Fatal(err)
			}
			result, err := c.CreateObservation(context.Background(), snapshot, order, input)
			if err != nil || result.Value.ID != observationID || *result.Value.ValueString != value || calls.Load() != 1 || tokens.calls.Load() != 1 {
				t.Fatalf("create: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestHTTPOutcomesAreStructuredAndSafe(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 409, 500} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				raw := fixture(t, "operation-outcome-"+strconv.Itoa(status)+".json")
				var outcome map[string]any
				json.Unmarshal(raw, &outcome)
				outcome["issue"].([]any)[0].(map[string]any)["diagnostics"] = "test-access private medical body"
				raw, _ = json.Marshal(outcome)
				serveFHIR(w, status, raw)
			}))
			defer server.Close()
			c, snapshot, _ := clientFor(t, server)
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			_, err := c.CreateObservation(context.Background(), snapshot, order, input)
			var failure *Error
			if !errors.As(err, &failure) || failure.Kind != "http" || failure.HTTPStatus != status || failure.UnknownOutcome != (status == 500) || failure.FHIRCode == "" || strings.Contains(err.Error(), "test-access") || strings.Contains(err.Error(), "private") || calls.Load() != 1 {
				t.Fatalf("status=%d calls=%d failure=%+v", status, calls.Load(), failure)
			}
		})
	}
}

func TestAdditionalOutcomeCodes(t *testing.T) {
	for _, tc := range []struct {
		status      int
		issue, code string
	}{
		{409, "conflict", "state_conflict"}, {413, "too-costly", "request_too_large"},
		{415, "not-supported", "unsupported_media_type"}, {429, "throttled", "rate_limited"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := json.Marshal(OperationOutcome{ResourceType: "OperationOutcome", Issue: []OutcomeIssue{{Severity: "error", Code: tc.issue, Details: CodeableConcept{Coding: []Coding{{System: "urn:medsoft:lab3:error", Code: tc.code}}}}}})
				serveFHIR(w, tc.status, raw)
			}))
			defer server.Close()
			c, snapshot, _ := clientFor(t, server)
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			_, err := c.CreateObservation(context.Background(), snapshot, order, input)
			var failure *Error
			if !errors.As(err, &failure) || failure.Code != tc.code || failure.UnknownOutcome {
				t.Fatalf("outcome: %+v", failure)
			}
		})
	}
}

func TestCreateResolvesLocationAgainstPOSTEndpoint(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "Observation/"+observationID)
		serveFHIR(w, 201, fixture(t, "observation-final.json"))
	}))
	defer server.Close()
	c, snapshot, _ := clientFor(t, server)
	order := orderFixture(t)
	input, _ := NewObservation(order, "5.6", confirmTime())
	if _, err := c.CreateObservation(context.Background(), snapshot, order, input); err != nil {
		t.Fatal(err)
	}
}
