package httpui

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"laboratory-information-system/lis/internal/infrastructure/hisauth"
	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
)

func TestConnectionFailuresHaveSafeExplanations(t *testing.T) {
	for _, test := range []struct {
		name       string
		status     int
		trust      bool
		body, want string
	}{
		{"rejected key", 401, true, `{"message":"private-key and remote-secret"}`, "Клиника отклонила ключ доступа"},
		{"denied", 403, true, `{}`, "Сервисному аккаунту запрещён доступ"},
		{"wrong API", 404, true, `{}`, "По этому адресу не найден API HIS"},
		{"rate limit", 429, true, `{}`, "Слишком много попыток подключения"},
		{"server error", 503, true, `{}`, "На стороне HIS произошла ошибка"},
		{"invalid response", 200, true, `{"accessToken":"remote-secret"`, "Клиника вернула некорректный ответ"},
		{"untrusted certificate", 200, false, `{}`, "Сертификат HIS не прошёл проверку"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				w.Write([]byte(test.body))
			}))
			defer server.Close()
			var ca []byte
			if test.trust {
				ca = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
			}
			auth, err := hisauth.New(ca)
			if err != nil {
				t.Fatal(err)
			}
			cipher, _ := secrets.New(make([]byte, 32))
			service := integration.NewService(&formRepo{}, cipher, auth)
			handler := NewHandler(Dependencies{Connections: service})
			login := queueGET(handler, "/connection")
			cookie := login.Result().Cookies()[0]
			values := url.Values{"csrf": {cookie.Value}, "version": {"0"}, "identity": {"new"}, "origin": {server.URL}, "apiKey": {"private-key"}}
			request := httptest.NewRequest("POST", "/connection", strings.NewReader(values.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.AddCookie(cookie)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			body := response.Body.String()
			if response.Code != 200 || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, test.want) {
				t.Fatalf("failure is not clearly explained: status=%d", response.Code)
			}
			for _, secret := range []string{"private-key", "remote-secret"} {
				if strings.Contains(body, secret) {
					t.Fatal("credential or remote diagnostics leaked")
				}
			}
			if test.status == 401 && (!strings.Contains(body, `aria-invalid="true"`) || strings.Contains(body, "data-key-field hidden")) {
				t.Fatal("rejected key cannot be corrected in the form")
			}
		})
	}
}

func TestConnectionFormValidationUsesErrorAlert(t *testing.T) {
	cipher, _ := secrets.New(make([]byte, 32))
	repo := &formRepo{}
	service := integration.NewService(repo, cipher, formAuth{})
	handler := NewHandler(Dependencies{Connections: service})
	page := queueGET(handler, "/connection")
	cookie := page.Result().Cookies()[0]
	values := url.Values{"csrf": {cookie.Value}, "version": {"0"}, "identity": {"new"}, "origin": {"http://clinic.example"}, "apiKey": {"private-key"}}
	request := httptest.NewRequest("POST", "/connection", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != 200 || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, "HTTPS") || !strings.Contains(body, `aria-invalid="true"`) {
		t.Fatal("invalid address is not highlighted as a form error")
	}
	if view, _ := service.View(context.Background()); view.Configured {
		t.Fatal("invalid input changed settings")
	}
}

func TestConnectionSecurityErrorsStayVisibleAndRejectChanges(t *testing.T) {
	cipher, _ := secrets.New(make([]byte, 32))
	repo := &formRepo{}
	handler := NewHandler(Dependencies{Connections: integration.NewService(repo, cipher, formAuth{})})
	login := queueGET(handler, "/connection")
	cookie := login.Result().Cookies()[0]
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"csrf", "csrf=invalid&version=0&identity=new", 403},
		{"version", "csrf=" + cookie.Value + "&version=broken&identity=new", 400},
		{"choice", "csrf=" + cookie.Value + "&version=0&identity=broken", 400},
		{"malformed", "field=%zz", 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/connection", strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.AddCookie(cookie)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status || !strings.Contains(response.Body.String(), `role="alert"`) || repo.c != nil {
				t.Fatalf("security error is not safely displayed: %d", response.Code)
			}
		})
	}
}
