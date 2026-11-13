package fhirlog

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func example() Exchange {
	return Exchange{Method: "GET", URL: "https://his-api:5201/fhir/Patient/1", Accept: "application/fhir+json", Authenticated: true, Sent: true, Status: 200, ResponseContentType: "application/fhir+json", ResponseBody: []byte(`{"resourceType":"Patient","id":"1","name":[{"family":"Тестовый"}]}`)}
}

func TestJournalRecordsOnlyEnabledBoundedExchanges(t *testing.T) {
	j := New(false)
	before := j.Begin()
	j.Record(before, example())
	if len(j.Snapshot().Entries) != 0 {
		t.Fatal("recorded while disabled")
	}
	j.Start()
	j.Record(before, example())
	if len(j.Snapshot().Entries) != 0 {
		t.Fatal("recorded an exchange started before enabling")
	}
	for i := 0; i < MaxEntries+3; i++ {
		j.Record(j.Begin(), example())
	}
	view := j.Snapshot()
	if len(view.Entries) != MaxEntries || view.Dropped != 3 || view.Entries[0].ID <= view.Entries[1].ID {
		t.Fatal("retention/order is incorrect")
	}
	stale := j.Begin()
	j.Clear()
	j.Record(stale, example())
	if len(j.Snapshot().Entries) != 0 {
		t.Fatal("clear retained an in-flight old entry")
	}
	span := j.Begin()
	j.Stop()
	j.Start()
	j.Record(span, example())
	if len(j.Snapshot().Entries) != 0 {
		t.Fatal("stop/start retained the previous recording session")
	}
	j.Record(j.Begin(), example())
	if len(j.Snapshot().Entries) != 1 {
		t.Fatal("new recording session failed")
	}
}

func TestJournalRedactsCredentialsAndUntrustedDiagnostics(t *testing.T) {
	j := New(true)
	e := example()
	e.URL += "?access_token=query-secret&_count=20"
	e.Location = "https://user:password@his-api:5201/fhir/Observation/2?apiKey=location-secret"
	e.ResponseBody = []byte(`{"resourceType":"OperationOutcome","accessToken":"access-secret","nested":{"api_key":"key-secret"},"issue":[{"code":"login","diagnostics":"unknown-private-diagnostic","details":{"text":"unknown-private-message","coding":[{"code":"unauthorized"}]}}],"text":{"div":"unknown-private-narrative"}}`)
	e.Failure = "Failed with access-secret"
	j.Record(j.Begin(), e, "access-secret")
	entry := j.Snapshot().Entries[0]
	raw, _ := json.Marshal(entry)
	for _, secret := range []string{"query-secret", "password", "location-secret", "access-secret", "key-secret", "unknown-private"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret retained: %s", secret)
		}
	}
	if !strings.Contains(entry.ResponseBody.Text, "OperationOutcome") || !strings.Contains(entry.ResponseBody.Text, "unauthorized") {
		t.Fatal("FHIR structure lost")
	}
	if !strings.Contains(entry.URL, "_count=20") {
		t.Fatal("safe query lost")
	}
	// The application's original body is not changed by recording.
	if !strings.Contains(string(e.ResponseBody), "access-secret") {
		t.Fatal("recording modified response bytes")
	}
	e = example()
	e.ResponseBody = []byte(`{"resourceType":"Patient","name":[{"family":"access-secret"}]}`)
	j.Record(j.Begin(), e, "access-secret")
	if strings.Contains(j.Snapshot().Entries[0].ResponseBody.Text, "access-secret") {
		t.Fatal("bearer reflected through medical data")
	}
}

func TestJournalLimitsBodyAndDoesNotShowNonFHIRPayloads(t *testing.T) {
	j := New(true)
	for _, body := range [][]byte{[]byte(`<html>private-secret</html>`), []byte(`{"accessToken":"private-secret"}`), []byte(`{"resourceType":"Patient",`), []byte(strings.Repeat("private-secret", MaxBodyBytes))} {
		e := example()
		e.ResponseBody = body
		j.Record(j.Begin(), e)
		captured := j.Snapshot().Entries[0].ResponseBody
		if captured.Text != "" || captured.Note == "" || captured.Bytes != len(body) {
			t.Fatal("unsafe/oversized body was retained or silently omitted")
		}
	}
	e := example()
	e.ResponseContentType = "text/html"
	j.Record(j.Begin(), e)
	if j.Snapshot().Entries[0].ResponseBody.Text != "" {
		t.Fatal("wrong content type displayed as FHIR")
	}
}

func TestJournalConcurrentRecordingAndReading(t *testing.T) {
	j := New(true)
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for n := 0; n < 100; n++ {
				j.Record(j.Begin(), example())
				if len(j.Snapshot().Entries) > MaxEntries {
					t.Error("unbounded journal")
				}
			}
		}()
	}
	group.Wait()
	if len(j.Snapshot().Entries) != MaxEntries {
		t.Fatal("concurrent entries lost")
	}
}
