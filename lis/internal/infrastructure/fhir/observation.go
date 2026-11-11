package fhir

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// NewObservation is pure: the application supplies the server's confirmation
// time. No patient, code or date from browser hidden fields is trusted here.
func NewObservation(order ServiceRequest, value string, issued time.Time) (Observation, error) {
	if err := validateOrder(order); err != nil || order.Status != "active" || issued.IsZero() || !utf8.ValidString(value) {
		return Observation{}, badInput()
	}
	value = strings.TrimSpace(value)
	result := Observation{ResourceType: ObservationType, Status: "final", Code: *order.Code.Concept, Subject: order.Subject, BasedOn: []Reference{{Reference: "ServiceRequest/" + order.ID}}, Issued: issued.UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano), ValueString: &value}
	// Own the coding slice; later mutation of the order must not alter the POST.
	result.Code.Coding = append([]Coding(nil), result.Code.Coding...)
	raw, _ := json.Marshal(result)
	if err := validateObservation(raw, result, false); err != nil {
		return Observation{}, badInput()
	}
	return result, nil
}

func matchesOrder(order ServiceRequest, result Observation) bool {
	if validateOrder(order) != nil || len(result.BasedOn) != 1 || order.Code.Concept == nil || len(result.Code.Coding) != 1 {
		return false
	}
	want := order.Code.Concept.Coding[0]
	got := result.Code.Coding[0]
	return strings.EqualFold(result.Subject.Reference, order.Subject.Reference) && strings.EqualFold(result.BasedOn[0].Reference, "ServiceRequest/"+order.ID) && got.System == want.System && got.Code == want.Code
}
