package httpui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"laboratory-information-system/lis/internal/analyses"
)

type presenceStub struct {
	saved    map[string]string
	err      error
	calls    int
	endpoint string
	orders   []string
}

func (p *presenceStub) Lookup(_ context.Context, endpoint string, orders []string) (map[string]string, error) {
	p.calls++
	p.endpoint = endpoint
	p.orders = append([]string(nil), orders...)
	return p.saved, p.err
}
func TestCompletedViewsExposeMissingLocalHistory(t *testing.T) {
	for _, kind := range []string{"missing", "saved", "unavailable"} {
		t.Run(kind, func(t *testing.T) {
			test := setupQueue(t, "completed")
			lookup := &presenceStub{saved: map[string]string{}}
			if kind == "saved" {
				lookup.saved[requestID] = "66666666-6666-4666-8666-666666666666"
			}
			if kind == "unavailable" {
				lookup.err = errors.New("private database diagnostics")
			}
			test.deps.HistoryLookup = lookup
			test.deps.Recovery = analyses.NewRecovery(test.deps.Requests, &performArchive{})
			handler := NewHandler(test.deps)
			response := queueGET(handler, "/requests?status=completed")
			if response.Code != 200 || lookup.calls != 1 || lookup.endpoint == "" || len(lookup.orders) == 0 {
				t.Fatal("completed page did not check local history in one batch")
			}
			want := "Нет в истории LIS"
			if kind == "saved" {
				want = "В истории LIS"
			}
			if kind == "unavailable" {
				want = "Не удалось проверить историю LIS"
			}
			if !strings.Contains(response.Body.String(), want) || strings.Contains(response.Body.String(), "private database") {
				t.Fatalf("history status missing/unsafe: %s", response.Body.String())
			}
			if kind == "missing" && !strings.Contains(response.Body.String(), "/recover?state=") {
				t.Fatal("missing history lacks an explicit recovery action")
			}
			response = queueGET(handler, "/requests/"+requestID)
			if response.Code != 200 || !strings.Contains(response.Body.String(), want) || !strings.Contains(response.Body.String(), "Отрицательно") {
				t.Fatal("completed details hid status or HIS result")
			}
			if kind == "missing" && strings.Count(response.Body.String(), "/recover?state=") != 1 {
				t.Fatal("card must have exactly one recovery action")
			}
			if kind == "saved" && !strings.Contains(response.Body.String(), "/history/66666666-6666-4666-8666-666666666666") {
				t.Fatal("saved result lacks local link")
			}
			if test.posts.Load() != 0 {
				t.Fatal("history check sent a medical POST")
			}
		})
	}
	test := setupQueue(t, "active")
	lookup := &presenceStub{}
	test.deps.HistoryLookup = lookup
	if page := queueGET(NewHandler(test.deps), "/requests"); page.Code != 200 || lookup.calls != 0 {
		t.Fatal("active queue checked nonexistent history")
	}
}
