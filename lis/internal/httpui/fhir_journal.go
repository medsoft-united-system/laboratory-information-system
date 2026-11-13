package httpui

import (
	"net/http"

	"laboratory-information-system/lis/internal/fhirlog"
)

type journalView struct {
	fhirlog.View
	CSRF                string
	Limit, BodyLimitKiB int
}

func (h handler) registerFHIRJournal(mux *http.ServeMux) {
	if h.journal == nil {
		return
	}
	mux.HandleFunc("GET /fhir-log", h.fhirJournal)
	mux.HandleFunc("POST /fhir-log/start", h.journalAction(h.journal.Start))
	mux.HandleFunc("POST /fhir-log/stop", h.journalAction(h.journal.Stop))
	mux.HandleFunc("POST /fhir-log/clear", h.journalAction(h.journal.Clear))
}

func (h handler) fhirJournal(w http.ResponseWriter, r *http.Request) {
	csrf, err := csrfToken(w, r)
	if err != nil {
		http.Error(w, "Не удалось открыть журнал", 500)
		return
	}
	view := &journalView{View: h.journal.Snapshot(), CSRF: csrf, Limit: fhirlog.MaxEntries, BodyLimitKiB: fhirlog.MaxBodyBytes / 1024}
	h.render(w, page{Title: "Журнал FHIR", Detail: "Реальные запросы LIS к HIS. После действий в приложении обновите журнал и раскройте нужный обмен.", Journal: view})
}

func (h handler) journalAction(action func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := parseConnectionForm(w, r); !ok {
			return
		}
		action()
		http.Redirect(w, r, "/fhir-log", http.StatusSeeOther)
	}
}
