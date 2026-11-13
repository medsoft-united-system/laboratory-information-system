// Package db provides PostgreSQL access without exposing database credentials.
package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, dsn string) (*Store, error) {
	if dsn == "" {
		return nil, errors.New("LIS_DB_DSN is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("LIS database unavailable")
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close()                         { s.pool.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *Store) HasConnection(ctx context.Context) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM integration_connections WHERE is_current)").Scan(&exists)
	return exists, err
}

func (s *Store) CompletedCount(ctx context.Context) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, historyRowsSQL+"SELECT count(*) FROM completed_analyses_history").Scan(&count)
	return count, err
}
