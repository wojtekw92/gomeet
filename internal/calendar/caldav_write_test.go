package calendar

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomeet/internal/calendarwrite"
)

const davHome = `<?xml version="1.0"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response><d:href>/calendars/u1/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
  <d:response><d:href>/calendars/u1/tasks/</d:href><d:propstat><d:prop><d:displayname>Tasks</d:displayname><d:resourcetype><d:collection/><c:calendar/></d:resourcetype><c:supported-calendar-component-set><c:comp name="VTODO"/></c:supported-calendar-component-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
  <d:response><d:href>/calendars/u1/work/</d:href><d:propstat><d:prop><d:displayname>Work</d:displayname><d:resourcetype><d:collection/><c:calendar/></d:resourcetype><c:supported-calendar-component-set><c:comp name="VEVENT"/></c:supported-calendar-component-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
  <d:response><d:href>/calendars/u1/personal/</d:href><d:propstat><d:prop><d:displayname>Personal</d:displayname><d:resourcetype><d:collection/><c:calendar/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
</d:multistatus>`

func newFakeCalDAVServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "host" || pass != "app-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != "PROPFIND" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		switch r.URL.Path {
		case "/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href><d:propstat><d:prop><d:current-user-principal><d:href>/principals/u1/</d:href></d:current-user-principal></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		case "/principals/u1/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/principals/u1/</d:href><d:propstat><d:prop><c:calendar-home-set><d:href>/calendars/u1/</d:href></c:calendar-home-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		case "/calendars/u1/":
			if r.Header.Get("Depth") != "1" {
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>/calendars/u1/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
				return
			}
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, davHome)
		case "/calendars/u1/personal/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/calendars/u1/personal/</d:href><d:propstat><d:prop><d:displayname>Personal</d:displayname><d:resourcetype><d:collection/><c:calendar/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func testCalDAVClient() CalDAVClient {
	return CalDAVClient{AllowHTTP: true, AllowPrivateHosts: true}
}

func TestCalDAVDiscoverFindsFirstEventCalendarFromServerRoot(t *testing.T) {
	server := newFakeCalDAVServer(t)
	defer server.Close()

	got, err := testCalDAVClient().Discover(context.Background(), server.URL+"/", "host", "app-pass", "")
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}

	if got.URL != server.URL+"/calendars/u1/work/" || got.Name != "Work" {
		t.Fatalf("calendar = %+v", got)
	}
}

func TestCalDAVDiscoverPicksCalendarByName(t *testing.T) {
	server := newFakeCalDAVServer(t)
	defer server.Close()

	got, err := testCalDAVClient().Discover(context.Background(), server.URL, "host", "app-pass", "personal")
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}

	if got.URL != server.URL+"/calendars/u1/personal/" || got.Name != "Personal" {
		t.Fatalf("calendar = %+v", got)
	}
}

func TestCalDAVDiscoverListsNamesWhenRequestedCalendarIsMissing(t *testing.T) {
	server := newFakeCalDAVServer(t)
	defer server.Close()

	_, err := testCalDAVClient().Discover(context.Background(), server.URL, "host", "app-pass", "Holidays")

	if err == nil || !strings.Contains(err.Error(), "Work, Personal") {
		t.Fatalf("err = %v, want available calendar names", err)
	}
}

func TestCalDAVDiscoverAcceptsDirectCalendarURL(t *testing.T) {
	server := newFakeCalDAVServer(t)
	defer server.Close()

	got, err := testCalDAVClient().Discover(context.Background(), server.URL+"/calendars/u1/personal/", "host", "app-pass", "")
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}

	if got.URL != server.URL+"/calendars/u1/personal/" {
		t.Fatalf("calendar = %+v", got)
	}
}

func TestCalDAVDiscoverExplainsRejectedCredentials(t *testing.T) {
	server := newFakeCalDAVServer(t)
	defer server.Close()

	_, err := testCalDAVClient().Discover(context.Background(), server.URL, "host", "wrong", "")

	if err == nil || !strings.Contains(err.Error(), "app password") {
		t.Fatalf("err = %v, want credential hint", err)
	}
}

func TestCalDAVDiscoverRejectsPrivateHostsByDefault(t *testing.T) {
	server := newFakeCalDAVServer(t)
	defer server.Close()

	_, err := CalDAVClient{AllowHTTP: true}.Discover(context.Background(), server.URL, "host", "app-pass", "")

	if err == nil {
		t.Fatalf("Discover must reject loopback addresses")
	}
}

func TestCalDAVPutEventStoresICSUnderEventID(t *testing.T) {
	var gotPath, gotType, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); r.Method != http.MethodPut || user != "host" || pass != "app-pass" {
			t.Fatalf("unexpected %s with auth %s/%s", r.Method, user, pass)
		}
		body, _ := io.ReadAll(r.Body)
		gotPath, gotType, gotBody = r.URL.Path, r.Header.Get("Content-Type"), string(body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	event := calendarwrite.NewEvent(calendarwrite.BookingWrite{
		BookingUID: "booking-1", EventName: "Intro call", CustomerName: "Ada", CustomerEmail: "ada@example.com",
		Start: time.Date(2026, 10, 6, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 10, 6, 9, 30, 0, 0, time.UTC),
	}, "")
	target := testCalDAVClient().Target(CalDAVConnection{CalendarURL: server.URL + "/calendars/u1/work", Username: "host", Password: "app-pass"})

	if err := target.PutEvent(context.Background(), event); err != nil {
		t.Fatalf("PutEvent: %v", err)
	}

	if gotPath != "/calendars/u1/work/"+event.ID+".ics" || !strings.HasPrefix(gotType, "text/calendar") || !strings.Contains(gotBody, "UID:"+event.ID) {
		t.Fatalf("path=%q type=%q body=%q", gotPath, gotType, gotBody)
	}
}

func TestCalDAVDeleteEventTreatsMissingEventAsDeleted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	target := testCalDAVClient().Target(CalDAVConnection{CalendarURL: server.URL + "/cal/", Username: "host", Password: "app-pass"})

	if err := target.DeleteEvent(context.Background(), "gomeetabc"); err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}
}

func TestCalDAVWriterWritesPendingBookingsAndRecordsResult(t *testing.T) {
	var puts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		puts++
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)
	repo := &fakeCalDAVWriterRepo{
		connections: []CalDAVConnection{{HostUserUID: "host-1", CalendarURL: server.URL + "/cal/", Username: "host", Password: "app-pass"}},
		writes: []calendarwrite.BookingWrite{{
			BookingUID: "booking-1", Status: "confirmed", EventName: "Intro", CustomerName: "Ada",
			Start: now.Add(24 * time.Hour), End: now.Add(25 * time.Hour),
		}},
	}
	writer := CalDAVWriter{Repo: repo, Client: testCalDAVClient()}

	err := writer.Run(context.Background(), now)

	if err == nil || puts != 1 || len(repo.failures) != 1 {
		t.Fatalf("err=%v puts=%d failures=%v", err, puts, repo.failures)
	}
	if !strings.Contains(repo.result["host-1"], "app password") {
		t.Fatalf("result = %q, want a readable permission error", repo.result["host-1"])
	}
}

type fakeCalDAVWriterRepo struct {
	connections []CalDAVConnection
	writes      []calendarwrite.BookingWrite
	failures    []calendarwrite.WriteFailure
	result      map[string]string
}

func (r *fakeCalDAVWriterRepo) ListCalDAVConnections() ([]CalDAVConnection, error) {
	return r.connections, nil
}

func (r *fakeCalDAVWriterRepo) SaveCalDAVConnectionResult(hostUserUID, errorText string, at time.Time) error {
	if r.result == nil {
		r.result = map[string]string{}
	}
	r.result[hostUserUID] = errorText
	return nil
}

func (r *fakeCalDAVWriterRepo) ListBookingWrites(provider, hostUserUID string, endsAfter, now time.Time) ([]calendarwrite.BookingWrite, error) {
	return r.writes, nil
}

func (r *fakeCalDAVWriterRepo) RecordWriteSuccess(provider string, success calendarwrite.WriteSuccess) error {
	return nil
}

func (r *fakeCalDAVWriterRepo) RecordWriteFailure(provider string, failure calendarwrite.WriteFailure) error {
	r.failures = append(r.failures, failure)
	return nil
}
