package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"laboratory-information-system/lis/internal/analyses"
	"os"
	"path/filepath"
	"sync"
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
	if _, err = pool.Exec(ctx, "UPDATE integration_connections SET display_name='Клиника А'"); err != nil {
		t.Fatal(err)
	}
	id, err := store.Save(ctx, details)
	if err != nil {
		t.Fatal(err)
	}
	found, err := store.Lookup(ctx, details.Snapshot.EndpointID, []string{details.Order.ID, "99999999-9999-4999-8999-999999999999"})
	if err != nil || len(found) != 1 || found[details.Order.ID] != id {
		t.Fatalf("presence: %v", err)
	}
	found, err = store.Lookup(ctx, "66666666-6666-4666-8666-666666666666", []string{details.Order.ID})
	if err != nil || len(found) != 0 {
		t.Fatal("history presence crossed HIS identity")
	}
	if _, err = store.Lookup(ctx, details.Snapshot.EndpointID, []string{"bad-id"}); err == nil {
		t.Fatal("invalid presence query accepted")
	}
	record, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if record.ConnectionName != "Клиника А" || record.Origin != "https://offline.invalid" {
		t.Fatal("history source missing")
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
	// Repeated/concurrent recovery must preserve the original snapshots and saved_at.
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			restored, err := store.Restore(ctx, details)
			if err != nil || restored != id {
				t.Errorf("restore: %s %v", restored, err)
			}
		}()
	}
	group.Wait()
	after, err := store.Get(ctx, id)
	if err != nil || !after.SavedAt.Equal(record.SavedAt) || !bytes.Equal(after.Details.Order.JSON, record.Details.Order.JSON) {
		t.Fatal("restore rewrote immutable history")
	}
	changed := details
	changedResult := *details.Result
	changedResult.JSON = bytes.ReplaceAll(changedResult.JSON, []byte("5.6"), []byte("6.7"))
	changedResult.Value = "6.7"
	changed.Result = &changedResult
	if _, err = store.Restore(ctx, changed); !errors.Is(err, analyses.ErrHistoryConflict) {
		t.Fatalf("conflicting recovery: %v", err)
	}
	// The same medical UUIDs from another HIS are independent.
	other := details
	other.Snapshot.EndpointID = "66666666-6666-4666-8666-666666666666"
	if _, err = pool.Exec(ctx, `INSERT INTO integration_connections(id,his_endpoint_id,his_origin) VALUES('66666666-6666-4666-8666-666666666666','66666666-6666-4666-8666-666666666666','https://other.invalid')`); err != nil {
		t.Fatal(err)
	}

	inserted := make(chan string, 8)
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			newID, err := store.Restore(ctx, other)
			if err != nil {
				t.Error(err)
			}
			inserted <- newID
		}()
	}
	group.Wait()
	close(inserted)
	if _, err = pool.Exec(ctx, "UPDATE integration_connections SET display_name='Клиника Б' WHERE his_endpoint_id='66666666-6666-4666-8666-666666666666'"); err != nil {
		t.Fatal(err)
	}
	otherID := ""
	for newID := range inserted {
		if newID == id || newID == "" || (otherID != "" && newID != otherID) {
			t.Fatal("concurrent insertion/endpoint collision")
		}
		otherID = newID
	}

	for i := 0; i < 23; i++ {
		orderID := fmt.Sprintf("11111111-1111-4111-8111-%012d", i+100)
		obsID := fmt.Sprintf("44444444-4444-4444-8444-%012d", i+100)
		orderJSON := bytes.ReplaceAll(details.Order.JSON, []byte(details.Order.ID), []byte(orderID))
		obsJSON := bytes.ReplaceAll(details.Result.JSON, []byte(details.Order.ID), []byte(orderID))
		obsJSON = bytes.ReplaceAll(obsJSON, []byte(details.Result.ID), []byte(obsID))
		row, err := hisrequests.ArchivedDetails(orderJSON, details.Patient.JSON, details.Practitioner.JSON, obsJSON)
		if err != nil {
			t.Fatal(err)
		}
		row.Snapshot = details.Snapshot
		if _, err = store.Save(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	// Equal timestamps force the UUID tie-breaker to matter.
	if _, err = pool.Exec(ctx, "UPDATE completed_analyses SET saved_at='2026-11-11T12:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	query := analyses.HistoryQuery{Limit: 7, Search: "Петров"}
	seen := map[string]bool{}
	for {
		page, err := store.List(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Records {
			if seen[row.ID] {
				t.Fatal("page repeated a row")
			}
			seen[row.ID] = true
		}
		if !page.More {
			break
		}
		last := page.Records[len(page.Records)-1]
		query.Before = last.SavedAt
		query.BeforeID = last.ID
	}
	if len(seen) != 25 {
		t.Fatalf("paging lost rows: %d", len(seen))
	}
	for _, search := range []string{"%", "_", "' OR true --", "absent patient"} {
		page, err := store.List(ctx, analyses.HistoryQuery{Limit: 20, Search: search})
		if err != nil || len(page.Records) != 0 {
			t.Fatalf("literal search %q: %v", search, err)
		}
	}
	page, err := store.List(ctx, analyses.HistoryQuery{Limit: 20, Search: other.Snapshot.EndpointID})
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != otherID || page.Records[0].ConnectionName != "Клиника Б" {
		t.Fatal("endpoint search failed")
	}

}
