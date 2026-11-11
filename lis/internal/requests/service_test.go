package requests

import (
	"context"
	"errors"
	"testing"

	"laboratory-information-system/lis/internal/integration"
)

type snapshotStub struct {
	snapshot integration.Snapshot
	err      error
}

func (s snapshotStub) Snapshot(context.Context) (integration.Snapshot, error) {
	return s.snapshot, s.err
}

type sourceStub struct {
	order   Order
	patient Patient
	doctor  Practitioner
	result  *Result
	next    string
	err     error
	calls   int
}

func (s *sourceStub) Page(context.Context, integration.Snapshot, string, int, string) (OrderPage, error) {
	s.calls++
	return OrderPage{Orders: []Order{s.order}, Next: s.next}, s.err
}
func (s *sourceStub) Order(context.Context, integration.Snapshot, string) (Order, error) {
	s.calls++
	return s.order, s.err
}
func (s *sourceStub) Patient(context.Context, integration.Snapshot, string) (Patient, error) {
	return s.patient, s.err
}
func (s *sourceStub) Practitioner(context.Context, integration.Snapshot, string) (Practitioner, error) {
	return s.doctor, s.err
}
func (s *sourceStub) Result(context.Context, integration.Snapshot, Order) (*Result, error) {
	return s.result, s.err
}
func testSnapshot() integration.Snapshot {
	origin, _ := integration.ParseOrigin("https://his.example")
	return integration.Snapshot{EndpointID: "55555555-5555-4555-8555-555555555555", Version: 1, Origin: origin}
}
func testSource() *sourceStub {
	return &sourceStub{order: Order{ID: "11111111-1111-4111-8111-111111111111", PatientID: "22222222-2222-4222-8222-222222222222", PractitionerID: "33333333-3333-4333-8333-333333333333", Status: "active", LOINC: "2345-7", Name: "Glucose"}, patient: Patient{ID: "22222222-2222-4222-8222-222222222222", Name: "Петров Алексей Андреевич"}, doctor: Practitioner{ID: "33333333-3333-4333-8333-333333333333", Name: "Иванов Иван Иванович"}}
}

func TestQueueAndDetails(t *testing.T) {
	source := testSource()
	service := NewService(snapshotStub{snapshot: testSnapshot()}, source)
	queue, err := service.List(context.Background(), Query{Status: "active", Count: 20})
	if err != nil || len(queue.Rows) != 1 || queue.Rows[0].Patient.Name != "Петров Алексей Андреевич" {
		t.Fatalf("queue: %+v %v", queue, err)
	}
	details, err := service.Details(context.Background(), source.order.ID, nil)
	if err != nil || details.Practitioner.Name != "Иванов Иван Иванович" || details.Result != nil {
		t.Fatalf("details: %+v %v", details, err)
	}
	source.order.Status = "completed"
	if _, err = service.Details(context.Background(), source.order.ID, nil); err == nil {
		t.Fatal("completed order without a result accepted")
	}
	source.result = &Result{ID: "44444444-4444-4444-8444-444444444444", OrderID: source.order.ID, PatientID: source.order.PatientID, LOINC: source.order.LOINC, Value: "Отрицательно"}
	details, err = service.Details(context.Background(), source.order.ID, nil)
	if err != nil || details.Result == nil || details.Result.Value != "Отрицательно" {
		t.Fatalf("read-only completed: %v", err)
	}
	source.result.PatientID = source.order.PractitionerID
	if _, err = service.Details(context.Background(), source.order.ID, nil); err == nil {
		t.Fatal("result belongs to another patient")
	}
}

func TestStaleNavigationNeverCallsHIS(t *testing.T) {
	source := testSource()
	service := NewService(snapshotStub{snapshot: testSnapshot()}, source)
	expected := testSnapshot()
	expected.Version = 2
	if _, err := service.List(context.Background(), Query{Status: "active", Count: 20, Expected: &expected}); !errors.Is(err, integration.ErrChanged) {
		t.Fatalf("stale page: %v", err)
	}
	if _, err := service.Details(context.Background(), source.order.ID, &expected); !errors.Is(err, integration.ErrChanged) {
		t.Fatalf("stale details: %v", err)
	}
	if source.calls != 0 {
		t.Fatal("stale navigation reached HIS")
	}
}

func TestNoConnectionAndMissingPatient(t *testing.T) {
	source := testSource()
	service := NewService(snapshotStub{err: integration.ErrNotConfigured}, source)
	if _, err := service.List(context.Background(), Query{Status: "active", Count: 20}); !errors.Is(err, integration.ErrNotConfigured) {
		t.Fatal(err)
	}
	if source.calls != 0 {
		t.Fatal("HIS called without connection")
	}
	service = NewService(snapshotStub{snapshot: testSnapshot()}, source)
	source.patient.ID = "another-patient"
	if _, err := service.List(context.Background(), Query{Status: "active", Count: 20}); err == nil {
		t.Fatal("wrong patient shown in queue")
	}
	if _, err := service.Details(context.Background(), source.order.ID, nil); err == nil {
		t.Fatal("wrong patient shown in details")
	}
}

func TestRecoveryReadsResultEvenForActiveOrder(t *testing.T) {
	source := testSource()
	snapshot := testSnapshot()
	service := NewService(snapshotStub{snapshot: snapshot}, source)
	details, err := service.RecoveryDetails(context.Background(), source.order.ID, &snapshot)
	if err != nil || details.Result != nil {
		t.Fatalf("absent result: %v", err)
	}
	source.result = &Result{ID: "44444444-4444-4444-8444-444444444444", OrderID: source.order.ID, PatientID: source.order.PatientID, LOINC: source.order.LOINC, Value: "5.6"}
	details, err = service.RecoveryDetails(context.Background(), source.order.ID, &snapshot)
	if err != nil || details.Result == nil {
		t.Fatalf("result not recovered: %v", err)
	}
	source.result.PatientID = source.doctor.ID
	if _, err = service.RecoveryDetails(context.Background(), source.order.ID, &snapshot); err == nil {
		t.Fatal("foreign result accepted")
	}
}
