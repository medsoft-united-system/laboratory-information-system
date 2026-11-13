// Package httpui renders the operator interface. It does not call HIS directly.
package httpui

import (
	"bytes"
	"context"
	"html/template"
	"net/http"
	"time"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/fhirlog"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
	"laboratory-information-system/lis/web"
)

type page struct {
	HideAnalysesNav, HideHistoryNav bool
	ShowFHIRJournal                 bool
	ShowConnectionStatus            bool
	Journal                         *journalView
	Title                           string
	Error                           string
	Message                         string
	Detail                          string
	Form                            *connectionForm
	Queue                           *queueView
	Order                           *orderView
	Perform                         *performView
	CheckURL                        string
	History                         *historyView
	Recovery                        *recoveryView
	RestoreURL                      string
}

// Storage supplies local data; no operation depends on HIS availability.
type Storage interface {
	Ping(context.Context) error
	HasConnection(context.Context) (bool, error)
	CompletedCount(context.Context) (int, error)
}

type handler struct {
	journal       *fhirlog.Journal
	store         Storage
	template      *template.Template
	integration   *integration.Service
	requests      *requests.Service
	navigation    navigation
	analyses      *analyses.Service
	archive       analyses.Archive
	historyLookup analyses.HistoryLookup
	recovery      *analyses.Recovery
}

type Dependencies struct {
	FHIRJournal      *fhirlog.Journal
	Store            Storage
	Connections      *integration.Service
	Requests         *requests.Service
	NavigationCipher integration.Cipher
	Analyses         *analyses.Service
	Archive          analyses.Archive
	HistoryLookup    analyses.HistoryLookup
	Recovery         *analyses.Recovery
}

// NewHandler registers pages with explicit instance-local dependencies.
func NewHandler(deps Dependencies) http.Handler {
	h := handler{journal: deps.FHIRJournal, store: deps.Store, integration: deps.Connections, requests: deps.Requests, analyses: deps.Analyses, archive: deps.Archive, historyLookup: deps.HistoryLookup, recovery: deps.Recovery, template: template.Must(web.PageTemplate()), navigation: navigation{cipher: deps.NavigationCipher, now: time.Now}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/connection", http.StatusSeeOther) })
	h.registerHealth(mux)
	h.registerConnection(mux)
	h.registerRequests(mux)
	h.registerRequestDetails(mux)
	h.registerHistory(mux)
	h.registerPerform(mux)
	h.registerRecovery(mux)
	h.registerFHIRJournal(mux)
	mux.Handle("GET /static/perform.js", web.StaticHandler())
	mux.Handle("GET /static/connection.js", web.StaticHandler())
	return http.NewCrossOriginProtection().Handler(h.requireConnection(mux))
}

func (h handler) render(w http.ResponseWriter, content page) {
	h.renderStatus(w, content, http.StatusOK)
}

func (h handler) renderStatus(w http.ResponseWriter, content page, status int) {
	content.ShowConnectionStatus = h.integration != nil
	content.ShowFHIRJournal = h.journal != nil
	var body bytes.Buffer
	if err := h.template.ExecuteTemplate(&body, "page.html", content); err != nil {
		http.Error(w, "Не удалось отобразить страницу", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	policy := "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	if content.Perform != nil || content.Form != nil || content.ShowConnectionStatus {
		policy += "; script-src 'self'; connect-src 'self'"
	}
	w.Header().Set("Content-Security-Policy", policy)
	w.WriteHeader(status)
	w.Write(body.Bytes())
}
