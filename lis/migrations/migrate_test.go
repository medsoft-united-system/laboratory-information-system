package migrations

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

func newMigrationTestDatabase(t *testing.T) (context.Context, *pgx.Conn, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("LIS_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("set LIS_TEST_DB_DSN to a dedicated test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn.Close(cleanup)
	})
	// A private schema isolates the test from existing tables and concurrent runs.
	schema := "lis_test_" + time.Now().Format("20060102150405.000000000")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(cleanup, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	})
	if _, err = conn.Exec(ctx, "SET search_path TO "+quoted); err != nil {
		t.Fatal(err)
	}
	config := conn.Config().Copy()
	config.RuntimeParams["search_path"] = quoted
	migrationDB := stdlib.OpenDB(*config)
	t.Cleanup(func() {
		if err := migrationDB.Close(); err != nil {
			t.Errorf("close migration database: %v", err)
		}
	})
	return ctx, conn, migrationDB
}

func TestMigrationRoundTrip(t *testing.T) {
	ctx, conn, migrationDB := newMigrationTestDatabase(t)
	var err error
	// Two independent providers may start against a database left at legacy down.
	if _, err = conn.Exec(ctx, "CREATE TABLE schema_migrations(version integer PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { results <- Apply(ctx, migrationDB, false) }()
	}
	for i := 0; i < 2; i++ {
		if err = <-results; err != nil {
			t.Fatalf("concurrent startup: %v", err)
		}
	}
	for _, down := range []bool{false, false, true, true, false} {
		if err = Apply(ctx, migrationDB, down); err != nil {
			t.Fatalf("down=%v: %v", down, err)
		}
	}
	if _, err = conn.Exec(ctx, `INSERT INTO integration_connections(id,his_endpoint_id,his_origin) VALUES('11111111-1111-4111-8111-111111111111','22222222-2222-4222-8222-222222222222','https://his.example')`); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO completed_analyses(id,his_endpoint_id,service_request_id,observation_id,patient_id,practitioner_id,loinc_code,test_name,patient_name,result_value,authored_at,issued_at,service_request_snapshot,patient_snapshot,practitioner_snapshot,observation_snapshot) VALUES($1,'22222222-2222-4222-8222-222222222222',$2,$3,'55555555-5555-4555-8555-555555555555','66666666-6666-4666-8666-666666666666','2345-7','Glucose','Test Patient','Отрицательно',now(),now(),'{}','{}','{}','{}')`
	order := "33333333-3333-4333-8333-333333333333"
	observation := "44444444-4444-4444-8444-444444444444"
	if _, err = conn.Exec(ctx, insert, "77777777-7777-4777-8777-777777777777", order, observation); err != nil {
		t.Fatal(err)
	}
	// Simulate the version ledger used by the original PR, keeping real data.
	if _, err = conn.Exec(ctx, "ALTER TABLE integration_connections DROP COLUMN is_current; DROP TABLE goose_db_version; CREATE TABLE schema_migrations(version integer PRIMARY KEY); INSERT INTO schema_migrations VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	if err = Apply(ctx, migrationDB, false); err != nil {
		t.Fatalf("legacy upgrade: %v", err)
	}
	var retained int
	if err = conn.QueryRow(ctx, "SELECT count(*) FROM completed_analyses").Scan(&retained); err != nil || retained != 1 {
		t.Fatalf("upgrade lost history: count=%d err=%v", retained, err)
	}
	var legacy bool
	if err = conn.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&legacy); err != nil || legacy {
		t.Fatalf("legacy ledger still present: %v", err)
	}
	for _, tc := range []struct{ name, order, observation string }{
		{"duplicate order", order, "88888888-8888-4888-8888-888888888888"},
		{"duplicate observation", "99999999-9999-4999-8999-999999999999", observation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := conn.Exec(ctx, insert, "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", tc.order, tc.observation)
			var pgerr *pgconn.PgError
			if !errors.As(err, &pgerr) || pgerr.Code != "23505" {
				t.Fatalf("want unique violation, got %v", err)
			}
		})
	}
	var tables int
	if err = conn.QueryRow(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema()").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 3 {
		t.Fatalf("got %d tables, want settings, history, migrations only", tables)
	}
}

func TestMigrationRejectsInvalidLegacyState(t *testing.T) {
	for _, tc := range []struct {
		name, prepare, versions string
	}{
		{"unknown version", "DELETE FROM schema_migrations; INSERT INTO schema_migrations VALUES(2)", "2"},
		{"mixed versions", "INSERT INTO schema_migrations VALUES(2)", "1,2"},
		{"missing settings", "DROP TABLE integration_connections CASCADE", "1"},
		{"missing history", "DROP TABLE completed_analyses", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, conn, migrationDB := newMigrationTestDatabase(t)
			if err := Apply(ctx, migrationDB, false); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(ctx, "ALTER TABLE integration_connections DROP COLUMN is_current; DROP TABLE goose_db_version; CREATE TABLE schema_migrations(version integer PRIMARY KEY); INSERT INTO schema_migrations VALUES(1)"); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(ctx, tc.prepare); err != nil {
				t.Fatal(err)
			}
			if err := Apply(ctx, migrationDB, false); err == nil {
				t.Fatal("invalid legacy state was accepted")
			}
			var versions string
			if err := conn.QueryRow(ctx, "SELECT string_agg(version::text, ',' ORDER BY version) FROM schema_migrations").Scan(&versions); err != nil || versions != tc.versions {
				t.Fatalf("legacy ledger changed: versions=%q err=%v", versions, err)
			}
			var adopted bool
			if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM goose_db_version WHERE version_id=1 AND is_applied)").Scan(&adopted); err != nil || adopted {
				t.Fatalf("invalid schema marked as migrated: adopted=%v err=%v", adopted, err)
			}
		})
	}
}
