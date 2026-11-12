package httpui

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

type orderView struct {
	ID, PatientID, PractitionerID, ResultID  string
	Patient, Practitioner, BirthDate, Gender string
	Test, LOINC, Comment                     string
	Authored, Status, Value, Issued, BackURL string
	HistoricalDoctor, Completed              bool
	PerformURL                               string
	History                                  localHistoryView
}

func (h handler) registerRequestDetails(mux *http.ServeMux) {
	mux.HandleFunc("GET /requests/{id}", h.requestDetails)
}
func (h handler) requestDetails(w http.ResponseWriter, r *http.Request) {
	if h.requests == nil {
		h.requestsError(w, integration.ErrNotConfigured)
		return
	}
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
	details, err := h.requests.Details(ctx, r.PathValue("id"), expected)
	if err != nil {
		h.requestsError(w, err)
		return
	}
	view := &orderView{
		ID: details.Order.ID, Patient: details.Patient.Name, PatientID: details.Patient.ID,
		BirthDate: birthDate(details.Patient.BirthDate), Gender: gender(details.Patient.Gender),
		Practitioner: details.Practitioner.Name, PractitionerID: details.Practitioner.ID,
		HistoricalDoctor: !details.Practitioner.Active, Test: details.Order.Name, LOINC: details.Order.LOINC,
		Comment: details.Order.Comment, Authored: displayTime(details.Order.AuthoredAt),
		Status: orderStatus(details.Order.Status), Completed: details.Order.Status == "completed",
		BackURL: "/requests?" + url.Values{"status": {details.Order.Status}}.Encode(),
	}

	if details.Order.Status == "active" && h.analyses != nil {
		state := stateFor(details.Snapshot, "detail")
		state.OrderID = details.Order.ID
		token, err := h.navigation.encode(state)
		if err != nil {
			h.requestsError(w, err)
			return
		}
		view.PerformURL = "/requests/" + details.Order.ID + "/perform?" + url.Values{"state": {token}}.Encode()
	}
	if details.Order.Status == "completed" {
		view.History = h.localHistory(ctx, details.Snapshot, []string{details.Order.ID})[details.Order.ID]
		// The card already has its page-level recovery action.
		view.History.RestoreURL = ""
	}
	if details.Result != nil {
		view.Value = details.Result.Value
		view.Issued = displayTime(details.Result.IssuedAt)
		view.ResultID = details.Result.ID
	}
	h.render(w, page{Title: "Карточка анализа", Message: view.Status, Detail: "Назначение, пациент и врач получены из HIS.", Order: view, RestoreURL: h.recoveryURL(details.Order.ID, details.Snapshot)})
}
func displayTime(value time.Time) string { return value.UTC().Format("02.01.2006 15:04:05 UTC") }
func birthDate(value string) string {
	date, err := time.Parse("2006-01-02", value)
	if err != nil {
		return value
	}
	return date.Format("02.01.2006")
}
func orderStatus(value string) string {
	if value == "completed" {
		return "Выполнен · только чтение"
	}
	return "Ожидает результата"
}
func gender(value string) string {
	switch value {
	case "male":
		return "Мужской"
	case "female":
		return "Женский"
	case "other":
		return "Другой"
	default:
		return "Не указан"
	}
}
