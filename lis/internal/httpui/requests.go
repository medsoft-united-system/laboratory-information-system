package httpui

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"laboratory-information-system/lis/internal/requests"
)

type queueRow struct {
	ID, Patient, BirthDate, Test, LOINC, Authored, Status, URL string
	History                                                    localHistoryView
}
type queueView struct {
	Rows                                []queueRow
	Status, NextURL, RefreshURL, Loaded string
}

func (h handler) registerRequests(mux *http.ServeMux) {
	mux.HandleFunc("GET /requests", h.requestList)
}

func (h handler) listQuery(r *http.Request) (requests.Query, error) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return requests.Query{}, requests.ErrInput
	}
	for key, value := range values {
		if (key != "state" && key != "status") || len(value) != 1 {
			return requests.Query{}, requests.ErrInput
		}
	}
	query := requests.Query{Status: "active", Count: 20}
	if status := values.Get("status"); status != "" {
		query.Status = status
	}
	if token := values.Get("state"); token != "" {
		state, err := h.navigation.decode(token, "page")
		if err != nil {
			return requests.Query{}, requests.ErrInput
		}
		if values.Has("status") && values.Get("status") != state.Status {
			return requests.Query{}, requests.ErrInput
		}
		expected, err := state.snapshot()
		if err != nil {
			return requests.Query{}, requests.ErrInput
		}
		query = requests.Query{Status: state.Status, Count: state.Count, Next: state.Next, Expected: &expected}
	}
	if query.Status != "active" && query.Status != "completed" {
		return requests.Query{}, requests.ErrInput
	}
	return query, nil
}

func (h handler) requestList(w http.ResponseWriter, r *http.Request) {
	if h.requests == nil {
		content := page{Title: "Назначения", Message: "Подключение к HIS не настроено", Detail: "После настройки подключения здесь можно будет вручную загрузить назначения из HIS."}
		if h.loadConnection(w, r, &content) {
			h.render(w, content)
		}
		return
	}
	query, err := h.listQuery(r)
	if err != nil {
		h.requestsError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	result, err := h.requests.List(ctx, query)
	if err != nil {
		h.requestsError(w, err)
		return
	}
	view := &queueView{Status: result.Status, RefreshURL: "/requests?" + url.Values{"status": {result.Status}}.Encode(), Loaded: time.Now().UTC().Format("02.01.2006 15:04:05 UTC"), Rows: make([]queueRow, 0, len(result.Rows))}
	history := map[string]localHistoryView{}
	if result.Status == "completed" {
		ids := make([]string, 0, len(result.Rows))
		for _, row := range result.Rows {
			ids = append(ids, row.Order.ID)
		}
		history = h.localHistory(ctx, result.Snapshot, ids)
	}
	for _, row := range result.Rows {
		state := stateFor(result.Snapshot, "detail")
		state.OrderID = row.Order.ID
		token, err := h.navigation.encode(state)
		if err != nil {
			h.requestsError(w, err)
			return
		}
		view.Rows = append(view.Rows, queueRow{
			ID: row.Order.ID, Patient: row.Patient.Name, BirthDate: birthDate(row.Patient.BirthDate),
			Test: row.Order.Name, LOINC: row.Order.LOINC, Authored: displayTime(row.Order.AuthoredAt),
			Status: orderStatus(row.Order.Status), History: history[row.Order.ID], URL: "/requests/" + row.Order.ID + "?" + url.Values{"state": {token}}.Encode(),
		})
	}
	if result.Next != "" {
		state := stateFor(result.Snapshot, "page")
		state.Status = result.Status
		state.Count = result.Count
		state.Next = result.Next
		token, err := h.navigation.encode(state)
		if err != nil {
			h.requestsError(w, err)
			return
		}
		view.NextURL = "/requests?" + url.Values{"state": {token}}.Encode()
	}
	message := "Назначения из HIS"
	if len(view.Rows) == 0 {
		message = "Нет назначений"
		if view.NextURL != "" {
			message = "На этой странице нет назначений"
		}
	}
	h.render(w, page{Title: "Назначения", Message: message, Detail: "Список отражает состояние HIS на момент загрузки. Для актуальных данных обновите очередь.", Queue: view})
}
