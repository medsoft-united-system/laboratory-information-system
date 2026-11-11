package fhir

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"laboratory-information-system/lis/internal/integration"
)

func TestHTTPSOriginDefaultPortEquivalence(t *testing.T) {
	for _, tc := range []struct {
		base, link string
		allowed    bool
	}{
		{"https://his-api:443", "https://his-api", true},
		{"https://his-api", "https://his-api:443", true},
		{"https://HIS-api:443", "https://his-API", true},
		{"https://[::1]:443", "https://[::1]", true},
		{"https://[::1]", "https://[0:0:0:0:0:0:0:1]:443", true},
		{"https://his-api:8443", "https://his-api", false},
		{"https://his-api:443", "https://his-api:8443", false},
		{"https://his-api", "https://other-host", false},
		{"https://his-api", "http://his-api:443", false},
	} {
		t.Run(tc.base+" to "+tc.link, func(t *testing.T) {
			origin, _ := integration.ParseOrigin(tc.base)
			snapshot := integration.Snapshot{EndpointID: "55555555-5555-4555-8555-555555555555", Origin: origin, Version: 1}
			for _, path := range []string{"/fhir/ServiceRequest", "/fhir/Observation/" + observationID} {
				_, err := safeURL(snapshot, path, tc.link+path, path == "/fhir/ServiceRequest")
				if (err == nil) != tc.allowed {
					t.Fatalf("%s: allowed=%v err=%v", path, tc.allowed, err)
				}
			}
		})
	}
}

func TestMalformedRejectionLeavesPOSTOutcomeUnknown(t *testing.T) {
	for _, tc := range []struct {
		name              string
		status            int
		contentType, body string
	}{
		{"400 HTML", 400, "text/html", "<html>not an outcome</html>"},
		{"409 broken JSON", 409, "application/fhir+json", `{"resourceType":`},
		{"400 wrong resource", 400, "application/fhir+json", `{"resourceType":"Patient"}`},
		{"401 missing issue", 401, "application/fhir+json", `{"resourceType":"OperationOutcome","issue":[]}`},
		{"403 unknown issue code", 403, "application/fhir+json", `{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"invalid","details":{"coding":[{"system":"urn:medsoft:lab3:error","code":"forbidden"}]}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer server.Close()
			c, snapshot, _ := clientFor(t, server)
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			_, err := c.CreateObservation(context.Background(), snapshot, order, input)
			var failure *Error
			if !errors.As(err, &failure) || !failure.UnknownOutcome || failure.Kind != "protocol" || !strings.Contains(err.Error(), "GET") || calls.Load() != 1 {
				t.Fatalf("calls=%d err=%+v", calls.Load(), failure)
			}
			if _, err = c.GetPatient(context.Background(), snapshot, patientID); !errors.As(err, &failure) || failure.UnknownOutcome {
				t.Fatalf("GET outcome must not become unknown POST: %+v", failure)
			}
		})
	}
}

func TestDefaultPortSpellingAcrossSearchAndCreate(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(strconv.FormatBool(explicit), func(t *testing.T) {
			replyOrigin := "https://127.0.0.1"
			configured := "https://127.0.0.1:443"
			if !explicit {
				replyOrigin, configured = configured, replyOrigin
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					w.Header().Set("Location", replyOrigin+"/fhir/Observation/"+observationID)
					serveFHIR(w, 201, fixture(t, "observation-final.json"))
					return
				}
				name := "service-requests-page-1.json"
				if r.URL.Query().Get("_cursor") != "" {
					name = "service-requests-page-2.json"
				}
				serveFHIR(w, 200, rewriteFixture(t, name, replyOrigin))
			}))
			defer server.Close()
			c, snapshot, _ := clientFor(t, server)
			snapshot.Origin, _ = integration.ParseOrigin(configured)
			c.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
			}
			orders, err := c.SearchServiceRequests(context.Background(), snapshot, "active", 1)
			if err != nil || len(orders) != 2 {
				t.Fatalf("paging: count=%d err=%v", len(orders), err)
			}
			order := orderFixture(t)
			input, _ := NewObservation(order, "5.6", confirmTime())
			if _, err = c.CreateObservation(context.Background(), snapshot, order, input); err != nil {
				t.Fatalf("201 Location: %v", err)
			}
		})
	}
}

func TestDefaultPortAliasDoesNotRepeatVisitedPage(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		serveFHIR(w, 200, []byte(`{"resourceType":"Bundle","type":"searchset","link":[{"relation":"self","url":"https://127.0.0.1/fhir/ServiceRequest?_count=1&status=active"},{"relation":"next","url":"https://127.0.0.1/fhir/ServiceRequest?status=active&_count=1"}]}`))
	}))
	defer server.Close()
	c, snapshot, _ := clientFor(t, server)
	snapshot.Origin, _ = integration.ParseOrigin("https://127.0.0.1:443")
	c.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	if _, err := c.SearchServiceRequests(context.Background(), snapshot, "active", 1); err == nil || calls.Load() != 1 {
		t.Fatalf("cycle: calls=%d err=%v", calls.Load(), err)
	}
}
