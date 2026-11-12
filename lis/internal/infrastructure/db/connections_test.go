package db

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/migrations"
)

type testAuth struct {
	calls atomic.Int32
	fail  bool
}

func (t *testAuth) Token(context.Context, integration.Origin, string) (integration.Tokens, error) {
	return testTokens(), nil
}
func (t *testAuth) Refresh(context.Context, integration.Origin, string) (integration.Tokens, error) {
	t.calls.Add(1)
	if t.fail {
		return integration.Tokens{}, errors.New("timeout")
	}
	return testTokens(), nil
}
func (t *testAuth) Probe(context.Context, integration.Origin, string) error { return nil }
func testTokens() integration.Tokens {
	return integration.Tokens{Access: "access-secret", Refresh: "refresh-secret", AccessExpires: time.Now().Add(time.Hour), RefreshExpires: time.Now().Add(24 * time.Hour)}
}

func TestPostgresConnectionLifecycle(t *testing.T) {
	dsn := os.Getenv("LIS_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("set LIS_TEST_DB_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	schema := "lis_connections_" + time.Now().Format("20060102150405.000000000")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
	config := conn.Config().Copy()
	config.RuntimeParams["search_path"] = quoted
	migrationDB := stdlib.OpenDB(*config)
	defer migrationDB.Close()
	if err = migrations.Apply(ctx, migrationDB, false); err != nil {
		t.Fatal(err)
	}
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	poolConfig.ConnConfig.RuntimeParams["search_path"] = quoted
	firstPool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	store := &Store{pool: firstPool}
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	secondPool, err := pgxpool.NewWithConfig(ctx, poolConfig.Copy())
	secondStore := &Store{pool: secondPool}
	if err != nil {
		t.Fatal(err)
	}
	defer secondStore.Close()
	cipher, _ := secrets.New(bytes.Repeat([]byte{7}, 32))
	auth := &testAuth{}
	first := integration.NewService(store.Connections(), cipher, auth)
	second := integration.NewService(secondStore.Connections(), cipher, auth)
	if err = first.SaveSettings(ctx, "https://his.example", "key-secret", true, 0); err != nil {
		t.Fatal(err)
	}
	if err = first.Connect(ctx, 1); err != nil {
		t.Fatal(err)
	}
	saved, err := secondStore.Connections().Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(saved.Key, []byte("key-secret")) || bytes.Contains(saved.Access, []byte("access-secret")) {
		t.Fatal("plaintext credentials stored")
	}
	if _, err = store.pool.Exec(ctx, "UPDATE integration_connections SET access_expires_at=now()-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := first.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			service := first
			if i%2 == 1 {
				service = second
			}
			token, err := service.Access(ctx, snapshot)
			if err != nil || token != "access-secret" {
				t.Errorf("access=%q err=%v", token, err)
			}
		}(i)
	}
	group.Wait()
	if auth.calls.Load() != 1 {
		t.Fatalf("two independent pools refreshed %d times", auth.calls.Load())
	}
	// Invalidating credentials commits before refresh; a new service sees that state.
	if _, err = store.pool.Exec(ctx, "UPDATE integration_connections SET access_expires_at=now()-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	auth.fail = true
	if _, err = first.Access(ctx, snapshot); err == nil {
		t.Fatal("refresh failure hidden")
	}
	restarted := integration.NewService(secondStore.Connections(), cipher, auth)
	if _, err = restarted.Access(ctx, snapshot); !errors.Is(err, integration.ErrReconnect) {
		t.Fatalf("restart: %v", err)
	}
	if auth.calls.Load() != 2 {
		t.Fatal("refresh retried after restart")
	}
	if err = first.SaveSettings(ctx, "https://another.example", "another-key", true, 1); err != nil {
		t.Fatal(err)
	}
	current, err := first.Snapshot(ctx)
	if err != nil || current.EndpointID == snapshot.EndpointID || current.Version != 2 {
		t.Fatalf("identity: %+v err=%v", current, err)
	}
	var count int
	if err = store.pool.QueryRow(ctx, "SELECT count(*) FROM integration_connections").Scan(&count); err != nil || count != 2 {
		t.Fatalf("retired HIS settings lost: %d %v", count, err)
	}
	if err = first.Connect(ctx, current.Version); err != nil {
		t.Fatal(err)
	}
	if err = first.Disconnect(ctx, current.Version); err != nil {
		t.Fatal(err)
	}
	disconnected, err := second.View(ctx)
	if err != nil || !disconnected.Disconnected || !disconnected.ConnectedOnce || disconnected.Version != current.Version+1 {
		t.Fatalf("disconnect was not durable: %+v %v", disconnected, err)
	}

}
