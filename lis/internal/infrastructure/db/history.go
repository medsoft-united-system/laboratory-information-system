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
	return s.save(ctx, details, false)
}

// Restore never updates snapshots; the unique keys serialize concurrent recoveries.
func (s *Store) Restore(ctx context.Context, details requests.Details) (string, error) {
	return s.save(ctx, details, true)
}
func (s *Store) save(ctx context.Context, details requests.Details, idempotent bool) (string, error) {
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
	var origin string
	if err = tx.QueryRow(ctx, `SELECT regexp_replace(his_origin, ':443$', '') FROM integration_connections WHERE his_endpoint_id=$1`, details.Snapshot.EndpointID).Scan(&origin); err != nil {
		return "", errors.New("history source unavailable")
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('lis-history:' || $1, 0))`, origin); err != nil {
		return "", errors.New("history unavailable")
	}
	existing, err := existingHistory(ctx, tx, origin, details)
	if err == nil {
		if !idempotent {
			return "", analyses.ErrHistoryConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return "", errors.New("history commit failed")
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var id string
	query := `INSERT INTO completed_analyses(id,his_endpoint_id,service_request_id,observation_id,patient_id,practitioner_id,loinc_code,test_name,patient_name,result_value,authored_at,issued_at,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot) VALUES(gen_random_uuid(),$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`
	if idempotent {
		query += " ON CONFLICT DO NOTHING"
	}
	err = tx.QueryRow(ctx, query+" RETURNING id::text", details.Snapshot.EndpointID, details.Order.ID, r.ID, details.Patient.ID, details.Practitioner.ID, details.Order.LOINC, details.Order.Name, details.Patient.Name, r.Value, details.Order.AuthoredAt, r.IssuedAt, details.Order.JSON, details.Patient.JSON, details.Practitioner.JSON, r.JSON).Scan(&id)
	if idempotent && errors.Is(err, pgx.ErrNoRows) {
		id, err = existingHistory(ctx, tx, origin, details)
	}

	if errors.Is(err, analyses.ErrHistoryConflict) {
		return "", err
	}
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
	err := s.pool.QueryRow(ctx, `SELECT h.id::text,h.his_endpoint_id::text,h.saved_at,h.service_request_snapshot,h.patient_snapshot,h.practitioner_snapshot,h.observation_snapshot,c.display_name,c.his_origin FROM completed_analyses h JOIN integration_connections c ON c.his_endpoint_id=h.his_endpoint_id WHERE h.id=$1`, id).Scan(&record.ID, &record.EndpointID, &record.SavedAt, &order, &patient, &doctor, &result, &record.ConnectionName, &record.Origin)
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

func sameResult(a, b requests.Details) bool {
	return strings.EqualFold(a.Result.ID, b.Result.ID) && strings.EqualFold(a.Order.ID, b.Order.ID) && strings.EqualFold(a.Patient.ID, b.Patient.ID) && strings.EqualFold(a.Practitioner.ID, b.Practitioner.ID) && a.Order.LOINC == b.Order.LOINC && a.Result.Value == b.Result.Value && a.Result.IssuedAt.Equal(b.Result.IssuedAt) && a.Order.AuthoredAt.Equal(b.Order.AuthoredAt)
}
func (s *Store) Recent(ctx context.Context) ([]analyses.Record, error) {
	page, err := s.List(ctx, analyses.HistoryQuery{Limit: 20})
	return page.Records, err
}
func (s *Store) List(ctx context.Context, q analyses.HistoryQuery) (analyses.HistoryPage, error) {
	if !q.Valid() {
		return analyses.HistoryPage{}, errors.New("invalid history query")
	}
	pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.TrimSpace(q.Search)) + "%"
	rows, err := s.pool.Query(ctx, historyRowsSQL+`SELECT h.id::text,h.his_endpoint_id::text,h.saved_at,h.service_request_snapshot,h.patient_snapshot,h.practitioner_snapshot,h.observation_snapshot,h.display_name,h.his_origin FROM completed_analyses_history h WHERE ($1='' OR patient_name ILIKE $2 OR test_name ILIKE $2 OR loinc_code ILIKE $2 OR result_value ILIKE $2 OR service_request_id::text ILIKE $2 OR observation_id::text ILIKE $2 OR h.his_endpoint_id::text ILIKE $2) AND ($3::timestamptz IS NULL OR (h.saved_at,h.id)<($3::timestamptz,$4::uuid)) ORDER BY h.saved_at DESC,h.id DESC LIMIT $5`, strings.TrimSpace(q.Search), pattern, nullableTime(q.Before), nullableID(q), q.Limit+1)
	if err != nil {
		return analyses.HistoryPage{}, errors.New("history unavailable")
	}
	defer rows.Close()
	page := analyses.HistoryPage{Records: make([]analyses.Record, 0, q.Limit)}
	for rows.Next() {
		var r analyses.Record
		var order, patient, doctor, result []byte
		if rows.Scan(&r.ID, &r.EndpointID, &r.SavedAt, &order, &patient, &doctor, &result, &r.ConnectionName, &r.Origin) != nil {
			return analyses.HistoryPage{}, errors.New("history unavailable")
		}
		if len(page.Records) == q.Limit {
			page.More = true
			break
		}
		r.Details, err = hisrequests.ArchivedDetails(order, patient, doctor, result)
		if err != nil {
			return analyses.HistoryPage{}, errors.New("invalid history record")
		}
		page.Records = append(page.Records, r)
	}
	if rows.Err() != nil {
		return analyses.HistoryPage{}, errors.New("history unavailable")
	}
	return page, nil
}
func nullableID(q analyses.HistoryQuery) any {
	if q.BeforeID == "" {
		return nil
	}
	return q.BeforeID
}

func existingHistory(ctx context.Context, tx pgx.Tx, origin string, details requests.Details) (string, error) {
	rows, err := tx.Query(ctx, historyRowsSQL+`SELECT id::text,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot FROM completed_analyses_history WHERE history_origin=$1 AND (service_request_id=$2 OR observation_id=$3)`, origin, details.Order.ID, details.Result.ID)
	if err != nil {
		return "", errors.New("history lookup failed")
	}
	defer rows.Close()
	var found string
	for rows.Next() {
		var id string
		var orderJSON, patientJSON, doctorJSON, resultJSON []byte
		if err = rows.Scan(&id, &orderJSON, &patientJSON, &doctorJSON, &resultJSON); err != nil {
			return "", errors.New("history lookup failed")
		}
		existing, err := hisrequests.ArchivedDetails(orderJSON, patientJSON, doctorJSON, resultJSON)
		if err != nil {
			return "", errors.New("invalid history record")
		}
		if found != "" || !sameResult(existing, details) {
			return "", analyses.ErrHistoryConflict
		}
		found = id
	}
	if rows.Err() != nil {
		return "", errors.New("history lookup failed")
	}
	if found == "" {
		return "", pgx.ErrNoRows
	}
	return found, nil
}
