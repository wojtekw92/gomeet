package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gomeet/internal/calendar"
	"gomeet/internal/sqlite"

	_ "github.com/mattn/go-sqlite3"
)

func TestAdminCalendarRequiresSession(t *testing.T) {
	recorder := httptest.NewRecorder()

	NewRouter(&recordingBookingRepository{}, "secret").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/users/host_a/calendars", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAdminCalendarWrongMethodIncludesAllowHeader(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/admin/users/host_a/calendars", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), http.MethodGet)
	}
}

func TestAdminCalendarPutThenGetWithSession(t *testing.T) {
	repo := &recordingBookingRepository{}
	router := NewRouter(repo, "secret")

	put := httptest.NewRequest(http.MethodPut, "/admin/users/host_a/calendars/work", strings.NewReader(`{"url":"https://example.com/work.ics","enabled":true}`))
	addAdminSession(put, repo)
	putRecorder := httptest.NewRecorder()
	router.ServeHTTP(putRecorder, put)
	if putRecorder.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want %d, body %s", putRecorder.Code, http.StatusOK, putRecorder.Body.String())
	}

	get := httptest.NewRequest(http.MethodGet, "/admin/users/host_a/calendars", nil)
	addAdminSession(get, repo)
	getRecorder := httptest.NewRecorder()
	router.ServeHTTP(getRecorder, get)
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d, body %s", getRecorder.Code, http.StatusOK, getRecorder.Body.String())
	}
	if !strings.Contains(getRecorder.Body.String(), `"name":"work"`) || !strings.Contains(getRecorder.Body.String(), `"enabled":true`) {
		t.Fatalf("GET body = %s, want work source", getRecorder.Body.String())
	}
}

func TestAdminCalendarSyncWritesBusyWindows(t *testing.T) {
	repo := &recordingBookingRepository{}
	router := NewRouter(repo, "secret")
	put := httptest.NewRequest(http.MethodPut, "/admin/users/host_a/calendars/work", strings.NewReader(`{"enabled":true}`))
	addAdminSession(put, repo)
	router.ServeHTTP(httptest.NewRecorder(), put)

	body := strings.NewReader(`{
		"source_name":"work",
		"from":"2026-07-13T00:00:00Z",
		"until":"2026-07-14T00:00:00Z",
		"ical":"BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:event-1\nDTSTART:20260713T073000Z\nDTEND:20260713T080000Z\nSUMMARY:Busy\nEND:VEVENT\nEND:VCALENDAR"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/admin/users/host_a/calendars/sync", body)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if len(repo.calendarBusy) != 1 || repo.calendarBusy[0].EventUID != "event-1" {
		t.Fatalf("calendar busy = %#v, want parsed event", repo.calendarBusy)
	}
	if !strings.Contains(recorder.Body.String(), `"busy_windows":1`) || !strings.Contains(recorder.Body.String(), `"source_name":"work"`) {
		t.Fatalf("body = %s, want busy count and source name", recorder.Body.String())
	}
}

func TestAdminCalendarSyncFetchesSourceURLWhenICalOmitted(t *testing.T) {
	repo := &recordingBookingRepository{}
	client := &recordingCalendarClient{data: []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:fetched-1\n" +
		"DTSTART:20260713T073000Z\n" +
		"DTEND:20260713T080000Z\n" +
		"SUMMARY:Fetched\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")}
	router := NewAdminCalendarHandlerWithClient(repo, client)
	put := httptest.NewRequest(http.MethodPut, "/admin/users/host_a/calendars/work", strings.NewReader(`{"url":"https://calendar.example/work.ics","enabled":true}`))
	addAdminSession(put, repo)
	router.ServeHTTP(httptest.NewRecorder(), put)

	body := strings.NewReader(`{
		"source_name":"work",
		"from":"2026-07-13T00:00:00Z",
		"until":"2026-07-14T00:00:00Z"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/admin/users/host_a/calendars/sync", body)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if client.fetched != 1 || client.source.URL != "https://calendar.example/work.ics" {
		t.Fatalf("client fetched %d with source %#v", client.fetched, client.source)
	}
	if len(repo.calendarBusy) != 1 || repo.calendarBusy[0].EventUID != "fetched-1" {
		t.Fatalf("calendar busy = %#v, want fetched event", repo.calendarBusy)
	}
	if !strings.Contains(recorder.Body.String(), `"source_name":"work"`) {
		t.Fatalf("body = %s, want source name", recorder.Body.String())
	}
}

func TestAdminCalendarSyncDoesNotFetchDisabledSource(t *testing.T) {
	repo := &recordingBookingRepository{}
	client := &recordingCalendarClient{data: []byte("BEGIN:VCALENDAR\nEND:VCALENDAR\n")}
	router := NewAdminCalendarHandlerWithClient(repo, client)
	put := httptest.NewRequest(http.MethodPut, "/admin/users/host_a/calendars/work", strings.NewReader(`{"url":"https://calendar.example/work.ics","enabled":false}`))
	addAdminSession(put, repo)
	router.ServeHTTP(httptest.NewRecorder(), put)

	body := strings.NewReader(`{
		"source_name":"work",
		"from":"2026-07-13T00:00:00Z",
		"until":"2026-07-14T00:00:00Z"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/admin/users/host_a/calendars/sync", body)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	if client.fetched != 0 {
		t.Fatalf("client fetched %d times, want 0", client.fetched)
	}
}

func TestAdminCalendarFailedSyncPersistsStatusAndRecentFailure(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := sqlite.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "host_a", Name: "work", URL: "https://calendar.example/work.ics", Enabled: true}); err != nil {
		t.Fatalf("SaveCalendarSource returned error: %v", err)
	}

	handler := NewAdminCalendarHandlerWithClient(repo, &recordingCalendarClient{err: errors.New("fetch calendar: timeout")})
	body := strings.NewReader(`{
		"source_name":"work",
		"from":"2026-07-13T00:00:00Z",
		"until":"2026-07-14T00:00:00Z"
	}`)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/admin/users/host_a/calendars/sync", body))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	sources, err := repo.ListCalendarSourcesForHost("host_a")
	if err != nil {
		t.Fatalf("ListCalendarSourcesForHost returned error: %v", err)
	}
	if len(sources) != 1 || sources[0].LastSyncAt.IsZero() || sources[0].LastSyncResult != "fetch calendar: timeout" || sources[0].ImportedBusy != 0 {
		t.Fatalf("sources = %#v, want persisted failed sync", sources)
	}

	page := buildAdminStatusPage(repo, RouterConfig{})
	if len(page.CalendarFailures) != 1 || page.CalendarFailures[0].HostUserUID != "host_a" || page.CalendarFailures[0].Name != "work" || page.CalendarFailures[0].Result != "fetch calendar: timeout" {
		t.Fatalf("calendar failures = %#v, want host_a work timeout", page.CalendarFailures)
	}
	if len(page.CalendarWarnings) != 1 || page.CalendarWarnings[0].Name != "work" {
		t.Fatalf("calendar warnings = %#v, want failed work warning", page.CalendarWarnings)
	}
}

type recordingCalendarClient struct {
	data    []byte
	err     error
	fetched int
	source  calendar.Source
}

func (c *recordingCalendarClient) FetchCalendar(_ context.Context, source calendar.Source) ([]byte, error) {
	c.fetched++
	c.source = source
	if c.err != nil {
		return nil, c.err
	}
	return c.data, nil
}
