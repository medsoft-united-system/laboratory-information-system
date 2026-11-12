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

type performView struct{ ID, Patient, Test, LOINC, Attempt, CSRF, BackURL, Value, ValueError string }

func (h handler) registerPerform(mux *http.ServeMux) {
	if h.analyses == nil {
		return
	}
	mux.HandleFunc("GET /requests/{id}/perform", h.openPerform)
	mux.HandleFunc("POST /requests/{id}/perform", h.confirmPerform)
}
func (h handler) openPerform(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.requestsError(w, requests.ErrInput)
		return
	}
	for key, value := range values {
		if key != "state" || len(value) != 1 {
			h.requestsError(w, requests.ErrInput)
			return
		}
	}
	var expected *integration.Snapshot
	if token := values.Get("state"); token != "" {
		state, err := h.navigation.decode(token, "detail")
		if err != nil || state.OrderID != r.PathValue("id") {
			h.requestsError(w, requests.ErrInput)
			return
		}
		snapshot, err := state.snapshot()
		if err != nil {
			h.requestsError(w, requests.ErrInput)
			return
		}
		expected = &snapshot
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	form, err := h.analyses.Open(ctx, r.PathValue("id"), expected)
	if errors.Is(err, analyses.ErrCompleted) {
		h.redirectCompleted(w, r, form)
		return
	}
	if err != nil {
		h.performError(w, r.PathValue("id"), err, expected)
		return
	}
	h.renderPerform(w, r, form, "", "", http.StatusOK)
}
func (h handler) renderPerform(w http.ResponseWriter, r *http.Request, form analyses.Form, value, valueError string, status int) {
	csrf, err := csrfToken(w, r)
	if err != nil {
		h.requestsError(w, err)
		return
	}
	back, err := h.detailsURL(form.Details.Order.ID, form.Details.Snapshot)
	if err != nil {
		h.requestsError(w, err)
		return
	}
	view := &performView{ID: form.Details.Order.ID, Patient: form.Details.Patient.Name, Test: form.Details.Order.Name, LOINC: form.Details.Order.LOINC, Attempt: form.Attempt, CSRF: csrf, BackURL: back, Value: value, ValueError: valueError}
	h.renderStatus(w, page{Title: "Провести анализ", Message: "Проверьте пациента и анализ перед подтверждением", Detail: "Введите только фактический результат. Дату фиксации определяет сервер LIS.", Perform: view}, status)
}
func (h handler) redirectCompleted(w http.ResponseWriter, r *http.Request, form analyses.Form) {
	target, err := h.detailsURL(form.Details.Order.ID, form.Details.Snapshot)
	if err != nil {
		h.requestsError(w, err)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (h handler) confirmPerform(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		h.requestsError(w, requests.ErrInput)
		return
	}
	if _, ok := parseConnectionForm(w, r); !ok {
		return
	}
	for key, value := range r.PostForm {
		if len(value) != 1 || (key != "csrf" && key != "version" && key != "attempt" && key != "value") {
			h.requestsError(w, requests.ErrInput)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	id, err := h.analyses.Perform(ctx, r.PostForm.Get("attempt"), r.PathValue("id"), r.PostForm.Get("value"))
	if errors.Is(err, analyses.ErrValue) {
		form, retryErr := h.analyses.Retry(ctx, r.PostForm.Get("attempt"), r.PathValue("id"))
		switch {
		case errors.Is(retryErr, analyses.ErrCompleted):
			h.redirectCompleted(w, r, form)
			return
		case retryErr == nil:
			h.renderPerform(w, r, form, r.PostForm.Get("value"), analyses.ErrValue.Error(), http.StatusBadRequest)
			return
		default:
			err = retryErr
		}
	}
	if err != nil {
		var expected *integration.Snapshot
		snapshot, canonical, ok := h.analyses.AttemptContext(r.PostForm.Get("attempt"), r.PathValue("id"))
		id := r.PathValue("id")
		if ok {
			expected = &snapshot
			id = canonical
		}
		h.performError(w, id, err, expected)
		return
	}
	http.Redirect(w, r, "/history/"+id, http.StatusSeeOther)
}
func (h handler) performError(w http.ResponseWriter, id string, err error, expected *integration.Snapshot) {
	status, message := requestError(err)
	switch {
	case errors.Is(err, analyses.ErrValue):
		status, message = 400, analyses.ErrValue.Error()
	case errors.Is(err, analyses.ErrAttempt), errors.Is(err, analyses.ErrCompleted), errors.Is(err, analyses.ErrOrderChanged):
		status, message = 409, err.Error()
	case errors.Is(err, analyses.ErrHistory):
		status, message = 503, analyses.ErrHistory.Error()
	case analyses.Unknown(err):
		status, message = 502, analyses.ErrUnknown.Error()
	default:
		var source *requests.SourceError
		if errors.As(err, &source) && source.Status == 409 {
			status = 409
			message = "HIS сообщила о конфликте. Проверьте сохранённый результат через GET"
			if source.Code == "state_conflict" {
				message = "Данные HIS изменились во время отправки. Проверьте состояние через GET"
			}
		}
	}
	path := ""
	restore := ""
	if expected != nil {
		restore = h.recoveryURL(id, *expected)
		state := stateFor(*expected, "detail")
		state.OrderID = id
		if token, err := h.navigation.encode(state); err == nil {
			path = "/requests/" + id + "?" + url.Values{"state": {token}}.Encode()
		}
	}
	h.renderStatus(w, page{Title: "Результат отправки", Message: message, Detail: "Повторная отправка автоматически не выполняется. Для нового ввода откройте очередь и проверьте состояние заказа.", CheckURL: path, RestoreURL: restore}, status)
}
