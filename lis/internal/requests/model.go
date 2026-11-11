// Package requests reads the HIS queue and order details without storing them.
package requests

import (
	"context"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

type Order struct {
	ID, PatientID, PractitionerID string
	Status, LOINC, Name, Comment  string
	AuthoredAt                    time.Time
	JSON                          []byte
}
type Patient struct {
	ID, Name, BirthDate, Gender string
	JSON                        []byte
}
type Practitioner struct {
	ID, Name string
	Active   bool
	JSON     []byte
}
type Result struct {
	ID, OrderID, PatientID, LOINC, Value string
	IssuedAt                             time.Time
	JSON                                 []byte
}
type OrderPage struct {
	Orders []Order
	Next   string
	Total  *int
}
type Row struct {
	Order   Order
	Patient Patient
}
type Queue struct {
	Rows     []Row
	Next     string
	Total    *int
	Snapshot integration.Snapshot
	Status   string
	Count    int
}
type Details struct {
	Order        Order
	Patient      Patient
	Practitioner Practitioner
	Result       *Result
	Snapshot     integration.Snapshot
}
type Query struct {
	Status   string
	Count    int
	Next     string
	Expected *integration.Snapshot
}

type SnapshotProvider interface {
	Snapshot(context.Context) (integration.Snapshot, error)
}

// Source deliberately exposes reads only. No medical POST or SQL port is part
// of T4, so viewing a queue/card cannot persist or perform an analysis.
type Source interface {
	Page(context.Context, integration.Snapshot, string, int, string) (OrderPage, error)
	Order(context.Context, integration.Snapshot, string) (Order, error)
	Patient(context.Context, integration.Snapshot, string) (Patient, error)
	Practitioner(context.Context, integration.Snapshot, string) (Practitioner, error)
	Result(context.Context, integration.Snapshot, Order) (*Result, error)
}

type problem string

func (p problem) Error() string { return string(p) }

const ErrInput problem = "Некорректный запрос страницы назначений"
const ErrContract problem = "HIS вернула несогласованные данные назначения или результата"

type ReadError struct {
	Resource string
	Cause    error
}

func (e *ReadError) Error() string {
	return "Не удалось получить данные: " + e.Resource
}
func (e *ReadError) Unwrap() error { return e.Cause }

// SourceError carries only safe machine fields, never remote diagnostics/URLs.
type SourceError struct {
	Kind           string
	Status         int
	Code           string
	UnknownOutcome bool
}

func (e *SourceError) Error() string { return "Ошибка чтения HIS" }
