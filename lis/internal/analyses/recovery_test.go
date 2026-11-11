package analyses

import (
	"context"
	"errors"
	"testing"

	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

type recoveryReader struct {
	d   requests.Details
	err error
}

func (r recoveryReader) RecoveryDetails(context.Context, string, *integration.Snapshot) (requests.Details, error) {
	return r.d, r.err
}

type recoveryStore struct {
	calls int
	err   error
}

func (s *recoveryStore) Restore(context.Context, requests.Details) (string, error) {
	s.calls++
	return "66666666-6666-4666-8666-666666666666", s.err
}
func TestRecoveryOnlyPersistsConfirmedRead(t *testing.T) {
	for _, kind := range []string{"found", "absent", "read failure", "db failure"} {
		t.Run(kind, func(t *testing.T) {
			d := fixture().details
			d.Result = &requests.Result{ID: "44444444-4444-4444-8444-444444444444", OrderID: d.Order.ID, PatientID: d.Order.PatientID, LOINC: d.Order.LOINC}
			reader := recoveryReader{d: d}
			store := &recoveryStore{}
			switch kind {
			case "absent":
				reader.d.Result = nil
			case "read failure":
				reader.err = requests.ErrContract
			case "db failure":
				store.err = errors.New("private DB error")
			}
			service := NewRecovery(reader, store)
			_, err := service.Restore(context.Background(), d.Order.ID, &d.Snapshot)
			if kind == "found" && err != nil {
				t.Fatal(err)
			}
			if kind != "found" && err == nil {
				t.Fatal("unconfirmed restore succeeded")
			}
			if kind == "absent" && !errors.Is(err, ErrNoResult) {
				t.Fatal(err)
			}
			if (kind == "absent" || kind == "read failure") && store.calls != 0 {
				t.Fatal("unconfirmed data persisted")
			}
		})
	}
}
