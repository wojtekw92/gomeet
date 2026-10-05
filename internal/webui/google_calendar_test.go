package webui

import (
	"testing"
	"time"

	"gomeet/internal/google"
)

func TestBuildGoogleCalendarForConnectedHost(t *testing.T) {
	connection := google.Connection{
		GoogleEmail: "host@example.com",
		ConnectedAt: time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC),
		LastError:   "Google Calendar access was revoked or expired. Reconnect Google Calendar.",
	}

	view := BuildGoogleCalendar("sales", connection, true, "connected")

	if !view.Connected || view.Email != "host@example.com" || view.ConnectedAt != "2026-10-05 09:00 UTC" {
		t.Fatalf("view = %+v", view)
	}
	if view.LastWrite != "No bookings written yet" || view.Error == "" || view.NoticeIsError {
		t.Fatalf("view = %+v", view)
	}
	if view.ConnectURL != "/app/google/connect?workspace=sales" {
		t.Fatalf("connect url = %q", view.ConnectURL)
	}
}

func TestBuildGoogleCalendarReportsDeniedAccess(t *testing.T) {
	view := BuildGoogleCalendar("sales", google.Connection{}, false, "denied")

	if view.Connected || !view.NoticeIsError || view.Notice == "" {
		t.Fatalf("view = %+v", view)
	}
}
