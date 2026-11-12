package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"laboratory-information-system/lis/internal/integration"
)

type Connections struct{ pool *pgxpool.Pool }

func (s *Store) Connections() *Connections { return &Connections{pool: s.pool} }

type connectionSession struct{ conn *pgxpool.Conn }

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func currentConnection(ctx context.Context, q rowQuerier) (*integration.Connection, error) {
	c := new(integration.Connection)
	var accessExpires, refreshExpires *time.Time
	err := q.QueryRow(ctx, `SELECT id::text,his_endpoint_id::text,his_origin,configuration_version,api_key_ciphertext,access_token_ciphertext,refresh_token_ciphertext,access_expires_at,refresh_expires_at,requires_reconnection,display_name,connected_once,is_disconnected FROM integration_connections WHERE is_current`).Scan(&c.ID, &c.EndpointID, &c.Origin, &c.Version, &c.Key, &c.Access, &c.Refresh, &accessExpires, &refreshExpires, &c.Reconnect, &c.Name, &c.ConnectedOnce, &c.Disconnected)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("Хранилище настроек недоступно")
	}
	if accessExpires != nil {
		c.AccessExpires = *accessExpires
	}
	if refreshExpires != nil {
		c.RefreshExpires = *refreshExpires
	}
	return c, nil
}
func (r *Connections) Current(ctx context.Context) (*integration.Connection, error) {
	return currentConnection(ctx, r.pool)
}
func (s connectionSession) Current(ctx context.Context) (*integration.Connection, error) {
	return currentConnection(ctx, s.conn)
}

func (r *Connections) WithLock(ctx context.Context, fn func(integration.Session) error) error {
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return errors.New("Хранилище настроек недоступно")
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock(732031002)"); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		conn.Conn().Close(cleanup)
		cancel()
		return errors.New("Не удалось заблокировать настройки")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var unlocked bool
		if err := conn.QueryRow(cleanup, "SELECT pg_advisory_unlock(732031002)").Scan(&unlocked); err != nil || !unlocked {
			conn.Conn().Close(cleanup)
		}
	}()
	return fn(connectionSession{conn: conn})
}

func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func (s connectionSession) Save(ctx context.Context, c *integration.Connection, newConnection bool) error {
	tx, err := s.conn.Begin(ctx)
	if err != nil {
		return errors.New("Не удалось сохранить настройки")
	}
	defer tx.Rollback(ctx)
	if newConnection {
		if _, err = tx.Exec(ctx, "UPDATE integration_connections SET is_current=false WHERE is_current"); err != nil {
			return errors.New("Не удалось сохранить настройки")
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO integration_connections(id,his_endpoint_id,his_origin,configuration_version,api_key_ciphertext,access_token_ciphertext,refresh_token_ciphertext,access_expires_at,refresh_expires_at,requires_reconnection,is_current,display_name,connected_once,is_disconnected) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,true,$11,$12,$13) ON CONFLICT(id) DO UPDATE SET his_origin=EXCLUDED.his_origin,configuration_version=EXCLUDED.configuration_version,api_key_ciphertext=EXCLUDED.api_key_ciphertext,access_token_ciphertext=EXCLUDED.access_token_ciphertext,refresh_token_ciphertext=EXCLUDED.refresh_token_ciphertext,access_expires_at=EXCLUDED.access_expires_at,refresh_expires_at=EXCLUDED.refresh_expires_at,requires_reconnection=EXCLUDED.requires_reconnection,display_name=EXCLUDED.display_name,connected_once=EXCLUDED.connected_once,is_disconnected=EXCLUDED.is_disconnected,updated_at=now()`, c.ID, c.EndpointID, c.Origin, c.Version, c.Key, c.Access, c.Refresh, nullableTime(c.AccessExpires), nullableTime(c.RefreshExpires), c.Reconnect, c.Name, c.ConnectedOnce, c.Disconnected)
	if err != nil {
		return errors.New("Не удалось сохранить настройки")
	}
	if err = tx.Commit(ctx); err != nil {
		return errors.New("Не удалось сохранить настройки")
	}
	return nil
}
