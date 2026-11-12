package httpui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
)

type workflowAuth struct {
	tokens, probes int
	offline        bool
}

func (a *workflowAuth) Token(context.Context, integration.Origin, string) (integration.Tokens, error) {
	a.tokens++
	return integration.Tokens{Access: "access-secret", Refresh: "refresh-secret", AccessExpires: time.Now().Add(time.Hour), RefreshExpires: time.Now().Add(24 * time.Hour)}, nil
}
func (a *workflowAuth) Refresh(context.Context, integration.Origin, string) (integration.Tokens, error) {
	return integration.Tokens{}, errors.New("unexpected refresh")
}
func (a *workflowAuth) Probe(context.Context, integration.Origin, string) error {
	a.probes++
	if a.offline {
		return errors.New("private network diagnostics")
	}
	return nil
}
func TestConnectionWorkspaceLifecycle(t *testing.T) {
	cipher, _ := secrets.New(make([]byte, 32))
	repo := &formRepo{}
	auth := &workflowAuth{}
	service := integration.NewService(repo, cipher, auth)
	handler := NewHandler(Dependencies{Connections: service, Store: fakeStorage{}})
	for _, path := range []string{"/requests", "/requests/" + requestID, "/history", "/history/66666666-6666-4666-8666-666666666666"} {
		res := queueGET(handler, path)
		if res.Code != 303 || res.Header().Get("Location") != "/connection" {
			t.Fatalf("workspace open before first connect: %s %d", path, res.Code)
		}
	}
	login := queueGET(handler, "/connection")
	if !strings.Contains(login.Body.String(), "Подключиться") || strings.Contains(login.Body.String(), "Сохранить настройки") {
		t.Fatal("connection page is not a login flow")
	}
	cookie := login.Result().Cookies()[0]
	submit := func(path string, values url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	values := url.Values{"csrf": {cookie.Value}, "version": {"0"}, "origin": {"https://clinic.example"}, "apiKey": {"opaque-key"}, "identity": {"new"}, "name": {"Моя клиника"}}
	if res := submit("/connection", values); res.Code != 303 || res.Header().Get("Location") != "/requests" || auth.tokens != 1 {
		t.Fatalf("save did not connect: %d", res.Code)
	}
	snapshot, _ := service.Snapshot(context.Background())
	access := append([]byte(nil), repo.c.Access...)
	values.Set("version", "1")
	values.Set("identity", "same")
	values.Set("apiKey", "")
	values.Set("name", "")
	if res := submit("/connection", values); res.Code != 303 || auth.tokens != 1 || repo.c.Version != 1 || string(repo.c.Access) != string(access) {
		t.Fatal("empty unchanged save reset login")
	}
	status := queueGET(handler, "/connection/status")
	var state integration.Status
	if err := json.Unmarshal(status.Body.Bytes(), &state); err != nil || state.State != "online" || auth.tokens != 1 {
		t.Fatal("passive status logged in or failed")
	}
	auth.offline = true
	status = queueGET(handler, "/connection/status")
	json.Unmarshal(status.Body.Bytes(), &state)
	if state.State != "offline" || strings.Contains(status.Body.String(), "private") || auth.tokens != 1 {
		t.Fatal("offline status leaked or logged in")
	}
	if res := queueGET(handler, "/history"); res.Code != 200 {
		t.Fatal("network failure blocked local history")
	}
	auth.offline = false

	bad := httptest.NewRequest("POST", "/connection/disconnect", strings.NewReader("version=1&csrf=invalid"))
	bad.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	bad.AddCookie(cookie)
	blocked := httptest.NewRecorder()
	handler.ServeHTTP(blocked, bad)
	if blocked.Code != 403 || repo.c.Disconnected {
		t.Fatal("disconnect bypassed CSRF")
	}
	if res := submit("/connection/disconnect", url.Values{"csrf": {cookie.Value}, "version": {"1"}}); res.Code != 303 {
		t.Fatal("disconnect failed")
	}
	if res := queueGET(handler, "/requests"); res.Code != 303 {
		t.Fatal("analyses open after explicit disconnect")
	}
	if res := queueGET(handler, "/history"); res.Code != 200 {
		t.Fatal("disconnect removed saved history access")
	}
	probes := auth.probes
	status = queueGET(handler, "/connection/status")
	json.Unmarshal(status.Body.Bytes(), &state)
	if state.State != "disconnected" || auth.probes != probes || auth.tokens != 1 {
		t.Fatal("disconnected status contacted HIS")
	}
	if _, err := service.Access(context.Background(), snapshot); !errors.Is(err, integration.ErrChanged) {
		t.Fatal("old snapshot survived disconnect")
	}
}

func TestFailedHandshakeDoesNotOpenWorkspace(t *testing.T) {
	cipher, _ := secrets.New(make([]byte, 32))
	repo := &formRepo{}
	auth := &workflowAuth{offline: true}
	service := integration.NewService(repo, cipher, auth)
	handler := NewHandler(Dependencies{Connections: service, Store: fakeStorage{}})
	page := queueGET(handler, "/connection")
	cookie := page.Result().Cookies()[0]
	values := url.Values{"csrf": {cookie.Value}, "version": {"0"}, "origin": {"https://clinic.example"}, "apiKey": {"private-key"}, "identity": {"new"}}
	r := httptest.NewRequest("POST", "/connection", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, r)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "Не удалось подключиться") || strings.Contains(response.Body.String(), "private-key") || strings.Contains(response.Body.String(), "private network") {
		t.Fatal("handshake failure hidden or leaked")
	}
	if repo.c.ConnectedOnce || len(repo.c.Access) != 0 {
		t.Fatal("failed handshake kept an active session")
	}
	if res := queueGET(handler, "/requests"); res.Code != 303 {
		t.Fatal("failed handshake opened workspace")
	}
}

func TestReconnectWithSavedOrReplacementKey(t *testing.T) {
	for _, test := range []struct {
		name, identity, key string
		status              int
		changed             bool
	}{
		{"saved key", "same", "", 303, false},
		{"missing replacement", "replace", "", 200, false},
		{"replacement key", "replace", "new-key", 303, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			cipher, _ := secrets.New(make([]byte, 32))
			repo := &formRepo{}
			auth := &workflowAuth{}
			service := integration.NewService(repo, cipher, auth)
			if err := service.SaveSettings(ctx, "https://clinic.example", "saved-key", true, 0); err != nil {
				t.Fatal(err)
			}
			if err := service.Connect(ctx, 1); err != nil {
				t.Fatal(err)
			}
			if err := service.Disconnect(ctx, 1); err != nil {
				t.Fatal(err)
			}
			endpoint := repo.c.EndpointID
			key := string(repo.c.Key)
			handler := NewHandler(Dependencies{Connections: service})
			login := queueGET(handler, "/connection")
			cookie := login.Result().Cookies()[0]
			values := url.Values{"csrf": {cookie.Value}, "version": {"2"}, "origin": {"https://clinic.example"}, "identity": {test.identity}, "apiKey": {test.key}}
			request := httptest.NewRequest("POST", "/connection", strings.NewReader(values.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.AddCookie(cookie)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status || repo.c.EndpointID != endpoint || (string(repo.c.Key) != key) != test.changed {
				t.Fatalf("key mode failed: status=%d changed=%t", response.Code, string(repo.c.Key) != key)
			}
			if test.status == 200 {
				if auth.tokens != 1 || repo.c.Version != 2 || !repo.c.Disconnected || !strings.Contains(response.Body.String(), "Введите новый ключ доступа") {
					t.Fatal("empty replacement changed the connection or attempted login")
				}
				if strings.Contains(response.Body.String(), "data-key-field hidden") || !strings.Contains(response.Body.String(), `value="replace" checked`) {
					t.Fatal("rejected replacement hid the field needed to correct it")
				}
			} else if auth.tokens != 2 || repo.c.Disconnected {
				t.Fatal("reconnection did not use the selected key mode")
			}
		})
	}
}

func TestConnectionIndicatorOnEveryMainPage(t *testing.T) {
	cipher, _ := secrets.New(make([]byte, 32))
	repo := &formRepo{c: &integration.Connection{Origin: "https://clinic.example", Name: "Клиника", ConnectedOnce: true}}
	service := integration.NewService(repo, cipher, &workflowAuth{})
	handler := NewHandler(Dependencies{Connections: service, Store: fakeStorage{}})
	for _, path := range []string{"/connection", "/requests", "/history"} {
		response := queueGET(handler, path)
		body := response.Body.String()
		headerEnd := strings.Index(body, "</header>")
		if response.Code != 200 || headerEnd < 0 || !strings.Contains(body[:headerEnd], "data-connection-state") {
			t.Fatalf("%s: connection indicator missing from header", path)
		}
		if strings.Count(body, "data-connection-state") != 1 || strings.Count(body, `src="/static/connection.js"`) != 1 {
			t.Fatalf("%s: indicator or polling script missing/duplicated", path)
		}
		policy := response.Header().Get("Content-Security-Policy")
		if !strings.Contains(policy, "script-src 'self'") || !strings.Contains(policy, "connect-src 'self'") {
			t.Fatalf("%s: CSP prevents status updates", path)
		}
	}
}
