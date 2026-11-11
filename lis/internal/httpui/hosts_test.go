package httpui

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
)

func TestHostGuardAuthorities(t *testing.T) {
	guard, err := NewHostGuard([]string{"localhost:8080", "127.0.0.1:8080", "[::1]:8080"})
	if err != nil {
		t.Fatal(err)
	}
	handler := guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		host string
		want int
	}{
		{"localhost:8080", 204}, {"LOCALHOST:8080", 204}, {"127.0.0.1:8080", 204}, {"[::1]:8080", 204}, {"[0:0:0:0:0:0:0:1]:8080", 204},
		{"unexpected.example:8080", 403}, {"localhost.evil:8080", 403}, {"evil.localhost:8080", 403}, {"localhost:9090", 403},
		{"localhost", 403}, {"localhost.:8080", 403}, {"user@localhost:8080", 403}, {"localhost:8080/", 403}, {"http://localhost:8080", 403}, {"", 403},
	} {
		t.Run(tc.host, func(t *testing.T) {
			request := httptest.NewRequest("GET", "/connection", nil)
			request.Host = tc.host
			request.Header.Set("X-Forwarded-Host", "localhost:8080")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Fatalf("status=%d want=%d", response.Code, tc.want)
			}
		})
	}
	for _, allowed := range [][]string{nil, {"*"}, {"https://localhost:8080"}, {"localhost:"}, {"localhost:0"}, {"user@localhost"}, {"localhost/path"}} {
		if _, err := NewHostGuard(allowed); err == nil {
			t.Fatalf("invalid allowlist accepted: %v", allowed)
		}
	}
}

func TestHostGuardStopsRebindingBeforeFormsAndMutations(t *testing.T) {
	cipher, _ := secrets.New(bytes.Repeat([]byte{1}, 32))
	repo := &formRepo{}
	service := integration.NewService(repo, cipher, formAuth{})
	if err := service.SaveSettings(context.Background(), "https://original.example", "retained-api-key", true, 0); err != nil {
		t.Fatal(err)
	}
	before := *repo.c
	guard, err := NewHostGuard([]string{"localhost:8080"})
	if err != nil {
		t.Fatal(err)
	}
	handler := guard(NewHandler(Dependencies{Store: fakeStorage{}, Connections: service}))
	get := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/connection", nil)
	request.Host = "localhost:8080"
	handler.ServeHTTP(get, request)
	if get.Code != 200 {
		t.Fatal("legitimate form blocked")
	}
	cookie := get.Result().Cookies()[0]
	for _, path := range []string{"/connection", "/requests", "/history", "/health/live", "/health/ready"} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest("GET", path, nil)
		request.Host = "unexpected.example:8080"
		handler.ServeHTTP(response, request)
		if response.Code != 403 || len(response.Result().Cookies()) != 0 || strings.Contains(response.Body.String(), "name=\"csrf\"") {
			t.Fatalf("foreign GET %s exposed UI: %d", path, response.Code)
		}
	}
	for _, path := range []string{"/connection", "/connection/check"} {
		values := url.Values{"csrf": {cookie.Value}, "version": {"1"}, "identity": {"same"}, "origin": {"https://attacker.example"}, "apiKey": {""}}
		request := httptest.NewRequest("POST", path, strings.NewReader(values.Encode()))
		request.Host = "unexpected.example:8080"
		request.Header.Set("Origin", "http://unexpected.example:8080")
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.AddCookie(cookie)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != 403 {
			t.Fatalf("same-origin rebinding POST %s accepted: %d", path, response.Code)
		}
	}
	if repo.c.Version != before.Version || repo.c.Origin != before.Origin || !bytes.Equal(repo.c.Key, before.Key) || len(repo.c.Access) != 0 {
		t.Fatal("foreign Host mutated settings or connected")
	}
}
