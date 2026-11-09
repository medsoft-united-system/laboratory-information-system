package fhir

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnsafeNextAndCyclesNeverSendBearer(t *testing.T) {
	for _, mode := range []string{"external", "human API", "encoded traversal", "parent traversal", "cycle", "duplicate resource", "duplicate next", "wrong bundle", "wrong fullUrl"} {
		t.Run(mode, func(t *testing.T) {
			var calls, external atomic.Int32
			var origin string
			other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { external.Add(1) }))
			defer other.Close()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var bundle map[string]any
				json.Unmarshal(rewriteFixture(t, "service-requests-page-1.json", origin), &bundle)
				self := origin + "/fhir/ServiceRequest?_count=1&status=active"
				next := origin + "/fhir/ServiceRequest?status=active&_count=1&_cursor=next"
				switch mode {
				case "external":
					next = other.URL + "/fhir/ServiceRequest?_cursor=secret"
				case "human API":
					next = origin + "/api/accounts"
				case "encoded traversal":
					next = origin + "/fhir/%2e%2e/api/accounts"
				case "parent traversal":
					next = origin + "/fhir/../fhir/ServiceRequest?_cursor=next"
				case "cycle":
					next = self
				case "wrong bundle":
					bundle["type"] = "collection"
				case "wrong fullUrl":
					bundle["entry"].([]any)[0].(map[string]any)["fullUrl"] = other.URL + "/fhir/ServiceRequest/" + orderID
				}
				bundle["link"] = []any{map[string]any{"relation": "self", "url": self}, map[string]any{"relation": "next", "url": next}}
				if mode == "duplicate next" {
					bundle["link"] = append(bundle["link"].([]any), map[string]any{"relation": "next", "url": next})
				}
				raw, _ := json.Marshal(bundle)
				serveFHIR(w, 200, raw)
			}))
			defer server.Close()
			origin = server.URL
			c, snapshot, _ := clientFor(t, server)
			if _, err := c.SearchServiceRequests(context.Background(), snapshot, "active", 1); err == nil {
				t.Fatal("unsafe/malformed paging accepted")
			}
			want := int32(1)
			if mode == "duplicate resource" {
				want = 2
			}
			if external.Load() != 0 || calls.Load() != want {
				t.Fatalf("requests: local=%d external=%d want=%d", calls.Load(), external.Load(), want)
			}
		})
	}
}

func TestInvalidCreateResponsesRemainUnknownAndNeverRetry(t *testing.T) {
	for _, mode := range []string{"missing id", "missing location", "foreign location", "wrong location ID", "wrong patient", "wrong code", "wrong value", "wrong time", "other value type", "redirect", "bad content type", "truncated JSON"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			var origin string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body map[string]any
				json.Unmarshal(fixture(t, "observation-final.json"), &body)
				location := origin + "/fhir/Observation/" + observationID
				status := 201
				switch mode {
				case "missing id":
					delete(body, "id")
				case "missing location":
					location = ""
				case "foreign location":
					location = "https://evil.invalid/fhir/Observation/" + observationID
				case "wrong location ID":
					location = origin + "/fhir/Observation/" + patientID
				case "wrong patient":
					body["subject"] = map[string]any{"reference": "Patient/55555555-5555-4555-8555-555555555555"}
				case "wrong code":
					body["code"].(map[string]any)["coding"].([]any)[0].(map[string]any)["code"] = "718-7"
				case "wrong value":
					body["valueString"] = "another result"
				case "wrong time":
					body["issued"] = "2026-11-05T11:05:00Z"
				case "other value type":
					body["valueQuantity"] = map[string]any{"value": 5.6}
				case "redirect":
					status = 307
				}
				if location != "" {
					w.Header().Set("Location", location)
				}
				raw, _ := json.Marshal(body)
				if mode == "truncated JSON" {
					raw = []byte(`{"resourceType":"Observation",`)
				}
				if mode == "bad content type" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					w.Write(raw)
					return
				}
				serveFHIR(w, status, raw)
			}))
			defer server.Close()
			origin = server.URL
			c, snapshot, _ := clientFor(t, server)
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			_, err := c.CreateObservation(context.Background(), snapshot, order, input)
			var failure *Error
			if !errors.As(err, &failure) || !failure.UnknownOutcome || calls.Load() != 1 {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestNoPOSTAfterFailedPreflight(t *testing.T) {
	for _, mode := range []string{"completed", "client id", "wrong subject", "wrong order", "bad value", "credentials", "bad snapshot"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
			defer server.Close()
			c, snapshot, tokens := clientFor(t, server)
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			switch mode {
			case "completed":
				order.Status = "completed"
			case "client id":
				input.ID = observationID
			case "wrong subject":
				input.Subject.Reference = "Patient/55555555-5555-4555-8555-555555555555"
			case "wrong order":
				input.BasedOn[0].Reference = "ServiceRequest/55555555-5555-4555-8555-555555555555"
			case "bad value":
				empty := " "
				input.ValueString = &empty
			case "credentials":
				tokens.err = errors.New("test-access reflected secret")
			case "bad snapshot":
				snapshot.Version = 0
			}
			_, err := c.CreateObservation(context.Background(), snapshot, order, input)
			var failure *Error
			if !errors.As(err, &failure) || failure.UnknownOutcome || strings.Contains(err.Error(), "test-access") || calls.Load() != 0 {
				t.Fatalf("sent invalid POST: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestTimeoutAndDisconnectHaveUnknownOutcome(t *testing.T) {
	for _, mode := range []string{"timeout", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			release := make(chan struct{})
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				if mode == "timeout" {
					<-release
					return
				}
				connection, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				connection.Close()
			}))
			defer server.Close()
			defer close(release)
			c, snapshot, _ := clientFor(t, server)
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			_, err := c.CreateObservation(ctx, snapshot, order, input)
			var failure *Error
			if !errors.As(err, &failure) || !failure.UnknownOutcome || calls.Load() != 1 {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestReadRejectsWrongResourceIdentityAndOversize(t *testing.T) {
	for _, mode := range []string{"wrong id", "wrong type", "too large", "bad JSON", "wrong content type"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw := fixture(t, "patient.json")
				switch mode {
				case "wrong id":
					raw = []byte(strings.ReplaceAll(string(raw), patientID, practitionerID))
				case "wrong type":
					raw = []byte(strings.ReplaceAll(string(raw), `"Patient"`, `"Practitioner"`))
				case "too large":
					raw = []byte(strings.Repeat("x", (4<<20)+1))
				case "bad JSON":
					raw = []byte(`{"resourceType":`)
				case "wrong content type":
					w.Header().Set("Content-Type", "text/html")
					w.Write(raw)
					return
				}
				serveFHIR(w, 200, raw)
			}))
			defer server.Close()
			c, snapshot, _ := clientFor(t, server)
			if _, err := c.GetPatient(context.Background(), snapshot, patientID); err == nil {
				t.Fatal("bad response accepted")
			}
		})
	}
}

func TestFHIRTransportVerifiesCAAndHostname(t *testing.T) {
	for _, mode := range []string{"untrusted CA", "wrong hostname"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
			defer server.Close()
			c, snapshot, _ := clientFor(t, server)
			if mode == "untrusted CA" {
				c, _ = New(nil, &tokenStub{})
			} else {
				c.http.Transport.(*http.Transport).TLSClientConfig.ServerName = "wrong.invalid"
			}
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			_, err := c.CreateObservation(context.Background(), snapshot, order, input)
			var failure *Error
			if !errors.As(err, &failure) || failure.Code != "tls_verification_failed" || calls.Load() != 0 {
				t.Fatalf("TLS verification: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestSearchInputBoundsAndCompletedStatus(t *testing.T) {
	var calls atomic.Int32
	var origin string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("status") != "completed" || r.URL.Query().Get("_count") != "100" {
			t.Error("wrong completed search")
		}
		var bundle map[string]any
		json.Unmarshal(rewriteFixture(t, "service-requests-page-2.json", origin), &bundle)
		bundle["entry"].([]any)[0].(map[string]any)["resource"].(map[string]any)["status"] = "completed"
		raw, _ := json.Marshal(bundle)
		serveFHIR(w, 200, raw)
	}))
	defer server.Close()
	origin = server.URL
	c, snapshot, tokens := clientFor(t, server)
	for _, tc := range []struct {
		status string
		count  int
	}{{"active", 0}, {"active", 101}, {"draft", 20}} {
		if _, err := c.SearchServiceRequests(context.Background(), snapshot, tc.status, tc.count); err == nil {
			t.Fatal("invalid search accepted")
		}
	}
	if _, err := c.GetPatient(context.Background(), snapshot, "../accounts"); err == nil {
		t.Fatal("invalid ID accepted")
	}
	if calls.Load() != 0 || tokens.calls.Load() != 0 {
		t.Fatal("invalid input reached transport/token provider")
	}
	result, err := c.SearchServiceRequests(context.Background(), snapshot, "completed", 100)
	if err != nil || len(result) != 1 {
		t.Fatalf("completed search: %v", err)
	}
}

func TestObservationLookupRejectsInconsistentResults(t *testing.T) {
	for _, mode := range []string{"multiple", "wrong patient", "wrong order", "wrong LOINC"} {
		t.Run(mode, func(t *testing.T) {
			var origin string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var bundle map[string]any
				json.Unmarshal(rewriteFixture(t, "observations-found.json", origin), &bundle)
				entry := bundle["entry"].([]any)[0].(map[string]any)
				value := entry["resource"].(map[string]any)
				switch mode {
				case "multiple":
					bundle["entry"] = append(bundle["entry"].([]any), entry)
				case "wrong patient":
					value["subject"] = map[string]any{"reference": "Patient/55555555-5555-4555-8555-555555555555"}
				case "wrong order":
					value["basedOn"] = []any{map[string]any{"reference": "ServiceRequest/55555555-5555-4555-8555-555555555555"}}
				case "wrong LOINC":
					value["code"].(map[string]any)["coding"].([]any)[0].(map[string]any)["code"] = "718-7"
				}
				raw, _ := json.Marshal(bundle)
				serveFHIR(w, 200, raw)
			}))
			defer server.Close()
			origin = server.URL
			c, snapshot, _ := clientFor(t, server)
			if _, err := c.FindObservationByServiceRequest(context.Background(), snapshot, orderFixture(t)); err == nil {
				t.Fatal("inconsistent result accepted")
			}
		})
	}
}
