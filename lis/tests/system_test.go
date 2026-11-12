package tests

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/pem"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type system struct {
	t                                 *testing.T
	conn                              *pgx.Conn
	schema, dsn, binary, base, folder string
	his                               *fakeHIS
	process                           *exec.Cmd
	log                               *os.File
	browser                           *http.Client
}

func buildLIS(t *testing.T) string {
	t.Helper()
	if os.Getenv("LIS_TEST_DB_DSN") == "" {
		t.Skip("set LIS_TEST_DB_DSN for real-binary tests")
	}
	path := filepath.Join(t.TempDir(), "lis")
	cmd := exec.Command("go", "build", "-race", "-o", path, "./cmd/lis")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return path
}
func newSystem(t *testing.T, binary, mode string) *system {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	config, err := pgx.ParseConfig(os.Getenv("LIS_TEST_DB_DSN"))
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal("test database unavailable")
	}
	nonce := make([]byte, 8)
	rand.Read(nonce)
	schema := "lis_system_" + hex.EncodeToString(nonce)
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	dsn := os.Getenv("LIS_TEST_DB_DSN")
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		parsed, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid test DSN")
		}
		query := parsed.Query()
		query.Set("search_path", schema)
		parsed.RawQuery = query.Encode()
		dsn = parsed.String()
	} else {
		dsn += " search_path=" + schema
	}
	// Put search_path in the actual DSN passed to the child process.
	s := &system{t: t, conn: conn, schema: quoted, dsn: dsn, binary: binary, folder: t.TempDir(), his: newHIS(t, mode)}
	t.Cleanup(func() {
		s.stop()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error("test schema cleanup failed")
		}
		conn.Close(ctx)
	})
	key := make([]byte, 32)
	rand.Read(key)
	if err = os.WriteFile(filepath.Join(s.folder, "master.key"), key, 0600); err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.his.server.Certificate().Raw})
	if err = os.WriteFile(filepath.Join(s.folder, "ca.pem"), ca, 0600); err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	s.browser = &http.Client{Jar: jar, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s.start()
	if s.sql("SELECT count(*)::text FROM information_schema.tables WHERE table_schema='"+schema+"' AND table_name='integration_connections'") != "1" {
		t.Fatal("binary did not use its isolated schema")
	}
	s.configure()
	return s
}
func (s *system) start() {
	s.t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	s.base = "http://" + address
	log, err := os.CreateTemp(s.folder, "app-*.log")
	if err != nil {
		s.t.Fatal(err)
	}
	s.log = log
	cmd := exec.Command(s.binary)
	cmd.Env = append(cleanEnv(), "LIS_DB_DSN="+s.dsn, "LIS_MASTER_KEY_FILE="+filepath.Join(s.folder, "master.key"), "LIS_HIS_CA_FILE="+filepath.Join(s.folder, "ca.pem"), "LIS_HTTP_ADDR="+address, "LIS_ALLOWED_HOSTS="+address)
	cmd.Stdout = log
	cmd.Stderr = log
	if err = cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.process = cmd
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		response, err := s.browser.Get(s.base + "/health/ready")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == 204 {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	s.t.Fatal("LIS did not become ready")
}
func cleanEnv() []string {
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "LIS_") {
			env = append(env, entry)
		}
	}
	return env
}
func (s *system) stop() {
	if s.process == nil {
		return
	}
	s.process.Process.Signal(os.Interrupt)
	done := make(chan error, 1)
	go func() { done <- s.process.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			s.t.Error("LIS exited with error")
		}
	case <-time.After(12 * time.Second):
		s.process.Process.Kill()
		<-done
		s.t.Error("LIS shutdown timed out")
	}
	s.process = nil
	s.log.Close()
	raw, err := os.ReadFile(s.log.Name())
	if err != nil {
		s.t.Error(err)
	}
	assertNoSecrets(s.t, string(raw))
	s.log = nil
}
func assertNoSecrets(t *testing.T, body string) {
	t.Helper()
	for _, secret := range []string{apiSecret, accessSecret, refreshSecret, diagnosticSecret} {
		if strings.Contains(body, secret) {
			t.Error("secret or diagnostics escaped into HTML/logs")
		}
	}
}
func (s *system) request(method, path string, values url.Values) (int, string, string) {
	s.t.Helper()
	var body io.Reader
	if values != nil {
		body = strings.NewReader(values.Encode())
	}
	req, err := http.NewRequest(method, s.base+path, body)
	if err != nil {
		s.t.Fatal(err)
	}
	if values != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	response, err := s.browser.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	assertNoSecrets(s.t, string(raw))
	return response.StatusCode, string(raw), response.Header.Get("Location")
}
func hidden(t *testing.T, body, name string) string {
	t.Helper()
	match := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("missing form field %s", name)
	}
	return html.UnescapeString(match[1])
}
func recoveryLink(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`href="([^"]+/recover\?state=[^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("missing recovery action")
	}
	return html.UnescapeString(match[1])
}
func (s *system) configure() {
	_, body, _ := s.request("GET", "/connection", nil)
	values := url.Values{"csrf": {hidden(s.t, body, "csrf")}, "version": {hidden(s.t, body, "version")}, "origin": {s.his.server.URL}, "identity": {"new"}, "apiKey": {apiSecret}}
	status, _, _ := s.request("POST", "/connection", values)
	if status != 303 {
		s.t.Fatal("configure failed")
	}
	_, body, _ = s.request("GET", "/connection", nil)
	status, body, _ = s.request("POST", "/connection/check", url.Values{"csrf": {hidden(s.t, body, "csrf")}, "version": {hidden(s.t, body, "version")}})
	if status != 200 || !strings.Contains(body, "Проверка HIS и FHIR R5 успешна") {
		s.t.Fatal("HIS probe failed")
	}
}
func (s *system) form() url.Values {
	status, body, _ := s.request("GET", "/requests/"+orderID+"/perform", nil)
	if status != 200 {
		s.t.Fatal("perform form failed")
	}
	return url.Values{"csrf": {hidden(s.t, body, "csrf")}, "attempt": {hidden(s.t, body, "attempt")}, "version": {"0"}, "value": {"Отрицательно"}}
}
func (s *system) sql(query string) string {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var value string
	if err := s.conn.QueryRow(ctx, query).Scan(&value); err != nil {
		s.t.Fatal(err)
	}
	return value
}
func (s *system) exec(query string) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := s.conn.Exec(ctx, query); err != nil {
		s.t.Fatal(err)
	}
}
func TestBinaryRecoveryAndOfflineHistory(t *testing.T) {
	binary := buildLIS(t)
	for _, mode := range []string{"success", "disconnect", "database"} {
		t.Run(mode, func(t *testing.T) {
			s := newSystem(t, binary, mode)
			form := s.form()
			if mode == "database" {
				s.exec("CREATE FUNCTION " + s.schema + ".reject_save() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic failure'; END $$; CREATE TRIGGER reject_save BEFORE INSERT ON " + s.schema + ".completed_analyses FOR EACH ROW EXECUTE FUNCTION " + s.schema + ".reject_save()")
			}
			status, body, location := s.request("POST", "/requests/"+orderID+"/perform", form)
			if mode == "success" {
				if status != 303 {
					t.Fatalf("confirm: %d", status)
				}
			} else {
				want := 502
				if mode == "database" {
					want = 503
				}
				if status != want || s.sql("SELECT count(*)::text FROM "+s.schema+".completed_analyses") != "0" {
					t.Fatalf("false success: %d", status)
				}
				if mode == "database" {
					if !strings.Contains(body, "HIS приняла результат, история LIS не сохранена") {
						t.Fatal("missing persistence failure")
					}
					s.exec("DROP TRIGGER reject_save ON " + s.schema + ".completed_analyses")
				}
				// Simulate losing the response page: a restarted process must expose the gap in completed orders.
				s.stop()
				s.start()
				_, body, _ = s.request("GET", "/requests?status=completed", nil)
				if !strings.Contains(body, "Нет в истории LIS") || s.sql("SELECT count(*)::text FROM "+s.schema+".completed_analyses") != "0" {
					t.Fatal("missing history was hidden or auto-restored")
				}
				_, body, _ = s.request("GET", recoveryLink(t, body), nil)
				values := url.Values{"csrf": {hidden(t, body, "csrf")}, "state": {hidden(t, body, "state")}, "version": {"0"}}
				status, _, location = s.request("POST", "/requests/"+orderID+"/recover", values)
				if status != 303 {
					t.Fatalf("recovery: %d", status)
				}
				original := s.sql("SELECT saved_at::text||observation_snapshot::text||service_request_snapshot::text FROM " + s.schema + ".completed_analyses")
				status, _, again := s.request("POST", "/requests/"+orderID+"/recover", values)
				if status != 303 || again != location || s.sql("SELECT saved_at::text||observation_snapshot::text||service_request_snapshot::text FROM "+s.schema+".completed_analyses") != original {
					t.Fatal("recovery rewrote history")
				}
			}
			_, savedPage, _ := s.request("GET", "/requests?status=completed", nil)
			if !strings.Contains(savedPage, "В истории LIS") || strings.Contains(savedPage, "Нет в истории LIS") {
				t.Fatal("saved/recovered history still marked missing")
			}
			if s.his.posts.Load() != 1 || s.sql("SELECT count(*)::text FROM "+s.schema+".completed_analyses") != "1" {
				t.Fatal("duplicate delivery/history")
			}
			if status, _, _ := s.request("POST", "/requests/"+orderID+"/perform", form); status != 409 || s.his.posts.Load() != 1 {
				t.Fatal("form replay sent POST")
			}
			s.stop()
			s.start()
			s.his.server.Close()
			reads := s.his.reads.Load()
			status, body, _ = s.request("GET", location, nil)
			for _, text := range []string{"Петров Алексей Андреевич", "Иванов Иван Иванович", "Отрицательно", "05.11.2026 10:00:00 UTC"} {
				if !strings.Contains(body, text) {
					t.Errorf("offline snapshot missing %s", text)
				}
			}
			if status != 200 || strings.Contains(body, "<form") || s.his.reads.Load() != reads {
				t.Fatal("history depends on HIS or allows edit")
			}
			if status, body, _ = s.request("GET", "/history?"+url.Values{"q": {"Отрицательно"}}.Encode(), nil); status != 200 || !strings.Contains(body, location) {
				t.Fatal("offline search failed")
			}
			if status, _, _ := s.request("GET", "/requests/"+orderID, nil); status != 503 {
				t.Fatal("offline HIS hidden")
			}
			if tables := s.sql("SELECT string_agg(table_name,',' ORDER BY table_name) FROM information_schema.tables WHERE table_schema='" + strings.Trim(s.schema, `"`) + "'"); tables != "completed_analyses,goose_db_version,integration_connections" {
				t.Fatalf("unexpected persisted queue: %s", tables)
			}
		})
	}
}
func TestBinaryTwoOperatorsAndRevocation(t *testing.T) {
	s := newSystem(t, buildLIS(t), "success")
	first, second := s.form(), s.form()
	s.his.gate = make(chan struct{})
	var group sync.WaitGroup
	statuses := make(chan int, 2)
	for _, form := range []url.Values{first, second} {
		group.Add(1)
		go func(values url.Values) {
			defer group.Done()
			status, _, _ := s.request("POST", "/requests/"+orderID+"/perform", values)
			statuses <- status
		}(form)
	}
	group.Wait()
	close(statuses)
	success, conflict := 0, 0
	for status := range statuses {
		if status == 303 {
			success++
		}
		if status == 409 {
			conflict++
		}
	}
	if success != 1 || conflict != 1 || s.his.posts.Load() != 2 || s.sql("SELECT count(*)::text FROM "+s.schema+".completed_analyses") != "1" {
		t.Fatal("two operators did not resolve through HIS uniqueness")
	}
	s.his.revoked.Store(true)
	before := s.his.posts.Load()
	status, body, _ := s.request("GET", "/requests/"+orderID, nil)
	if status != 502 || !strings.Contains(body, "401") || s.his.posts.Load() != before || s.his.refreshes.Load() != 0 {
		t.Fatal("revocation caused replay or credential fallback")
	}
	if status, _, _ := s.request("GET", "/history", nil); status != 200 {
		t.Fatal("revocation disabled local history")
	}
}
