package httpui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/infrastructure/hisrequests"
	"laboratory-information-system/lis/internal/requests"
)

type performArchive struct {
	record analyses.Record
	calls  int
	fail   bool
}

func (a *performArchive) Save(_ context.Context, d requests.Details) (string, error) {
	a.calls++
	if a.fail {
		return "", errors.New("private database error")
	}
	if _, err := hisrequests.ArchivedDetails(d.Order.JSON, d.Patient.JSON, d.Practitioner.JSON, d.Result.JSON); err != nil {
		return "", err
	}
	a.record = analyses.Record{ID: "66666666-6666-4666-8666-666666666666", EndpointID: d.Snapshot.EndpointID, Details: d, SavedAt: time.Now()}
	return a.record.ID, nil
}
func (a *performArchive) Get(context.Context, string) (analyses.Record, error) { return a.record, nil }
func (a *performArchive) List(context.Context, analyses.HistoryQuery) (analyses.HistoryPage, error) {
	return analyses.HistoryPage{Records: []analyses.Record{a.record}}, nil
}

func TestPerformHTTPConfirmation(t *testing.T) {
	for _, mode := range []string{"perform success", "perform conflict", "perform unknown", "perform database"} {
		t.Run(mode, func(t *testing.T) {
			test := setupQueue(t, mode)
			// The same source/client used by queue reads is used for the single POST.
			// setupQueue exposes the adapter through a test-only field below.
			archive := &performArchive{fail: mode == "perform database"}
			test.deps.Analyses = analyses.NewService(test.deps.Requests, test.source, archive)
			test.deps.Archive = archive
			handler := NewHandler(test.deps)
			form := queueGET(handler, "/requests/"+requestID+"/perform")
			if form.Code != 200 || !strings.Contains(form.Header().Get("Content-Security-Policy"), "script-src 'self'") {
				t.Fatalf("form: %d %s", form.Code, form.Body.String())
			}
			values := url.Values{"csrf": {findLink(t, form.Body.String(), `name="csrf" value="([^"]+)"`)}, "attempt": {findLink(t, form.Body.String(), `name="attempt" value="([^"]+)"`)}, "version": {"0"}, "value": {" Отрицательно "}}
			submit := func(cookie bool) *httptest.ResponseRecorder {
				req := httptest.NewRequest("POST", "/requests/"+requestID+"/perform", strings.NewReader(values.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if cookie {
					for _, c := range form.Result().Cookies() {
						req.AddCookie(c)
					}
				}
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				return res
			}
			if res := submit(false); res.Code != 403 || test.posts.Load() != 0 {
				t.Fatal("CSRF bypass")
			}
			values.Set("patient", "forged")
			if res := submit(true); res.Code != 400 || test.posts.Load() != 0 {
				t.Fatal("forged fields accepted")
			}
			values.Del("patient")
			before := test.medical.Load()
			response := submit(true)
			want := 303
			switch mode {
			case "perform conflict":
				want = 409
			case "perform unknown":
				want = 502
			case "perform database":
				want = 503
			}
			if response.Code != want {
				t.Fatalf("confirm: %d %s", response.Code, response.Body.String())
			}
			if test.posts.Load() != 1 || test.medical.Load() <= before+1 {
				t.Fatal("missing re-read or multiple writes")
			}
			if again := submit(true); again.Code != 409 || test.posts.Load() != 1 {
				t.Fatal("confirmation replay")
			}
			if mode == "perform success" {
				if archive.calls != 1 || archive.record.Details.Result.Value != "Отрицательно" {
					t.Fatal("confirmed result missing")
				}
				// Local history must not call HIS, even with the live client still wired.
				calls := test.calls.Load()
				local := queueGET(handler, response.Header().Get("Location"))
				if local.Code != http.StatusOK || !strings.Contains(local.Body.String(), "Отрицательно") || strings.Contains(local.Body.String(), "/perform") || test.calls.Load() != calls {
					t.Fatalf("offline history: %d %s", local.Code, local.Body.String())
				}
			} else {
				if response.Header().Get("Location") != "" || !strings.Contains(response.Body.String(), "Проверить результат в HIS (GET)") {
					t.Fatal("failure reported success or manual GET missing")
				}
				if mode != "perform database" && archive.calls != 0 {
					t.Fatal("unconfirmed result archived")
				}
			}
		})
	}
}

func TestCompletedAndStaleFormsNeverSendPOST(t *testing.T) {
	test := setupQueue(t, "completed")
	archive := &performArchive{}
	test.deps.Analyses = analyses.NewService(test.deps.Requests, test.source, archive)
	handler := NewHandler(test.deps)
	if form := queueGET(handler, "/requests/"+requestID+"/perform"); form.Code != 409 || strings.Contains(form.Body.String(), "<textarea") {
		t.Fatal("completed order permits input")
	}
	if test.posts.Load() != 0 {
		t.Fatal("completed order wrote a result")
	}
	test = setupQueue(t, "perform success")
	test.deps.Analyses = analyses.NewService(test.deps.Requests, test.source, archive)
	handler = NewHandler(test.deps)
	form := queueGET(handler, "/requests/"+requestID+"/perform")
	values := url.Values{"csrf": {findLink(t, form.Body.String(), `name="csrf" value="([^"]+)"`)}, "attempt": {findLink(t, form.Body.String(), `name="attempt" value="([^"]+)"`)}, "version": {"0"}, "value": {"5.6"}}
	if err := test.service.SaveSettings(context.Background(), "https://different.invalid", "new-key", true, 1); err != nil {
		t.Fatal(err)
	}
	before := test.calls.Load()
	req := httptest.NewRequest("POST", "/requests/"+requestID+"/perform", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range form.Result().Cookies() {
		req.AddCookie(c)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != 409 || test.calls.Load() != before || test.posts.Load() != 0 {
		t.Fatalf("stale form reached a different HIS: %d", response.Code)
	}
}
