package httpui

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/requests"
)

type historyArchive struct {
	query analyses.HistoryQuery
	calls int
}

func (a *historyArchive) Get(context.Context, string) (analyses.Record, error) {
	return analyses.Record{}, analyses.ErrNotFound
}
func (a *historyArchive) List(_ context.Context, q analyses.HistoryQuery) (analyses.HistoryPage, error) {
	a.calls++
	a.query = q
	d := requests.Details{Patient: requests.Patient{Name: "<script>patient</script>"}, Order: requests.Order{Name: "Glucose"}, Result: &requests.Result{Value: "5.6"}}
	r := analyses.Record{ID: "66666666-6666-4666-8666-666666666666", Details: d, SavedAt: time.Date(2026, 11, 11, 12, 0, 0, 123456000, time.UTC)}
	return analyses.HistoryPage{Records: []analyses.Record{r}, More: q.Before.IsZero()}, nil
}
func TestLocalHistorySearchPagingAndValidation(t *testing.T) {
	archive := &historyArchive{}
	handler := NewHandler(Dependencies{Archive: archive})
	response := queueGET(handler, "/history?"+url.Values{"q": {"Петров & glucose"}}.Encode())
	if response.Code != 200 || archive.query.Search != "Петров & glucose" || strings.Contains(response.Body.String(), "<script>patient</script>") || !strings.Contains(response.Body.String(), "&lt;script&gt;patient") {
		t.Fatalf("history: %d %s", response.Code, response.Body.String())
	}
	next := findLink(t, response.Body.String(), `rel="next" href="([^"]+)"`)
	response = queueGET(handler, next)
	if response.Code != 200 || archive.query.Before.IsZero() || archive.query.BeforeID == "" || archive.query.Search != "Петров & glucose" || strings.Contains(response.Body.String(), `rel="next"`) {
		t.Fatal("paging lost filter/cursor")
	}
	before := archive.calls
	for _, path := range []string{"/history?q=a&q=b", "/history?before=bad", "/history?id=bad", "/history?next=https://evil.invalid", "/history?q=" + strings.Repeat("x", 201)} {
		if response = queueGET(handler, path); response.Code != 400 {
			t.Fatalf("invalid query accepted: %s", path)
		}
	}
	if archive.calls != before {
		t.Fatal("invalid history query reached storage")
	}
	if response = queueGET(handler, "/history/66666666-6666-4666-8666-666666666666"); response.Code != 404 {
		t.Fatal("missing local record")
	}
	r := httptest.NewRequest("POST", "/history", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 405 {
		t.Fatal("history allows edits")
	}
}

type multiSourceHistory struct{ historyArchive }

func (a *multiSourceHistory) List(context.Context, analyses.HistoryQuery) (analyses.HistoryPage, error) {
	d := requests.Details{Patient: requests.Patient{Name: "Тестовый пациент"}, Order: requests.Order{ID: "11111111-1111-4111-8111-111111111111", Name: "Глюкоза"}, Result: &requests.Result{ID: "44444444-4444-4444-8444-444444444444", Value: "5.6"}}
	return analyses.HistoryPage{Records: []analyses.Record{
		{ID: "66666666-6666-4666-8666-666666666666", EndpointID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", ConnectionName: "Клиника А", Details: d, SavedAt: time.Now()},
		{ID: "77777777-7777-4777-8777-777777777777", EndpointID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", ConnectionName: "Клиника Б", Details: d, SavedAt: time.Now()},
	}}, nil
}
func TestIdenticalClinicalDataFromDifferentConnectionsRemainsDistinguishable(t *testing.T) {
	response := queueGET(NewHandler(Dependencies{Archive: &multiSourceHistory{}}), "/history")
	for _, text := range []string{"Клиника А", "Клиника Б", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", "Дата результата", "Сохранено"} {
		if !strings.Contains(response.Body.String(), text) {
			t.Fatalf("history source missing %s", text)
		}
	}
	if strings.Count(response.Body.String(), "Тестовый пациент") != 2 || strings.Count(response.Body.String(), "/history/66666666-6666-4666-8666-666666666666") != 1 || strings.Count(response.Body.String(), "/history/77777777-7777-4777-8777-777777777777") != 1 {
		t.Fatal("history repeated or merged distinct records")
	}
}
