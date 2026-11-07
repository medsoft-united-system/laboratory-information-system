// Package migrations owns the independent LIS PostgreSQL schema.
package migrations

import (
	"context"
	"database/sql"
	"embed"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// scripts contains immutable build assets. go:embed requires package scope;
// all migration configuration and version state belong to the local provider.
//
//go:embed *.sql
var scripts embed.FS

// Apply uses a Goose provider with a PostgreSQL session lock. Each SQL migration
// is transactional. Down remains an explicit destructive developer operation.
func Apply(ctx context.Context, db *sql.DB, down bool) error {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, scripts,
		goose.WithSessionLocker(locker), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return err
	}
	if down {
		_, err = provider.DownTo(ctx, 0)
	} else {
		_, err = provider.Up(ctx)
	}
	return err
}
