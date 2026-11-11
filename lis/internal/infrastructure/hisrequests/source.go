// Package hisrequests adapts validated FHIR resources to queue use-case models.
package hisrequests

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/fhir"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

type Source struct{ client *fhir.Client }

func New(client *fhir.Client) *Source           { return &Source{client: client} }
func referenceID(reference, kind string) string { return strings.TrimPrefix(reference, kind+"/") }
func order(doc fhir.Document[fhir.ServiceRequest]) requests.Order {
	value := doc.Value
	date, _ := time.Parse(time.RFC3339, value.AuthoredOn)
	comment := ""
	if len(value.Note) > 0 {
		comment = value.Note[0].Text
	}
	code := value.Code.Concept.Coding[0]
	return requests.Order{ID: value.ID, PatientID: referenceID(value.Subject.Reference, "Patient"), PractitionerID: referenceID(value.Requester.Reference, "Practitioner"), LOINC: code.Code, Name: code.Display, Status: value.Status, Comment: comment, AuthoredAt: date, JSON: doc.JSON}
}
func (s *Source) Page(ctx context.Context, snapshot integration.Snapshot, status string, count int, next string) (requests.OrderPage, error) {
	page, err := s.client.ServiceRequestsPage(ctx, snapshot, status, count, next)
	if err != nil {
		return requests.OrderPage{}, boundaryError(err)
	}
	result := requests.OrderPage{Next: page.Next, Total: page.Total, Orders: make([]requests.Order, 0, len(page.Entries))}
	for _, entry := range page.Entries {
		result.Orders = append(result.Orders, order(entry))
	}
	return result, nil
}
func (s *Source) Order(ctx context.Context, snapshot integration.Snapshot, id string) (requests.Order, error) {
	doc, err := s.client.GetServiceRequest(ctx, snapshot, id)
	if err != nil {
		return requests.Order{}, boundaryError(err)
	}
	return order(doc), nil
}
func fullName(names []fhir.HumanName) string {
	return strings.Join(append([]string{names[0].Family}, names[0].Given...), " ")
}
func (s *Source) Patient(ctx context.Context, snapshot integration.Snapshot, id string) (requests.Patient, error) {
	doc, err := s.client.GetPatient(ctx, snapshot, id)
	if err != nil {
		return requests.Patient{}, boundaryError(err)
	}
	value := doc.Value
	return requests.Patient{ID: value.ID, Name: fullName(value.Name), BirthDate: value.BirthDate, Gender: value.Gender}, nil
}
func (s *Source) Practitioner(ctx context.Context, snapshot integration.Snapshot, id string) (requests.Practitioner, error) {
	doc, err := s.client.GetPractitioner(ctx, snapshot, id)
	if err != nil {
		return requests.Practitioner{}, boundaryError(err)
	}
	return requests.Practitioner{ID: doc.Value.ID, Name: fullName(doc.Value.Name), Active: *doc.Value.Active}, nil
}
func (s *Source) Result(ctx context.Context, snapshot integration.Snapshot, original requests.Order) (*requests.Result, error) {
	var request fhir.ServiceRequest
	if json.Unmarshal(original.JSON, &request) != nil {
		return nil, requests.ErrContract
	}
	doc, err := s.client.FindObservationByServiceRequest(ctx, snapshot, request)
	if err != nil || doc == nil {
		return nil, boundaryError(err)
	}
	value := doc.Value
	issued, _ := time.Parse(time.RFC3339, value.Issued)
	return &requests.Result{ID: value.ID, OrderID: referenceID(value.BasedOn[0].Reference, "ServiceRequest"), PatientID: referenceID(value.Subject.Reference, "Patient"), LOINC: value.Code.Coding[0].Code, Value: *value.ValueString, IssuedAt: issued}, nil
}

func boundaryError(err error) error {
	if err == nil {
		return nil
	}
	var failure *fhir.Error
	if errors.As(err, &failure) {
		return &requests.SourceError{Kind: failure.Kind, Status: failure.HTTPStatus, Code: failure.Code}
	}
	return &requests.SourceError{Kind: "transport", Code: "network"}
}
