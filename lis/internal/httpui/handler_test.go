package httpui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestPages(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"/connection", "Подключение к HIS"},
		{"/requests", "Подключение к HIS не настроено"},
		{"/history", "История пока пуста"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			NewHandler(Dependencies{}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d", response.Code)
			}
			if !strings.Contains(response.Body.String(), tc.want) {
				t.Errorf("page missing %q", tc.want)
			}
			if !strings.Contains(response.Header().Get("Content-Type"), "text/html") {
				t.Error("expected HTML")
			}
		})
	}
}

func TestRootRedirectsToConnection(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler(Dependencies{}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/connection" {
		t.Fatalf("unexpected redirect: %d %s", response.Code, response.Header().Get("Location"))
	}
}

func TestUnknownRoute(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler(Dependencies{}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/unknown", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestPagesRejectPost(t *testing.T) {
	for _, path := range []string{"/connection", "/requests", "/history"} {
		response := httptest.NewRecorder()
		NewHandler(Dependencies{}).ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, nil))
		if response.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s status = %d", path, response.Code)
		}
	}
}

func TestHealthWithoutDatabase(t *testing.T) {
	for _, tc := range []struct {
		path   string
		status int
	}{{"/health/live", http.StatusNoContent}, {"/health/ready", http.StatusServiceUnavailable}} {
		response := httptest.NewRecorder()
		NewHandler(Dependencies{}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if response.Code != tc.status {
			t.Errorf("%s status=%d want=%d", tc.path, response.Code, tc.status)
		}
	}
}

type fakeStorage struct {
	err        error
	configured bool
	count      int
}

func (s fakeStorage) Ping(context.Context) error                  { return s.err }
func (s fakeStorage) HasConnection(context.Context) (bool, error) { return s.configured, s.err }
func (s fakeStorage) CompletedCount(context.Context) (int, error) { return s.count, s.err }

func TestDatabaseStates(t *testing.T) {
	for _, tc := range []struct {
		name, path, want string
		store            fakeStorage
		status           int
	}{
		{"ready", "/health/ready", "", fakeStorage{}, 204},
		{"offline", "/health/ready", "unavailable", fakeStorage{err: errors.New("private database details")}, 503},
		{"configured", "/connection", "Настройки подключения сохранены", fakeStorage{configured: true}, 200},
		{"empty history", "/history", "История пока пуста", fakeStorage{}, 200},
		{"saved history", "/history", "В истории есть завершённые анализы", fakeStorage{count: 1}, 200},
		{"history failure", "/history", "Хранилище истории недоступно", fakeStorage{err: errors.New("private database details")}, 503},
		{"settings failure", "/connection", "Хранилище настроек недоступно", fakeStorage{err: errors.New("private database details")}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			NewHandler(Dependencies{Store: tc.store}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.want) {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if strings.Contains(response.Body.String(), "private database details") {
				t.Fatal("database error leaked")
			}
		})
	}
}

func TestConcurrentPages(t *testing.T) {
	handler := NewHandler(Dependencies{Store: fakeStorage{configured: true, count: 1}})
	var group sync.WaitGroup
	for i := 0; i < 30; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for _, path := range []string{"/connection", "/history"} {
				handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
			}
		}()
	}
	group.Wait()
}
