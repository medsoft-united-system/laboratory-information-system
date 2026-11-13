package httpui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

type connectionForm struct {
	Origin, EndpointID, Name, CSRF, Identity, InvalidField                       string
	Version                                                                      int64
	HasKey, NeedsKey, Configured, Reconnect, ConnectedOnce, Disconnected, Active bool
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
	h.renderConnection(w, r, message, nil)
}

func (h handler) connectionError(w http.ResponseWriter, r *http.Request, failure error) {
	h.renderConnection(w, r, "", failure)
}

func (h handler) renderConnection(w http.ResponseWriter, r *http.Request, message string, failure error) {
	content := page{Title: "Подключение", Message: "Подключитесь к медицинской системе", Detail: "Введите адрес клиники и ключ доступа.", HideAnalysesNav: true, HideHistoryNav: true}
	if h.integration == nil {
		if !h.loadConnection(w, r, &content) {
			return
		}
		h.render(w, content)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	view, err := h.integration.View(ctx)
	if err != nil {
		content.Error = integration.ErrSettingsUnavailable.Error()
		content.Message = ""
		content.Detail = ""
		h.renderStatus(w, content, http.StatusServiceUnavailable)
		return
	}
	csrf, err := csrfToken(w, r)
	if err != nil {
		http.Error(w, "Не удалось открыть форму", 500)
		return
	}
	active := view.Configured && view.ConnectedOnce && !view.Disconnected
	name := view.Name
	if name == view.Origin {
		name = ""
	}
	if active && name == "" {
		name = "Медицинская система"
	}
	identity := "same"
	if !view.Configured {
		identity = "new"
	}
	// Retain a rejected choice only while the saved settings are still unchanged.
	if version, err := strconv.ParseInt(r.PostForm.Get("version"), 10, 64); err == nil && version == view.Version {
		switch selected := r.PostForm.Get("identity"); selected {
		case "same", "new", "replace":
			identity = selected
		}
	}
	content.Form = &connectionForm{Origin: view.Origin, EndpointID: view.EndpointID, Name: name, Version: view.Version, HasKey: view.HasKey, NeedsKey: !view.HasKey || identity != "same", Identity: identity, Configured: view.Configured, Reconnect: view.Reconnect, ConnectedOnce: view.ConnectedOnce, Disconnected: view.Disconnected, Active: active, CSRF: csrf}
	content.HideAnalysesNav = !active
	content.HideHistoryNav = !h.historyAllowed(ctx, view)
	if active {
		content.Message = ""
		content.Detail = ""
	}
	if view.Disconnected {
		content.Message = "Подключение отключено"
		content.Detail = "Выберите клинику и подключитесь, когда будете готовы."
	}
	if message != "" {
		content.Message = message
	}
	if failure != nil {
		content.Error = connectionErrorMessage(failure)
		content.Message = ""
		content.Detail = ""
		content.Form.InvalidField = connectionErrorField(failure)
		if content.Form.InvalidField == "apiKey" && !active {
			content.Form.NeedsKey = true
			if view.HasKey {
				content.Form.Identity = "replace"
			}
		}
	}
	status := http.StatusOK
	var formFailure connectionFormError
	if errors.As(failure, &formFailure) {
		status = formFailure.status()
	}
	h.renderStatus(w, content, status)
}

func (h handler) saveConnection(w http.ResponseWriter, r *http.Request) {
	version, ok := h.connectionVersion(w, r)
	if !ok {
		return
	}
	identity := r.PostForm.Get("identity")
	if identity == "replace" {
		if strings.TrimSpace(r.PostForm.Get("apiKey")) == "" {
			h.connectionError(w, r, integration.ErrNewKeyRequired)
			return
		}
		identity = "same"
	}
	if identity != "same" && identity != "new" {
		h.connectionError(w, r, errInvalidConnectionChoice)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	before, err := h.integration.View(ctx)
	if err != nil {
		h.connectionError(w, r, integration.ErrSettingsUnavailable)
		return
	}
	origin, err := integration.ParseOrigin(r.PostForm.Get("origin"))
	if err != nil {
		h.connectionError(w, r, err)
		return
	}
	if before.ConnectedOnce && !before.Disconnected && (identity == "new" || origin.String() != before.Origin) {
		h.connectionError(w, r, integration.ErrDisconnectRequired)
		return
	}
	err = h.integration.SaveSettingsNamed(ctx, origin.String(), r.PostForm.Get("apiKey"), r.PostForm.Get("name"), identity == "new", version)
	if err != nil {
		h.connectionError(w, r, err)
		return
	}
	current, err := h.integration.View(ctx)
	if err != nil {
		h.connectionError(w, r, integration.ErrSettingsUnavailable)
		return
	}
	if current.Reconnect || current.Disconnected || !current.ConnectedOnce {
		if err = h.integration.Connect(ctx, current.Version); err != nil {
			h.connectionError(w, r, err)
			return
		}
	}
	http.Redirect(w, r, "/requests", http.StatusSeeOther)
}
func (h handler) checkConnection(w http.ResponseWriter, r *http.Request) {
	version, ok := h.connectionVersion(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := h.integration.Connect(ctx, version); err != nil {
		h.connectionError(w, r, err)
		return
	}
	h.connectionPage(w, r, "Подключено")
}
func (h handler) disconnectConnection(w http.ResponseWriter, r *http.Request) {
	version, ok := h.connectionVersion(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := h.integration.Disconnect(ctx, version); err != nil {
		h.connectionError(w, r, err)
		return
	}
	http.Redirect(w, r, "/connection", http.StatusSeeOther)
}
func (h handler) connectionStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(h.integration.Status(ctx))
}
