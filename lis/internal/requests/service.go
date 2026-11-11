package requests

import (
	"context"
	"strings"

	"laboratory-information-system/lis/internal/domain"
	"laboratory-information-system/lis/internal/integration"
)

type Service struct {
	snapshots SnapshotProvider
	source    Source
}

func NewService(snapshots SnapshotProvider, source Source) *Service {
	return &Service{snapshots: snapshots, source: source}
}

func (s *Service) snapshot(ctx context.Context, expected *integration.Snapshot) (integration.Snapshot, error) {
	current, err := s.snapshots.Snapshot(ctx)
	if err != nil {
		return integration.Snapshot{}, err
	}
	if expected != nil && (current.EndpointID != expected.EndpointID || current.Version != expected.Version || current.Origin.String() != expected.Origin.String()) {
		return integration.Snapshot{}, integration.ErrChanged
	}
	return current, nil
}

func (s *Service) List(ctx context.Context, query Query) (Queue, error) {
	if (query.Status != "active" && query.Status != "completed") || query.Count < 1 || query.Count > 100 || (query.Next != "" && query.Expected == nil) {
		return Queue{}, ErrInput
	}
	snapshot, err := s.snapshot(ctx, query.Expected)
	if err != nil {
		return Queue{}, err
	}
	page, err := s.source.Page(ctx, snapshot, query.Status, query.Count, query.Next)
	if err != nil {
		return Queue{}, &ReadError{Resource: "назначения", Cause: err}
	}
	result := Queue{Snapshot: snapshot, Status: query.Status, Count: query.Count, Next: page.Next, Total: page.Total, Rows: make([]Row, 0, len(page.Orders))}
	// Cache only within this HTTP operation, never in the LIS database.
	patients := make(map[string]Patient)
	for _, order := range page.Orders {
		if order.Status != query.Status {
			return Queue{}, ErrContract
		}
		patient, ok := patients[order.PatientID]
		if !ok {
			patient, err = s.source.Patient(ctx, snapshot, order.PatientID)
			if err != nil {
				return Queue{}, &ReadError{Resource: "пациент", Cause: err}
			}
			patients[order.PatientID] = patient
		}
		if !strings.EqualFold(patient.ID, order.PatientID) {
			return Queue{}, ErrContract
		}
		result.Rows = append(result.Rows, Row{Order: order, Patient: patient})
	}
	return result, nil
}

func (s *Service) Details(ctx context.Context, id string, expected *integration.Snapshot) (Details, error) {
	return s.details(ctx, id, expected, false)
}

// RecoveryDetails explicitly searches Observation even when the order is active.
func (s *Service) RecoveryDetails(ctx context.Context, id string, expected *integration.Snapshot) (Details, error) {
	return s.details(ctx, id, expected, true)
}
func (s *Service) details(ctx context.Context, id string, expected *integration.Snapshot, findResult bool) (Details, error) {
	if !domain.ValidID(id) {
		return Details{}, ErrInput
	}
	snapshot, err := s.snapshot(ctx, expected)
	if err != nil {
		return Details{}, err
	}
	order, err := s.source.Order(ctx, snapshot, id)
	if err != nil {
		return Details{}, &ReadError{Resource: "назначение", Cause: err}
	}
	if !strings.EqualFold(order.ID, id) || (order.Status != "active" && order.Status != "completed") {
		return Details{}, ErrContract
	}
	patient, err := s.source.Patient(ctx, snapshot, order.PatientID)
	if err != nil {
		return Details{}, &ReadError{Resource: "пациент", Cause: err}
	}
	doctor, err := s.source.Practitioner(ctx, snapshot, order.PractitionerID)
	if err != nil {
		return Details{}, &ReadError{Resource: "назначивший врач", Cause: err}
	}
	if !strings.EqualFold(patient.ID, order.PatientID) || !strings.EqualFold(doctor.ID, order.PractitionerID) {
		return Details{}, ErrContract
	}
	details := Details{Snapshot: snapshot, Order: order, Patient: patient, Practitioner: doctor}
	if order.Status == "completed" || findResult {
		result, err := s.source.Result(ctx, snapshot, order)
		if err != nil {
			return Details{}, &ReadError{Resource: "результат", Cause: err}
		}
		if result == nil && order.Status == "active" {
			return details, nil
		}
		if result == nil || !strings.EqualFold(result.OrderID, order.ID) || !strings.EqualFold(result.PatientID, order.PatientID) || result.LOINC != order.LOINC {
			return Details{}, ErrContract
		}
		details.Result = result
	}
	return details, nil
}
