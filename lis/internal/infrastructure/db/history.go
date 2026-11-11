package db

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/domain"
	"laboratory-information-system/lis/internal/infrastructure/hisrequests"
	"laboratory-information-system/lis/internal/requests"
)

func (s *Store) Save(ctx context.Context, details requests.Details) (string, error) {
	if details.Result == nil {
		return "", errors.New("unconfirmed result cannot be saved")
	}
	r := details.Result
	// Validate all four immutable snapshots before opening the local transaction.
	parsed, err := hisrequests.ArchivedDetails(details.Order.JSON, details.Patient.JSON, details.Practitioner.JSON, r.JSON)
	if err != nil || !strings.EqualFold(parsed.Order.ID, details.Order.ID) || !strings.EqualFold(parsed.Result.ID, r.ID) || parsed.Result.Value != r.Value || !parsed.Result.IssuedAt.Equal(r.IssuedAt) {
		return "", errors.New("invalid history snapshots")
	}
	parsed.Snapshot = details.Snapshot
	details = parsed
	r = details.Result
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", errors.New("history unavailable")
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO completed_analyses(id,his_endpoint_id,service_request_id,observation_id,patient_id,practitioner_id,loinc_code,test_name,patient_name,result_value,authored_at,issued_at,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot) VALUES(gen_random_uuid(),$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING id::text`, details.Snapshot.EndpointID, details.Order.ID, r.ID, details.Patient.ID, details.Practitioner.ID, details.Order.LOINC, details.Order.Name, details.Patient.Name, r.Value, details.Order.AuthoredAt, r.IssuedAt, details.Order.JSON, details.Patient.JSON, details.Practitioner.JSON, r.JSON).Scan(&id)
	if err != nil {
		return "", errors.New("history insert failed")
	}
	if err = tx.Commit(ctx); err != nil {
		return "", errors.New("history commit failed")
	}
	return id, nil
}
func (s *Store) Get(ctx context.Context, id string) (analyses.Record, error) {
	if !domain.ValidID(id) {
		return analyses.Record{}, errors.New("invalid history id")
	}
	var record analyses.Record
	var order, patient, doctor, result []byte
	err := s.pool.QueryRow(ctx, `SELECT id::text,his_endpoint_id::text,saved_at,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot FROM completed_analyses WHERE id=$1`, id).Scan(&record.ID, &record.EndpointID, &record.SavedAt, &order, &patient, &doctor, &result)
	if errors.Is(err, pgx.ErrNoRows) {
		return analyses.Record{}, analyses.ErrNotFound
	}
	if err != nil {
		return analyses.Record{}, errors.New("history record unavailable")
	}
	record.Details, err = hisrequests.ArchivedDetails(order, patient, doctor, result)
	if err != nil {
		return analyses.Record{}, errors.New("invalid history record")
	}
	return record, nil
}
func (s *Store) Recent(ctx context.Context) ([]analyses.Record, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text,his_endpoint_id::text,saved_at,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot FROM completed_analyses ORDER BY saved_at DESC,id LIMIT 20`)
	if err != nil {
		return nil, errors.New("history unavailable")
	}
	defer rows.Close()
	records := make([]analyses.Record, 0)
	for rows.Next() {
		var r analyses.Record
		var order, patient, doctor, result []byte
		if rows.Scan(&r.ID, &r.EndpointID, &r.SavedAt, &order, &patient, &doctor, &result) != nil {
			return nil, errors.New("history unavailable")
		}
		r.Details, err = hisrequests.ArchivedDetails(order, patient, doctor, result)
		if err != nil {
			return nil, errors.New("invalid history record")
		}
		records = append(records, r)
	}
	if rows.Err() != nil {
		return nil, errors.New("history unavailable")
	}
	return records, nil
}
