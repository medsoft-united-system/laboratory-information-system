package integration_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
)

type memoryRepo struct {
	mu sync.Mutex
	c  *integration.Connection
}

func clone(c *integration.Connection) *integration.Connection {
	if c == nil {
		return nil
	}
	copy := *c
	return &copy
}
func (r *memoryRepo) Current(context.Context) (*integration.Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return clone(r.c), nil
}
func (r *memoryRepo) WithLock(ctx context.Context, fn func(integration.Session) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return fn(memorySession{r})
}

type memorySession struct{ r *memoryRepo }

func (s memorySession) Current(context.Context) (*integration.Connection, error) {
	return clone(s.r.c), nil
}
func (s memorySession) Save(_ context.Context, c *integration.Connection, _ bool) error {
	s.r.c = clone(c)
	return nil
}

type fakeAuth struct {
	refresh atomic.Int32
	tokens  atomic.Int32
	fail    bool
}

func pair() integration.Tokens {
	return integration.Tokens{Access: "new-access", Refresh: "new-refresh", AccessExpires: time.Now().Add(time.Hour), RefreshExpires: time.Now().Add(24 * time.Hour)}
}
func (a *fakeAuth) Token(context.Context, integration.Origin, string) (integration.Tokens, error) {
	a.tokens.Add(1)
	return pair(), nil
}
func (a *fakeAuth) Refresh(context.Context, integration.Origin, string) (integration.Tokens, error) {
	a.refresh.Add(1)
	if a.fail {
		return integration.Tokens{}, errors.New("timeout")
	}
	return pair(), nil
}
func (a *fakeAuth) Probe(context.Context, integration.Origin, string) error { return nil }

func fixture(t *testing.T) (*integration.Service, *memoryRepo, *fakeAuth) {
	t.Helper()
	cipher, err := secrets.New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	repo := &memoryRepo{}
	auth := &fakeAuth{}
	s := integration.NewService(repo, cipher, auth)
	if err = s.SaveSettings(context.Background(), "https://his.example/fhir", "opaque-api-key", true, 0); err != nil {
		t.Fatal(err)
	}
	if err = s.Connect(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	return s, repo, auth
}

func TestConcurrentRefresh(t *testing.T) {
	service, repo, auth := fixture(t)
	ctx := context.Background()
	repo.c.AccessExpires = time.Now().Add(-time.Minute)
	snapshot, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := 0; i < 30; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			token, err := service.Access(ctx, snapshot)
			if err != nil || token != "new-access" {
				t.Errorf("access=%q error=%v", token, err)
			}
		}()
	}
	group.Wait()
	if auth.refresh.Load() != 1 {
		t.Fatalf("refresh count=%d", auth.refresh.Load())
	}
	if bytes.Contains(repo.c.Access, []byte("new-access")) || bytes.Contains(repo.c.Key, []byte("opaque-api-key")) {
		t.Fatal("plaintext stored")
	}
}

func TestRefreshFailureSurvivesNewService(t *testing.T) {
	service, repo, auth := fixture(t)
	ctx := context.Background()
	repo.c.AccessExpires = time.Now().Add(-time.Minute)
	auth.fail = true
	snapshot, _ := service.Snapshot(ctx)
	if _, err := service.Access(ctx, snapshot); err == nil {
		t.Fatal("refresh failure hidden")
	}
	if !repo.c.Reconnect || len(repo.c.Refresh) != 0 {
		t.Fatal("old refresh still usable")
	}
	cipher, _ := secrets.New(bytes.Repeat([]byte{1}, 32))
	restarted := integration.NewService(repo, cipher, auth)
	if _, err := restarted.Access(ctx, snapshot); !errors.Is(err, integration.ErrReconnect) {
		t.Fatalf("restart: %v", err)
	}
	if auth.refresh.Load() != 1 || auth.tokens.Load() != 1 {
		t.Fatal("automatic retry or API-key fallback")
	}
}

func TestSettingsIdentityAndSnapshot(t *testing.T) {
	service, _, _ := fixture(t)
	ctx := context.Background()
	before, _ := service.Snapshot(ctx)
	if err := service.SaveSettings(ctx, "https://renamed.example", "", false, 1); err != nil {
		t.Fatal(err)
	}
	after, _ := service.Snapshot(ctx)
	if before.EndpointID != after.EndpointID || after.Version != 2 {
		t.Fatal("same HIS identity changed")
	}
	if _, err := service.Access(ctx, before); !errors.Is(err, integration.ErrChanged) {
		t.Fatalf("stale snapshot: %v", err)
	}
	if err := service.SaveSettings(ctx, "https://other.example", "new-key", true, 2); err != nil {
		t.Fatal(err)
	}
	next, _ := service.Snapshot(ctx)
	if next.EndpointID == before.EndpointID {
		t.Fatal("different HIS reused identity")
	}
	if err := service.SaveSettings(ctx, "https://other.example", "new-key", false, 2); !errors.Is(err, integration.ErrChanged) {
		t.Fatalf("stale form accepted: %v", err)
	}
}

func TestNewIdentityNeverReusesFormVersion(t *testing.T) {
	service, _, _ := fixture(t)
	ctx := context.Background()
	if err := service.SaveSettings(ctx, "https://other.example", "new-key", true, 1); err != nil {
		t.Fatal(err)
	}
	if err := service.Connect(ctx, 1); !errors.Is(err, integration.ErrChanged) {
		t.Fatalf("old form connected to new HIS: %v", err)
	}
}

func TestExpiredRefreshRequiresExplicitConnection(t *testing.T) {
	service, repo, auth := fixture(t)
	ctx := context.Background()
	repo.c.AccessExpires = time.Now().Add(-time.Minute)
	repo.c.RefreshExpires = time.Now().Add(-time.Minute)
	snapshot, _ := service.Snapshot(ctx)
	if _, err := service.Access(ctx, snapshot); !errors.Is(err, integration.ErrReconnect) {
		t.Fatalf("expired refresh: %v", err)
	}
	if auth.refresh.Load() != 0 || auth.tokens.Load() != 1 {
		t.Fatal("automatic credential call on expired session")
	}
	if err := service.Connect(ctx, snapshot.Version); err != nil {
		t.Fatal(err)
	}
	if token, err := service.Access(ctx, snapshot); err != nil || token != "new-access" {
		t.Fatalf("explicit reconnect: %v", err)
	}
}

func TestUnchangedSettingsKeepSession(t *testing.T) {
	service, repo, auth := fixture(t)
	ctx := context.Background()
	before := clone(repo.c)
	if err := service.SaveSettings(ctx, "https://his.example/fhir", "", false, before.Version); err != nil {
		t.Fatal(err)
	}
	if repo.c.Version != before.Version || repo.c.Reconnect || !bytes.Equal(repo.c.Access, before.Access) || !bytes.Equal(repo.c.Refresh, before.Refresh) {
		t.Fatal("unchanged settings invalidated the session")
	}
	if auth.tokens.Load() != 1 || auth.refresh.Load() != 0 {
		t.Fatal("unchanged settings called auth")
	}
	if err := service.SaveSettings(ctx, "", "", false, before.Version); err == nil {
		t.Fatal("empty address accepted")
	}
	if repo.c.Version != before.Version || repo.c.Reconnect {
		t.Fatal("invalid empty form changed connection")
	}
}
func TestDisconnectAndPassiveStatus(t *testing.T) {
	service, repo, auth := fixture(t)
	ctx := context.Background()
	view, _ := service.View(ctx)
	if !view.ConnectedOnce {
		t.Fatal("successful connect not recorded")
	}
	status := service.Status(ctx)
	if status.State != "online" {
		t.Fatalf("status: %+v", status)
	}
	if auth.tokens.Load() != 1 {
		t.Fatal("status issued a new login")
	}
	old, _ := service.Snapshot(ctx)
	if err := service.Disconnect(ctx, old.Version); err != nil {
		t.Fatal(err)
	}
	if !repo.c.Disconnected || !repo.c.Reconnect || len(repo.c.Access) != 0 || len(repo.c.Refresh) != 0 || repo.c.Version != old.Version+1 {
		t.Fatal("disconnect did not revoke local session")
	}
	if service.Status(ctx).State != "disconnected" || auth.tokens.Load() != 1 {
		t.Fatal("status reconnected automatically")
	}
	if _, err := service.Access(ctx, old); !errors.Is(err, integration.ErrChanged) {
		t.Fatal("old snapshot survived disconnect")
	}
	if err := service.Connect(ctx, repo.c.Version); err != nil {
		t.Fatal(err)
	}
	if repo.c.Disconnected || !repo.c.ConnectedOnce {
		t.Fatal("explicit reconnect did not reopen session")
	}
}

func TestConnectionNameChangeKeepsTokensAndSnapshot(t *testing.T) {
	service, repo, auth := fixture(t)
	before := clone(repo.c)
	if err := service.SaveSettingsNamed(context.Background(), "https://his.example", "", "Городская клиника", false, before.Version); err != nil {
		t.Fatal(err)
	}
	if repo.c.Name != "Городская клиника" || repo.c.Version != before.Version || repo.c.Reconnect || !bytes.Equal(repo.c.Access, before.Access) || auth.tokens.Load() != 1 {
		t.Fatal("friendly name change disrupted connection")
	}
	if err := service.SaveSettingsNamed(context.Background(), "https://his.example", "", string(make([]byte, 81)), false, before.Version); err == nil {
		t.Fatal("invalid name accepted")
	}
}
