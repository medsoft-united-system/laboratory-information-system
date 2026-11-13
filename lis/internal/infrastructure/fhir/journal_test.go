package fhir

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/fhirlog"
)

func TestJournalCapturesActualFHIRWithoutChangingRequests(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assertBearer(t, r)
		if r.Method == "POST" {
			var input Observation
			if json.NewDecoder(r.Body).Decode(&input) != nil || input.ValueString == nil || *input.ValueString != "5.6" {
				t.Error("journal changed medical body")
			}
			w.Header().Set("Location", "/fhir/Observation/"+observationID)
			serveFHIR(w, 201, fixture(t, "observation-final.json"))
			return
		}
		serveFHIR(w, 200, fixture(t, "patient.json"))
	}))
	defer server.Close()
	c, snapshot, _ := clientFor(t, server)
	journal := fhirlog.New(true)
	c = c.WithJournal(journal)
	if _, err := c.GetPatient(context.Background(), snapshot, patientID); err != nil {
		t.Fatal(err)
	}
	input, err := NewObservation(orderFixture(t), "5.6", confirmTime())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.CreateObservation(context.Background(), snapshot, orderFixture(t), input); err != nil {
		t.Fatal(err)
	}
	entries := journal.Snapshot().Entries
	if len(entries) != 2 || calls.Load() != 2 {
		t.Fatal("journal replayed or omitted a request")
	}
	if entries[0].Method != "POST" || entries[0].Status != 201 || !entries[0].Sent || !entries[0].Authenticated || !strings.Contains(entries[0].RequestBody.Text, `"valueString": "5.6"`) || !strings.Contains(entries[0].ResponseBody.Text, observationID) {
		t.Fatal("real POST exchange not recorded")
	}
	if entries[1].Method != "GET" || entries[1].RequestBody.Text != "" || !strings.Contains(entries[1].ResponseBody.Text, patientID) {
		t.Fatal("real GET exchange not recorded")
	}
	raw, _ := json.Marshal(entries)
	if strings.Contains(string(raw), "test-access") {
		t.Fatal("bearer retained")
	}
	journal.Stop()
	if _, err = c.GetPatient(context.Background(), snapshot, patientID); err != nil {
		t.Fatal(err)
	}
	if len(journal.Snapshot().Entries) != 2 || calls.Load() != 3 {
		t.Fatal("stopping journal changed the actual client")
	}
}

func TestJournalCapturesHTTPFailureWithoutReflectingDiagnostics(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw := strings.Replace(string(fixture(t, "operation-outcome-500.json")), "Не удалось обработать запрос. Сообщите идентификатор запроса администратору.", "private-diagnostic test-access", 1)
		serveFHIR(w, 500, []byte(raw))
	}))
	defer server.Close()
	c, snapshot, _ := clientFor(t, server)
	journal := fhirlog.New(true)
	c = c.WithJournal(journal)
	if _, err := c.GetPatient(context.Background(), snapshot, patientID); err == nil {
		t.Fatal("recording hid the original failure")
	}
	entries := journal.Snapshot().Entries
	if len(entries) != 1 || calls.Load() != 1 || entries[0].Status != 500 || entries[0].Failure == "" || !strings.Contains(entries[0].ResponseBody.Text, "OperationOutcome") {
		t.Fatal("failed HTTP exchange not recorded")
	}
	raw, _ := json.Marshal(entries)
	if strings.Contains(string(raw), "private-diagnostic") || strings.Contains(string(raw), "test-access") {
		t.Fatal("remote diagnostics leaked into the journal")
	}
}

func TestJournalCapturesTimeoutWithoutRetry(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); <-release }))
	defer server.Close()
	defer close(release)
	c, snapshot, _ := clientFor(t, server)
	journal := fhirlog.New(true)
	c = c.WithJournal(journal)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := c.GetPatient(ctx, snapshot, patientID); err == nil {
		t.Fatal("timeout hidden")
	}
	entries := journal.Snapshot().Entries
	if len(entries) != 1 || calls.Load() != 1 || !entries[0].Sent || entries[0].Status != 0 || entries[0].Failure == "" {
		t.Fatal("timeout was omitted or replayed")
	}
}
