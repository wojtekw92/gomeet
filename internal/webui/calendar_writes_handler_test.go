package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
)

type calendarWritesRepo struct {
	*fakeRepository
	caldav  map[string]calendar.CalDAVConnection
	invites map[string]bool
}

func newCalendarWritesRepo() *calendarWritesRepo {
	return &calendarWritesRepo{
		fakeRepository: &fakeRepository{events: []booking.EventConfig{validEventConfig()}},
		caldav:         map[string]calendar.CalDAVConnection{},
		invites:        map[string]bool{},
	}
}

func (r *calendarWritesRepo) LoadCalDAVConnection(hostUserUID string) (calendar.CalDAVConnection, bool, error) {
	connection, ok := r.caldav[hostUserUID]
	return connection, ok, nil
}

func (r *calendarWritesRepo) SaveCalDAVConnection(connection calendar.CalDAVConnection) error {
	r.caldav[connection.HostUserUID] = connection
	return nil
}

func (r *calendarWritesRepo) DeleteCalDAVConnection(hostUserUID string) error {
	delete(r.caldav, hostUserUID)
	return nil
}

func (r *calendarWritesRepo) BookingInviteEmails(userUID string) (bool, error) {
	return r.invites[userUID], nil
}

func (r *calendarWritesRepo) SetBookingInviteEmails(userUID string, enabled bool) error {
	r.invites[userUID] = enabled
	return nil
}

func postWorkspaceForm(handler http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "host_current"}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func fakeCalendarServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, _ := r.BasicAuth(); pass != "app-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/cal/work/</d:href><d:propstat><d:prop><d:displayname>Work</d:displayname><d:resourcetype><d:collection/><c:calendar/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
	}))
}

func TestWorkspaceConnectsCalDAVCalendarForSignedInHost(t *testing.T) {
	server := fakeCalendarServer()
	defer server.Close()
	repo := newCalendarWritesRepo()
	handler := newWorkspaceHandler(repo, fakeCalendarClient{}, calendar.CalDAVClient{AllowHTTP: true, AllowPrivateHosts: true}, nil, "", false)

	recorder := postWorkspaceForm(handler, "/app/pages/sales/workspace/calendar/caldav", url.Values{
		"action": {"connect"}, "server_url": {server.URL + "/cal/work/"}, "username": {"host"}, "password": {"app-pass"},
	})

	if recorder.Code != http.StatusSeeOther || recorder.Header().Get("Location") != "/app/pages/sales/workspace?caldav=connected#calendar-sync" {
		t.Fatalf("status = %d location = %q body %s", recorder.Code, recorder.Header().Get("Location"), recorder.Body.String())
	}
	saved := repo.caldav["host_current"]
	if saved.CalendarURL != server.URL+"/cal/work/" || saved.CalendarName != "Work" || saved.Password != "app-pass" {
		t.Fatalf("saved = %+v", saved)
	}
}

func TestWorkspaceShowsCalDAVErrorAndKeepsFormWithoutPassword(t *testing.T) {
	server := fakeCalendarServer()
	defer server.Close()
	repo := newCalendarWritesRepo()
	handler := newWorkspaceHandler(repo, fakeCalendarClient{}, calendar.CalDAVClient{AllowHTTP: true, AllowPrivateHosts: true}, nil, "", false)

	recorder := postWorkspaceForm(handler, "/app/pages/sales/workspace/calendar/caldav", url.Values{
		"action": {"connect"}, "server_url": {server.URL + "/cal/work/"}, "username": {"host"}, "password": {"wrong-pass"},
	})

	body := recorder.Body.String()
	if recorder.Code != http.StatusBadRequest || !strings.Contains(body, "app password") {
		t.Fatalf("status = %d body %s", recorder.Code, body)
	}
	if !strings.Contains(body, server.URL+"/cal/work/") || strings.Contains(body, "wrong-pass") {
		t.Fatalf("form must keep the URL and never echo the password")
	}
	if len(repo.caldav) != 0 {
		t.Fatalf("nothing should be saved on failure")
	}
}

func TestWorkspaceDisconnectsCalDAVCalendar(t *testing.T) {
	repo := newCalendarWritesRepo()
	repo.caldav["host_current"] = calendar.CalDAVConnection{HostUserUID: "host_current", CalendarURL: "https://caldav.example/cal/"}
	handler := newWorkspaceHandler(repo, fakeCalendarClient{}, calendar.CalDAVClient{}, nil, "", false)

	recorder := postWorkspaceForm(handler, "/app/pages/sales/workspace/calendar/caldav", url.Values{"action": {"disconnect"}})

	if recorder.Code != http.StatusSeeOther || len(repo.caldav) != 0 {
		t.Fatalf("status = %d caldav = %+v", recorder.Code, repo.caldav)
	}
}

func TestWorkspaceSavesInvitePreference(t *testing.T) {
	repo := newCalendarWritesRepo()
	handler := newWorkspaceHandler(repo, fakeCalendarClient{}, calendar.CalDAVClient{}, nil, "", false)

	recorder := postWorkspaceForm(handler, "/app/pages/sales/workspace/calendar/invites", url.Values{"enabled": {"on"}})

	if recorder.Code != http.StatusSeeOther || recorder.Header().Get("Location") != "/app/pages/sales/workspace?invites=on#calendar-sync" || !repo.invites["host_current"] {
		t.Fatalf("status = %d location = %q invites = %v", recorder.Code, recorder.Header().Get("Location"), repo.invites)
	}

	recorder = postWorkspaceForm(handler, "/app/pages/sales/workspace/calendar/invites", url.Values{})
	if repo.invites["host_current"] {
		t.Fatalf("unchecked box must turn invites off")
	}
}

func TestWorkspacePageShowsCalendarWritePanels(t *testing.T) {
	repo := newCalendarWritesRepo()
	repo.invites["host_current"] = true
	handler := newWorkspaceHandler(repo, fakeCalendarClient{}, calendar.CalDAVClient{}, nil, "", false)
	request := httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace", nil)
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "host_current"}))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	body := recorder.Body.String()
	for _, want := range []string{`id="caldav-calendar"`, "Connect CalDAV calendar", `id="booking-invites"`, `name="enabled" checked`} {
		if !strings.Contains(body, want) {
			t.Fatalf("workspace page missing %q", want)
		}
	}
}
