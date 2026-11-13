package db

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/infrastructure/hisrequests"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/migrations"
)

func TestHistoryReconnectUsesExistingResultAndCollapsesLegacyCopies(t *testing.T) {
	dsn := os.Getenv("LIS_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("set LIS_TEST_DB_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	schema := "lis_history_reconnect_" + time.Now().Format("20060102150405.000000000")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
	config := conn.Config().Copy()
	config.RuntimeParams["search_path"] = quoted
	database := stdlib.OpenDB(*config)
	defer database.Close()
	if err = migrations.Apply(ctx, database, false); err != nil {
		t.Fatal(err)
	}
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	poolConfig.ConnConfig.RuntimeParams["search_path"] = quoted
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{pool: pool}
	defer store.Close()
	load := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tests", "Fixtures", "Lab3", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	details, err := hisrequests.ArchivedDetails(load("service-request-active.json"), load("patient.json"), load("practitioner.json"), load("observation-final.json"))
	if err != nil {
		t.Fatal(err)
	}
	origin, err := integration.ParseOrigin("https://reconnect.invalid")
	if err != nil {
		t.Fatal(err)
	}
	endpoints := []string{
		"55555555-5555-4555-8555-555555555555",
		"66666666-6666-4666-8666-666666666666",
		"77777777-7777-4777-8777-777777777777",
	}
	for _, endpoint := range endpoints {
		if _, err = pool.Exec(ctx, `INSERT INTO integration_connections(id,his_endpoint_id,his_origin,display_name) VALUES($1,$1,$2,'Клиника')`, endpoint, origin.String()); err != nil {
			t.Fatal(err)
		}
	}
	details.Snapshot = integration.Snapshot{EndpointID: endpoints[0], Origin: origin, Version: 1}
	canonical, err := store.Save(ctx, details)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	if _, err = pool.Exec(ctx, "UPDATE completed_analyses SET saved_at=$1 WHERE id=$2", at, canonical); err != nil {
		t.Fatal(err)
	}
	copies := []string{"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"}
	for index, endpoint := range endpoints[1:] {
		_, err = pool.Exec(ctx, `INSERT INTO completed_analyses(id,his_endpoint_id,service_request_id,observation_id,patient_id,practitioner_id,loinc_code,test_name,patient_name,result_value,authored_at,issued_at,saved_at,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot)
			SELECT $1,$2,service_request_id,observation_id,patient_id,practitioner_id,loinc_code,test_name,patient_name,result_value,authored_at,issued_at,$3,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot FROM completed_analyses WHERE id=$4`, copies[index], endpoint, at.Add(time.Duration(index+1)*time.Minute), canonical)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, endpoint := range endpoints {
		found, err := store.Lookup(ctx, endpoint, []string{details.Order.ID})
		if err != nil || found[details.Order.ID] != canonical {
			t.Fatalf("reconnected endpoint cannot find the original history: %v", err)
		}
	}
	page, err := store.List(ctx, analyses.HistoryQuery{Limit: 20})
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != canonical || page.More {
		t.Fatalf("legacy copies remain visible in history: %v", err)
	}
	if count, err := store.CompletedCount(ctx); err != nil || count != 1 {
		t.Fatalf("history count includes repeated connection copies: count=%d err=%v", count, err)
	}

	var group sync.WaitGroup
	for index := 0; index < 12; index++ {
		group.Add(1)
		go func(endpoint string) {
			defer group.Done()
			attempt := details
			attempt.Snapshot.EndpointID = endpoint
			id, err := store.Restore(ctx, attempt)
			if err != nil || id != canonical {
				t.Errorf("recovery across reconnections did not return the original: %s %v", id, err)
			}
		}(endpoints[index%len(endpoints)])
	}
	group.Wait()
	var physicalCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM completed_analyses").Scan(&physicalCount); err != nil || physicalCount != 3 {
		t.Fatalf("recovery created new physical copies: count=%d err=%v", physicalCount, err)
	}
	original, err := store.Get(ctx, canonical)
	if err != nil || !original.SavedAt.Equal(at) || original.Details.Result.Value != details.Result.Value {
		t.Fatalf("recovery rewrote the original history: %v", err)
	}
	changed := details
	changedResult := *details.Result
	changedResult.Value = "6.7"
	changedResult.JSON = bytes.ReplaceAll(changedResult.JSON, []byte("5.6"), []byte("6.7"))
	changed.Result = &changedResult
	changed.Snapshot.EndpointID = endpoints[1]
	if _, err = store.Restore(ctx, changed); !errors.Is(err, analyses.ErrHistoryConflict) {
		t.Fatalf("conflicting result was accepted after reconnection: %v", err)
	}

	otherOrigin, err := integration.ParseOrigin("https://independent.invalid")
	if err != nil {
		t.Fatal(err)
	}
	otherEndpoint := "88888888-8888-4888-8888-888888888888"
	if _, err = pool.Exec(ctx, `INSERT INTO integration_connections(id,his_endpoint_id,his_origin,display_name) VALUES($1,$1,$2,'Другая клиника')`, otherEndpoint, otherOrigin.String()); err != nil {
		t.Fatal(err)
	}
	other := details
	other.Snapshot = integration.Snapshot{EndpointID: otherEndpoint, Origin: otherOrigin, Version: 1}
	independent, err := store.Restore(ctx, other)
	if err != nil || independent == canonical || independent == "" {
		t.Fatalf("different HIS lost its independent history: %v", err)
	}
	found, err := store.Lookup(ctx, otherEndpoint, []string{details.Order.ID})
	if err != nil || found[details.Order.ID] != independent {
		t.Fatalf("history presence crossed origins: %v", err)
	}
	page, err = store.List(ctx, analyses.HistoryQuery{Limit: 20})
	if err != nil || len(page.Records) != 2 || page.More {
		t.Fatalf("separate HIS result was hidden: %v", err)
	}
	if count, err := store.CompletedCount(ctx); err != nil || count != 2 {
		t.Fatalf("separate HIS count: count=%d err=%v", count, err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM completed_analyses").Scan(&physicalCount); err != nil || physicalCount != 4 {
		t.Fatalf("historical rows were lost or duplicated: count=%d err=%v", physicalCount, err)
	}
}
