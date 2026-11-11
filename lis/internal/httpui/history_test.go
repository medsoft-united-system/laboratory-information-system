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
