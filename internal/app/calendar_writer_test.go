package app

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/calendarwrite"
	"gomeet/internal/sqlite"
)

// TestCalDAVWriterFollowsBookingLifecycle checks the whole path with the real
// SQLite repository: a confirmed booking is written once, and cancelling it
// deletes the event on the next run.
func TestCalDAVWriterFollowsBookingLifecycle(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := sqlite.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)
	start := now.Add(24 * time.Hour)
	saved := booking.Booking{
		UID: "uid_caldav", ManageToken: "token_caldav", OrganizerEmail: "host@example.com",
		Status: booking.BookingStatusConfirmed, PaymentStatus: booking.PaymentStatusNone,
		CustomerName: "Ada Lovelace", CustomerEmail: "ada@example.com",
		Start: start, End: start.Add(30 * time.Minute), CreatedAt: now,
	}
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking: %v", err)
	}
	if err := repo.SaveCalDAVConnection(calendar.CalDAVConnection{
		HostUserUID: "system", CalendarURL: server.URL + "/cal/work/", Username: "host", Password: "app-pass", ConnectedAt: now,
	}); err != nil {
		t.Fatalf("SaveCalDAVConnection: %v", err)
	}
	writer := calendar.CalDAVWriter{Repo: repo, Client: calendar.CalDAVClient{AllowHTTP: true, AllowPrivateHosts: true}}
	eventPath := "/cal/work/" + calendarwrite.EventID("uid_caldav") + ".ics"

	for i := 0; i < 2; i++ {
		if err := writer.Run(context.Background(), now); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if err := repo.CancelBooking("uid_caldav", "token_caldav"); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}
	if err := writer.Run(context.Background(), now); err != nil {
		t.Fatalf("run after cancel: %v", err)
	}

	want := "PUT " + eventPath + ",DELETE " + eventPath
	if got := strings.Join(requests, ","); got != want {
		t.Fatalf("requests = %s, want %s", got, want)
	}
	connection, _, _ := repo.LoadCalDAVConnection("system")
	if connection.LastError != "" || connection.LastResultAt.IsZero() {
		t.Fatalf("connection result = %+v", connection)
	}
}
