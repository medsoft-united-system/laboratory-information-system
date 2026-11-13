package httpui

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
)

type formRepo struct{ c *integration.Connection }

func (r *formRepo) Current(context.Context) (*integration.Connection, error) { return r.c, nil }
func (r *formRepo) WithLock(_ context.Context, fn func(integration.Session) error) error {
	return fn(r)
}
func (r *formRepo) Save(_ context.Context, c *integration.Connection, _ bool) error {
	copy := *c
	r.c = &copy
	return nil
}

type formAuth struct{}

func (formAuth) Token(context.Context, integration.Origin, string) (integration.Tokens, error) {
	return integration.Tokens{Access: "access-secret", Refresh: "refresh-secret", AccessExpires: time.Now().Add(time.Hour), RefreshExpires: time.Now().Add(24 * time.Hour)}, nil
}
func (formAuth) Refresh(context.Context, integration.Origin, string) (integration.Tokens, error) {
	panic("unexpected refresh")
}
func (formAuth) Probe(context.Context, integration.Origin, string) error { return nil }

func TestConnectionFormCSRFAndSecretMasking(t *testing.T) {
	cipher, _ := secrets.New(bytes.Repeat([]byte{1}, 32))
	repo := &formRepo{}
	service := integration.NewService(repo, cipher, formAuth{})
	handler := NewHandler(Dependencies{Store: fakeStorage{}, Connections: service})
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/connection?checked=1", nil))
	if strings.Contains(get.Body.String(), "успешна") {
		t.Fatal("query string forged connection status")
	}
	cookies := get.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing CSRF cookie")
	}
	cookie := cookies[0]
	submit := func(path string, values url.Values, origin string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.AddCookie(cookie)
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	values := url.Values{"origin": {"https://his.example/fhir"}, "apiKey": {"api-key-secret"}, "version": {"0"}, "identity": {"new"}}
	if response := submit("/connection", values, ""); response.Code != 403 {
		t.Fatalf("missing CSRF status=%d", response.Code)
	}
	values.Set("csrf", cookie.Value)
	if response := submit("/connection", values, "https://attacker.example"); response.Code != 403 {
		t.Fatalf("foreign origin status=%d", response.Code)
	}
	response := submit("/connection", values, "")
	if response.Code != 303 {
		t.Fatalf("save status=%d body=%s", response.Code, response.Body.String())
	}
	check := url.Values{"csrf": {cookie.Value}, "version": {strconv.FormatInt(repo.c.Version, 10)}}
	response = submit("/connection/check", check, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), "Подключено") {
		t.Fatalf("check: %d %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), `role="alert"`) {
		t.Fatal("successful connection displayed as an error")
	}
	get = httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/connection", nil))
	for _, secret := range []string{"api-key-secret", "access-secret", "refresh-secret"} {
		if strings.Contains(get.Body.String(), secret) || strings.Contains(response.Body.String(), secret) {
			t.Fatal("credential leaked to browser")
		}
	}
	if !strings.Contains(get.Body.String(), "Ключ доступа сохранён") {
		t.Fatal("key mask missing")
	}
}
