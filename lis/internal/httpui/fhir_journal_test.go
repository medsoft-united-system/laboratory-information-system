package httpui

import (
	"html"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"laboratory-information-system/lis/internal/fhirlog"
)

func TestFHIRJournalViewAndProtectedControls(t *testing.T) {
	journal := fhirlog.New(false)
	handler := NewHandler(Dependencies{FHIRJournal: journal})
	response := queueGET(handler, "/fhir-log")
	if response.Code != 200 || !strings.Contains(response.Body.String(), "Начать запись") {
		t.Fatal("journal page missing")
	}
	cookie := response.Result().Cookies()[0]
	action := func(path, csrf string) *httptest.ResponseRecorder {
		values := url.Values{"csrf": {csrf}, "version": {"0"}}
		request := httptest.NewRequest("POST", path, strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.AddCookie(cookie)
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, request)
		return result
	}
	if action("/fhir-log/start", "wrong").Code != 403 || journal.Snapshot().Enabled {
		t.Fatal("journal start bypassed CSRF")
	}
	if action("/fhir-log/start", cookie.Value).Code != 303 || !journal.Snapshot().Enabled {
		t.Fatal("start failed")
	}
	journal.Record(journal.Begin(), fhirlog.Exchange{Method: "GET", URL: "https://his-api:5201/fhir/Patient/1", Sent: true, Status: 200, ResponseContentType: "application/fhir+json", ResponseBody: []byte(`{"resourceType":"Patient","name":[{"family":"<script>unsafe</script>"}]}`)})
	response = queueGET(handler, "/fhir-log")
	body := response.Body.String()
	display := html.UnescapeString(body)
	for _, text := range []string{"GET", "https://his-api:5201/fhir/Patient/1", "200", "application/fhir+json", "Patient", "Остановить запись"} {
		if !strings.Contains(display, text) {
			t.Fatal("record details missing: " + text)
		}
	}
	if strings.Contains(body, "<script>unsafe</script>") {
		t.Fatal("FHIR JSON executed as HTML")
	}
	if action("/fhir-log/stop", cookie.Value).Code != 303 || journal.Snapshot().Enabled || len(journal.Snapshot().Entries) != 1 {
		t.Fatal("stop erased records")
	}
	if action("/fhir-log/clear", "wrong").Code != 403 || len(journal.Snapshot().Entries) != 1 {
		t.Fatal("clear bypassed CSRF")
	}
	if action("/fhir-log/clear", cookie.Value).Code != 303 || len(journal.Snapshot().Entries) != 0 {
		t.Fatal("clear failed")
	}
	response = queueGET(handler, "/history")
	if !strings.Contains(response.Body.String(), `href="/fhir-log"`) {
		t.Fatal("journal unavailable from other pages")
	}
	response = queueGET(NewHandler(Dependencies{}), "/fhir-log")
	if response.Code != 404 {
		t.Fatal("journal route exists without dependency")
	}
}
