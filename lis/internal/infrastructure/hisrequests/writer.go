package hisrequests

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/fhir"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

// Create is deliberately separate from the read-only requests.Source port.
func (s *Source) Create(ctx context.Context, snapshot integration.Snapshot, original requests.Order, value string, issued time.Time) (requests.Result, error) {
	var order fhir.ServiceRequest
	if json.Unmarshal(original.JSON, &order) != nil {
		return requests.Result{}, requests.ErrContract
	}
	input, err := fhir.NewObservation(order, value, issued)
	if err != nil {
		return requests.Result{}, boundaryError(err)
	}
	doc, err := s.client.CreateObservation(ctx, snapshot, order, input)
	if err != nil {
		return requests.Result{}, boundaryError(err)
	}
	return result(doc), nil
}
func result(doc fhir.Document[fhir.Observation]) requests.Result {
	value := doc.Value
	issued, _ := time.Parse(time.RFC3339, value.Issued)
	return requests.Result{ID: value.ID, OrderID: referenceID(value.BasedOn[0].Reference, "ServiceRequest"), PatientID: referenceID(value.Subject.Reference, "Patient"), LOINC: value.Code.Coding[0].Code, Value: *value.ValueString, IssuedAt: issued, JSON: doc.JSON}
}

// ArchivedDetails uses the same C2 decoder and mappings as live reads, without HTTP.
func ArchivedDetails(orderJSON, patientJSON, doctorJSON, resultJSON []byte) (requests.Details, error) {
	orderDoc, err := fhir.Decode[fhir.ServiceRequest](orderJSON)
	if err != nil {
		return requests.Details{}, err
	}
	patientDoc, err := fhir.Decode[fhir.Patient](patientJSON)
	if err != nil {
		return requests.Details{}, err
	}
	doctorDoc, err := fhir.Decode[fhir.Practitioner](doctorJSON)
	if err != nil {
		return requests.Details{}, err
	}
	resultDoc, err := fhir.Decode[fhir.Observation](resultJSON)
	if err != nil {
		return requests.Details{}, err
	}
	p, d := patientDoc.Value, doctorDoc.Value
	r := result(resultDoc)
	o := order(orderDoc)
	if !strings.EqualFold(r.OrderID, o.ID) || !strings.EqualFold(r.PatientID, o.PatientID) || r.LOINC != o.LOINC || !strings.EqualFold(p.ID, o.PatientID) || !strings.EqualFold(d.ID, o.PractitionerID) {
		return requests.Details{}, requests.ErrContract
	}
	return requests.Details{Order: o, Patient: requests.Patient{ID: p.ID, Name: fullName(p.Name), BirthDate: p.BirthDate, Gender: p.Gender, JSON: patientJSON}, Practitioner: requests.Practitioner{ID: d.ID, Name: fullName(d.Name), Active: *d.Active, JSON: doctorJSON}, Result: &r}, nil
}
