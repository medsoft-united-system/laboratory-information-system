package httpui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/requests"
)

type historyView struct {
	Rows         []historyRow
	Search, Next string
}

func (h handler) registerHistory(mux *http.ServeMux) {
	mux.HandleFunc("GET /history", h.history)
	if h.archive != nil {
		mux.HandleFunc("GET /history/{id}", h.historyRecord)
	}
}

func (h handler) history(w http.ResponseWriter, r *http.Request) {
	if h.archive != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		query, err := parseHistoryQuery(r)
		if err != nil {
			h.requestsError(w, requests.ErrInput)
			return
		}
		result, err := h.archive.List(ctx, query)
		records := result.Records
		if err != nil {
			h.renderStatus(w, page{Title: "История", Message: "Хранилище истории недоступно"}, 503)
			return
		}
		rows := make([]historyRow, 0, len(records))
		for _, record := range records {
			d := record.Details
			rows = append(rows, historyRow{Connection: record.ConnectionName, Origin: record.Origin, EndpointID: record.EndpointID, OrderID: d.Order.ID, ResultID: d.Result.ID, Saved: displayTime(record.SavedAt), ID: record.ID, Patient: d.Patient.Name, Test: d.Order.Name, Value: d.Result.Value, Issued: displayTime(d.Result.IssuedAt), URL: "/history/" + record.ID})
		}
		message := "История пока пуста"
		if query.Search != "" {
			message = "Результаты поиска по истории"
		}
		if len(rows) > 0 {
			message = "Сохранённые результаты"
		}
		next := ""
		if result.More && len(records) > 0 {
			last := records[len(records)-1]
			next = "/history?" + url.Values{"q": {query.Search}, "before": {last.SavedAt.UTC().Format(time.RFC3339Nano)}, "id": {last.ID}}.Encode()
		}
		h.render(w, page{Title: "История анализов", Message: message, Detail: "Найдите результат по пациенту, названию анализа или его номеру.", History: &historyView{Rows: rows, Search: query.Search, Next: next}})
		return
	}
	content := page{Title: "История анализов", Message: "История пока пуста", Detail: "Хранилище истории ещё не подключено. После его подключения здесь будут доступны завершённые анализы, в том числе при выключенной HIS."}
	if h.store != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		count, err := h.store.CompletedCount(ctx)
		if err != nil {
			http.Error(w, "Хранилище истории недоступно", http.StatusServiceUnavailable)
			return
		}
		content.Detail = "История хранится в собственной PostgreSQL LIS. Просмотр результатов будет добавлен на этапе проведения анализов."
		if count > 0 {
			content.Message = "В истории есть завершённые анализы"
		}
	}
	h.render(w, content)
}

func parseHistoryQuery(r *http.Request) (analyses.HistoryQuery, error) {
	q := analyses.HistoryQuery{Limit: 20}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return q, err
	}
	for key, value := range values {
		if len(value) != 1 || (key != "q" && key != "before" && key != "id") {
			return q, requests.ErrInput
		}
	}
	q.Search = strings.TrimSpace(values.Get("q"))
	q.BeforeID = values.Get("id")
	if value := values.Get("before"); value != "" {
		q.Before, err = time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return q, err
		}
	}
	if !q.Valid() {
		return q, requests.ErrInput
	}
	return q, nil
}
