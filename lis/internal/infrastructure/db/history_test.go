package db

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"laboratory-information-system/lis/internal/infrastructure/hisrequests"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/migrations"
)

func TestConfirmedHistoryTransactionAndOfflineRead(t *testing.T) {
	dsn := os.Getenv("LIS_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("set LIS_TEST_DB_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	schema := "lis_history_" + time.Now().Format("20060102150405.000000000")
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
	origin, _ := integration.ParseOrigin("https://offline.invalid")
	details.Snapshot = integration.Snapshot{EndpointID: "55555555-5555-4555-8555-555555555555", Version: 1, Origin: origin}
	if _, err = pool.Exec(ctx, `INSERT INTO integration_connections(id,his_endpoint_id,his_origin) VALUES('55555555-5555-4555-8555-555555555555','55555555-5555-4555-8555-555555555555','https://offline.invalid')`); err != nil {
		t.Fatal(err)
	}
	id, err := store.Save(ctx, details)
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if record.Details.Patient.Name != "Петров Алексей Андреевич" || record.Details.Practitioner.Name != "Иванов Иван Иванович" || record.Details.Result.Value != "5.6" || record.Details.Order.Status != "active" {
		t.Fatalf("snapshots lost or modified: %+v", record)
	}
	if _, err = store.Save(ctx, details); err == nil {
		t.Fatal("duplicate history accepted")
	}
	bad := details
	bad.Snapshot.EndpointID = "66666666-6666-4666-8666-666666666666"
	if _, err = store.Save(ctx, bad); err == nil {
		t.Fatal("missing endpoint accepted")
	}
	altered := *details.Result
	altered.Value = "wrong"
	bad = details
	bad.Result = &altered
	if _, err = store.Save(ctx, bad); err == nil {
		t.Fatal("snapshot/index mismatch accepted")
	}
	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM completed_analyses").Scan(&count); err != nil || count != 1 {
		t.Fatalf("rollback/uniqueness: count=%d err=%v", count, err)
	}
	recent, err := store.Recent(ctx)
	if err != nil || len(recent) != 1 || recent[0].ID != id {
		t.Fatalf("recent: %v", err)
	}
}
