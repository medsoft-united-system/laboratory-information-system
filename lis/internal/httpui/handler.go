// Package httpui renders the operator interface. It does not call HIS directly.
package httpui

import (
	"bytes"
	"context"
	"html/template"
	"net/http"

	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/web"
)

type page struct {
	Title   string
	Message string
	Detail  string
	Form    *connectionForm
}

// Storage supplies local data; no operation depends on HIS availability.
type Storage interface {
	Ping(context.Context) error
	HasConnection(context.Context) (bool, error)
	CompletedCount(context.Context) (int, error)
}

type handler struct {
	store       Storage
	template    *template.Template
	integration *integration.Service
}

// NewHandler registers pages with instance-local dependencies.
func NewHandler(store Storage, service *integration.Service) http.Handler {
	h := handler{store: store, template: template.Must(web.PageTemplate()), integration: service}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/connection", http.StatusSeeOther) })
	h.registerHealth(mux)
	h.registerConnection(mux)
	h.registerRequests(mux)
	h.registerHistory(mux)
	return http.NewCrossOriginProtection().Handler(mux)
}

func (h handler) render(w http.ResponseWriter, content page) {
	var body bytes.Buffer
	if err := h.template.Execute(&body, content); err != nil {
		http.Error(w, "Не удалось отобразить страницу", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	w.Write(body.Bytes())
}
