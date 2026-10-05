package webui

import (
	"time"

	"gomeet/internal/google"
)

// GoogleCalendar is the workspace panel for writing bookings to Google Calendar.
type GoogleCalendar struct {
	Enabled       bool
	Connected     bool
	Email         string
	ConnectedAt   string
	LastWrite     string
	Error         string
	Notice        string
	NoticeIsError bool
	ConnectURL    string
	DisconnectURL string
	PageSlug      string
}

func BuildGoogleCalendar(pageSlug string, connection google.Connection, connected bool, result string) GoogleCalendar {
	view := GoogleCalendar{
		Enabled:       true,
		Connected:     connected,
		PageSlug:      pageSlug,
		ConnectURL:    "/app/google/connect?workspace=" + pageSlug,
		DisconnectURL: "/app/google/disconnect",
	}
	switch result {
	case "connected":
		view.Notice = "Google Calendar connected. New and changed bookings appear there within a minute."
	case "disconnected":
		view.Notice = "Google Calendar disconnected. Events already written stay in Google Calendar."
	case "denied":
		view.Notice = "Google Calendar was not connected because access was not granted."
		view.NoticeIsError = true
	case "error":
		view.Notice = "Google Calendar could not be connected. Try again; if it keeps failing, check the server log."
		view.NoticeIsError = true
	}
	if !connected {
		return view
	}

	view.Email = connection.GoogleEmail
	if view.Email == "" {
		view.Email = "your Google account"
	}
	view.ConnectedAt = formatGoogleTime(connection.ConnectedAt, "Unknown")
	view.LastWrite = formatGoogleTime(connection.LastResultAt, "No bookings written yet")
	view.Error = connection.LastError
	return view
}

func formatGoogleTime(value time.Time, fallback string) string {
	if value.IsZero() {
		return fallback
	}
	return value.UTC().Format("2006-01-02 15:04") + " UTC"
}
