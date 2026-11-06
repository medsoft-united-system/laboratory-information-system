// Package migrations owns the independent LIS PostgreSQL schema.
package migrations

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
)

//go:embed *.sql
var scripts embed.FS

// Apply serializes schema changes and applies each migration atomically.
// Down is an explicit destructive developer operation, never run on startup.
func Apply(ctx context.Context, conn *pgx.Conn, down bool) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(732031001)"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version integer PRIMARY KEY)"); err != nil {
		return err
	}
	var applied bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=1)").Scan(&applied); err != nil {
		return err
	}
	if applied == !down {
		return tx.Commit(ctx)
	}
	name, update := "001_initial.up.sql", "INSERT INTO schema_migrations(version) VALUES(1)"
	if down {
		name, update = "001_initial.down.sql", "DELETE FROM schema_migrations WHERE version=1"
	}
	script, err := scripts.ReadFile(name)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, string(script)); err != nil {
		return fmt.Errorf("migration %s: %w", name, err)
	}
	if _, err = tx.Exec(ctx, update); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
