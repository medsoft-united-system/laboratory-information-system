package fhir

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tests", "Fixtures", "Lab3", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestC2Resources(t *testing.T) {
	for _, tc := range []struct{ name, kind string }{
		{"patient.json", "Patient"}, {"practitioner.json", "Practitioner"},
		{"service-request-active.json", "ServiceRequest"}, {"service-request-completed.json", "ServiceRequest"},
		{"observation-final.json", "Observation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateResource(fixture(t, tc.name), tc.kind); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRejectMalformedOrders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"R4 code", func(v map[string]any) {
			v["code"] = map[string]any{"coding": []any{map[string]any{"system": "http://loinc.org", "code": "2345-7"}}}
		}},
		{"external patient", func(v map[string]any) {
			v["subject"] = map[string]any{"reference": "https://evil.example/Patient/22222222-2222-4222-8222-222222222222"}
		}},
		{"wrong status", func(v map[string]any) { v["status"] = "draft" }},
		{"bad time", func(v map[string]any) { v["authoredOn"] = "2026-11-05" }},
		{"too precise", func(v map[string]any) { v["authoredOn"] = "2026-11-05T10:00:00.1234Z" }},
		{"bad UUID", func(v map[string]any) { v["id"] = "../other" }},
		{"wrong resource", func(v map[string]any) { v["resourceType"] = "Observation" }},
		{"wrong LOINC system", func(v map[string]any) {
			v["code"].(map[string]any)["concept"].(map[string]any)["coding"].([]any)[0].(map[string]any)["system"] = "urn:local"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v map[string]any
			json.Unmarshal(fixture(t, "service-request-active.json"), &v)
			tc.change(v)
			data, _ := json.Marshal(v)
			if err := validateResource(data, "ServiceRequest"); err == nil {
				t.Fatal("invalid C2 order accepted")
			}
		})
	}
}

func TestObservationProfile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"missing value", func(v map[string]any) { delete(v, "valueString") }},
		{"empty value", func(v map[string]any) { v["valueString"] = "  " }},
		{"too long", func(v map[string]any) { v["valueString"] = strings.Repeat("Я", 2001) }},
		{"other value type", func(v map[string]any) { v["valueQuantity"] = map[string]any{"value": 5.6} }},
		{"component", func(v map[string]any) { v["component"] = []any{} }},
		{"wrong basedOn", func(v map[string]any) { v["basedOn"] = []any{map[string]any{"reference": "Patient/" + patientID}} }},
		{"two basedOn", func(v map[string]any) {
			v["basedOn"] = []any{map[string]any{"reference": "ServiceRequest/" + orderID}, map[string]any{"reference": "ServiceRequest/" + orderID}}
		}},
		{"same ID as order", func(v map[string]any) { v["id"] = orderID }},
		{"timezone missing", func(v map[string]any) { v["issued"] = "2026-11-05T10:05:00" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var value map[string]any
			json.Unmarshal(fixture(t, "observation-final.json"), &value)
			tc.change(value)
			raw, _ := json.Marshal(value)
			if err := validateResource(raw, "Observation"); err == nil {
				t.Fatal("invalid observation accepted")
			}
		})
	}
	order := orderFixture(t)
	issued := confirmTime().Add(123456789 * time.Nanosecond)
	observation, err := NewObservation(order, strings.Repeat("Я", 2000), issued)
	if err != nil || observation.Issued != "2026-11-05T10:05:00.123Z" {
		t.Fatalf("Unicode/millisecond boundary: %v", err)
	}
}

func TestJSONCaseAliasesAndDuplicateKeys(t *testing.T) {
	raw := fixture(t, "patient.json")
	cases := [][]byte{
		bytes.Replace(raw, []byte(`"resourceType"`), []byte(`"ResourceType"`), 1),
		bytes.Replace(raw, []byte(`"gender": "male"`), []byte(`"gender":"female","gender":"male"`), 1),
		bytes.Replace(raw, []byte(`"family"`), []byte(`"Family"`), 1),
	}
	for _, value := range cases {
		if err := validateResource(value, "Patient"); err == nil {
			t.Fatal("ambiguous/case-aliased JSON accepted")
		}
	}
}

func validateResource(data []byte, kind string) error {
	switch kind {
	case "Patient":
		_, err := document[Patient](data)
		return err
	case "Practitioner":
		_, err := document[Practitioner](data)
		return err
	case "ServiceRequest":
		_, err := document[ServiceRequest](data)
		return err
	case "Observation":
		_, err := document[Observation](data)
		return err
	default:
		return invalid()
	}
}
