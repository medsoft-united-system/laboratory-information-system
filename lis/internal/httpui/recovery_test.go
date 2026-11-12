package httpui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/requests"
)

func (a *performArchive) Restore(ctx context.Context, d requests.Details) (string, error) {
	if a.record.ID != "" {
		return a.record.ID, nil
	}
	return a.Save(ctx, d)
}
func TestRecoveryHTTPOnlyReadsHIS(t *testing.T) {
	for _, mode := range []string{"completed", "recover database", "active empty result", "missing result", "many results", "offline", "unauthorized", "forbidden"} {
		t.Run(mode, func(t *testing.T) {
			test := setupQueue(t, mode)
			archive := &performArchive{fail: mode == "recover database"}
			test.deps.Recovery = analyses.NewRecovery(test.deps.Requests, archive)
			test.deps.Archive = archive
			handler := NewHandler(test.deps)
			nav := navigation{cipher: test.deps.NavigationCipher, now: time.Now}
			snapshot, err := test.service.Snapshot(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			state := stateFor(snapshot, "detail")
			state.OrderID = requestID
			token, err := nav.encode(state)
			if err != nil {
				t.Fatal(err)
			}
			path := "/requests/" + requestID + "/recover"
			before := test.medical.Load()
			form := queueGET(handler, path+"?"+url.Values{"state": {token}}.Encode())
			if form.Code != 200 || test.medical.Load() != before || archive.calls != 0 {
				t.Fatal("GET confirmation performed recovery")
			}
			values := url.Values{"csrf": {findLink(t, form.Body.String(), `name="csrf" value="([^"]+)"`)}, "state": {token}, "version": {"0"}}
			submit := func(cookie bool) *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if cookie {
					for _, c := range form.Result().Cookies() {
						r.AddCookie(c)
					}
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				return w
			}
			if w := submit(false); w.Code != 403 || test.medical.Load() != before {
				t.Fatal("CSRF recovery bypass")
			}
			response := submit(true)
			if mode == "completed" {
				if response.Code != 303 || archive.calls != 1 {
					t.Fatalf("restore: %d %s", response.Code, response.Body.String())
				}
				if second := submit(true); second.Code != 303 || archive.calls != 1 {
					t.Fatal("repeated recovery not idempotent")
				}
			} else if mode == "recover database" {
				if response.Code != 503 || archive.calls != 1 || !strings.Contains(response.Body.String(), "Не удалось сохранить результат в истории") {
					t.Fatal("restore DB failure hidden")
				}
			} else if response.Code < 400 || archive.calls != 0 {
				t.Fatalf("invalid recovery accepted: %d", response.Code)
			}
			if test.posts.Load() != 0 {
				t.Fatal("recovery sent medical POST")
			}
			// Signed state cannot cross a settings change or be tampered with.
			before = test.medical.Load()
			values.Set("state", token+"x")
			if response = submit(true); response.Code != 400 || test.medical.Load() != before {
				t.Fatal("tampered recovery state accepted")
			}
			values.Set("state", token)
			if err = test.service.SaveSettings(context.Background(), "https://different.invalid", "key", true, 1); err != nil {
				t.Fatal(err)
			}
			if response = submit(true); response.Code != 303 || response.Header().Get("Location") != "/connection" || test.medical.Load() != before {
				t.Fatal("recovery read a different HIS")
			}
		})
	}
}

func TestRecoveryAfterHISAcceptedAndDisconnected(t *testing.T) {
	test := setupQueue(t, "perform accepted disconnect")
	archive := &performArchive{}
	test.deps.Analyses = analyses.NewService(test.deps.Requests, test.source, archive)
	test.deps.Recovery = analyses.NewRecovery(test.deps.Requests, archive)
	test.deps.Archive = archive
	handler := NewHandler(test.deps)
	form := queueGET(handler, "/requests/"+requestID+"/perform")
	values := url.Values{"csrf": {findLink(t, form.Body.String(), `name="csrf" value="([^"]+)"`)}, "attempt": {findLink(t, form.Body.String(), `name="attempt" value="([^"]+)"`)}, "version": {"0"}, "value": {"Отрицательно"}}
	submit := func(path string, values url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	response := submit("/requests/"+requestID+"/perform", values, form.Result().Cookies())
	if response.Code != 502 || archive.calls != 0 || test.posts.Load() != 1 {
		t.Fatalf("uncertain outcome: %d", response.Code)
	}
	recoveryURL := findLink(t, response.Body.String(), `href="([^"]+/recover\?state=[^"]+)"`)
	form = queueGET(handler, recoveryURL)
	values = url.Values{"csrf": {findLink(t, form.Body.String(), `name="csrf" value="([^"]+)"`)}, "state": {findLink(t, form.Body.String(), `name="state" value="([^"]+)"`)}, "version": {"0"}}
	response = submit("/requests/"+requestID+"/recover", values, form.Result().Cookies())
	if response.Code != 303 || archive.calls != 1 || test.posts.Load() != 1 || archive.record.Details.Result.Value != "Отрицательно" {
		t.Fatalf("recovery: %d %s", response.Code, response.Body.String())
	}
	issued := archive.record.Details.Result.IssuedAt
	if response = submit("/requests/"+requestID+"/recover", values, form.Result().Cookies()); response.Code != 303 || archive.calls != 1 || !archive.record.Details.Result.IssuedAt.Equal(issued) || test.posts.Load() != 1 {
		t.Fatal("repeat changed result or sent POST")
	}
}
