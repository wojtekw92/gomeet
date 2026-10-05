package webui

import (
	"testing"
	"time"

	"gomeet/internal/calendar"
)

func TestBuildCalDAVPanelForConnectedHost(t *testing.T) {
	connection := calendar.CalDAVConnection{
		CalendarURL:  "https://p42-caldav.icloud.com/123/calendars/work/",
		CalendarName: "Work",
		Username:     "host@icloud.com",
		ConnectedAt:  time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC),
	}

	panel := BuildCalDAVPanel("sales", connection, true, "connected")

	if !panel.Connected || panel.CalendarName != "Work" || panel.CalendarHost != "p42-caldav.icloud.com" || panel.Username != "host@icloud.com" {
		t.Fatalf("panel = %+v", panel)
	}
	if panel.LastWrite != "No bookings written yet" || panel.Notice == "" || panel.Action != "/app/pages/sales/workspace/calendar/caldav" {
		t.Fatalf("panel = %+v", panel)
	}
}

func TestBuildInvitePanel(t *testing.T) {
	panel := BuildInvitePanel("sales", true, "on")

	if !panel.Enabled || panel.Notice == "" || panel.Action != "/app/pages/sales/workspace/calendar/invites" {
		t.Fatalf("panel = %+v", panel)
	}
}
