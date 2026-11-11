package httpui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"
)

type connectionForm struct {
	Origin     string
	EndpointID string
	Version    int64
	HasKey     bool
	Configured bool
	Reconnect  bool
	CSRF       string
}

func csrfToken(w http.ResponseWriter, r *http.Request) (string, error) {
	if cookie, err := r.Cookie("lis_csrf"); err == nil && len(cookie.Value) == 64 {
		if _, err := hex.DecodeString(cookie.Value); err == nil {
			return cookie.Value, nil
		}
	}
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	token := hex.EncodeToString(bytes)
	http.SetCookie(w, &http.Cookie{Name: "lis_csrf", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	return token, nil
}

func (h handler) connectionPage(w http.ResponseWriter, r *http.Request, message string) {
	content := page{Title: "Подключение к HIS", Message: "Подключение к HIS не настроено", Detail: "Настройка адреса HIS и API key появится на следующем этапе. Секреты будут храниться только на сервере LIS."}
	if h.integration == nil {
		if h.loadConnection(w, r, &content) {
			h.render(w, content)
		}
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	view, err := h.integration.View(ctx)
	if err != nil {
		http.Error(w, "Хранилище настроек недоступно", http.StatusServiceUnavailable)
		return
	}
	token, err := csrfToken(w, r)
	if err != nil {
		http.Error(w, "Не удалось защитить форму", http.StatusInternalServerError)
		return
	}
	content.Detail = "Ключ и сервисные токены хранятся зашифрованными на сервере LIS. Сохранение настроек не проверяет связь с HIS."
	if view.Configured {
		content.Message = "Настройки подключения сохранены"
	}
	if view.Reconnect {
		content.Message = "Нужно явно проверить подключение к HIS"
	}
	if message != "" {
		content.Message = message
	}
	if r.URL.Query().Get("saved") == "1" && message == "" {
		content.Message = "Настройки сохранены. Теперь проверьте подключение"
	}
	content.Form = &connectionForm{Origin: view.Origin, EndpointID: view.EndpointID, Version: view.Version, HasKey: view.HasKey, Configured: view.Configured, Reconnect: view.Reconnect, CSRF: token}
	h.render(w, content)
}

func parseConnectionForm(w http.ResponseWriter, r *http.Request) (int64, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Некорректная или слишком большая форма", http.StatusBadRequest)
		return 0, false
	}
	cookie, err := r.Cookie("lis_csrf")
	if err != nil || len(cookie.Value) != 64 || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(r.PostForm.Get("csrf"))) != 1 {
		http.Error(w, "Проверка CSRF не пройдена", http.StatusForbidden)
		return 0, false
	}
	version, err := strconv.ParseInt(r.PostForm.Get("version"), 10, 64)
	if err != nil || version < 0 {
		http.Error(w, "Некорректная версия настроек", http.StatusBadRequest)
		return 0, false
	}
	return version, true
}

func (h handler) saveConnection(w http.ResponseWriter, r *http.Request) {
	version, ok := parseConnectionForm(w, r)
	if !ok {
		return
	}
	identity := r.PostForm.Get("identity")
	if identity != "same" && identity != "new" {
		http.Error(w, "Явно выберите идентичность HIS", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	err := h.integration.SaveSettings(ctx, r.PostForm.Get("origin"), r.PostForm.Get("apiKey"), identity == "new", version)
	if err != nil {
		h.connectionPage(w, r, err.Error())
		return
	}
	http.Redirect(w, r, "/connection?saved=1", http.StatusSeeOther)
}
func (h handler) checkConnection(w http.ResponseWriter, r *http.Request) {
	version, ok := parseConnectionForm(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := h.integration.Connect(ctx, version); err != nil {
		h.connectionPage(w, r, err.Error())
		return
	}
	h.connectionPage(w, r, "Проверка HIS и FHIR R5 успешна на момент запроса")
}
