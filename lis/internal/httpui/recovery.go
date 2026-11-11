package httpui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

type recoveryView struct{ ID, CSRF, State string }

func (h handler) registerRecovery(mux *http.ServeMux) {
	if h.recovery == nil {
		return
	}
	mux.HandleFunc("GET /requests/{id}/recover", h.openRecovery)
	mux.HandleFunc("POST /requests/{id}/recover", h.restoreHistory)
}
func (h handler) recoveryState(token, id string) (integration.Snapshot, error) {
	state, err := h.navigation.decode(token, "detail")
	if err != nil || state.OrderID != id {
		return integration.Snapshot{}, requests.ErrInput
	}
	return state.snapshot()
}
func (h handler) openRecovery(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(values) != 1 || len(values["state"]) != 1 {
		h.requestsError(w, requests.ErrInput)
		return
	}
	token := values.Get("state")
	if _, err = h.recoveryState(token, r.PathValue("id")); err != nil {
		h.requestsError(w, err)
		return
	}
	csrf, err := csrfToken(w, r)
	if err != nil {
		h.requestsError(w, err)
		return
	}
	h.render(w, page{Title: "Восстановление истории", Message: "Явная проверка результата в HIS", Detail: "Новая Observation не отправляется. При отсутствии результата повторная отправка не выполняется.", Recovery: &recoveryView{ID: r.PathValue("id"), CSRF: csrf, State: token}})
}
func (h handler) restoreHistory(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		h.requestsError(w, requests.ErrInput)
		return
	}
	if _, ok := parseConnectionForm(w, r); !ok {
		return
	}
	for key, value := range r.PostForm {
		if len(value) != 1 || (key != "csrf" && key != "version" && key != "state") {
			h.requestsError(w, requests.ErrInput)
			return
		}
	}
	snapshot, err := h.recoveryState(r.PostForm.Get("state"), r.PathValue("id"))
	if err != nil {
		h.requestsError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	id, err := h.recovery.Restore(ctx, r.PathValue("id"), &snapshot)
	if err == nil {
		http.Redirect(w, r, "/history/"+id, http.StatusSeeOther)
		return
	}
	status, message := requestError(err)
	switch {
	case errors.Is(err, analyses.ErrNoResult), errors.Is(err, analyses.ErrHistoryConflict):
		status, message = 409, err.Error()
	case errors.Is(err, analyses.ErrRestore):
		status, message = 503, err.Error()
	}
	h.renderStatus(w, page{Title: "Восстановление истории", Message: message, Detail: "Отправка медицинского результата не выполнялась. Проверку можно повторить явно.", RestoreURL: h.recoveryURL(r.PathValue("id"), snapshot)}, status)
}
func (h handler) recoveryURL(id string, snapshot integration.Snapshot) string {
	if h.recovery == nil {
		return ""
	}
	state := stateFor(snapshot, "detail")
	state.OrderID = id
	token, err := h.navigation.encode(state)
	if err != nil {
		return ""
	}
	return "/requests/" + id + "/recover?" + url.Values{"state": {token}}.Encode()
}
