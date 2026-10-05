package webui

import (
	"net/url"

	"gomeet/internal/calendar"
)

// CalDAVPanel is the workspace panel for writing bookings to a CalDAV calendar.
type CalDAVPanel struct {
	Connected     bool
	CalendarName  string
	CalendarHost  string
	Username      string
	ConnectedAt   string
	LastWrite     string
	Error         string
	Notice        string
	NoticeIsError bool
	Action        string
	Form          CalDAVForm
}

type CalDAVForm struct {
	ServerURL    string
	Username     string
	CalendarName string
	Open         bool
}

// InvitePanel controls calendar invites in the host's booking emails.
type InvitePanel struct {
	Enabled bool
	Action  string
	Notice  string
}

func BuildCalDAVPanel(pageSlug string, connection calendar.CalDAVConnection, connected bool, result string) CalDAVPanel {
	panel := CalDAVPanel{
		Connected: connected,
		Action:    "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/calendar/caldav",
	}
	switch result {
	case "connected":
		panel.Notice = "CalDAV calendar connected. New and changed bookings appear there within a minute."
	case "disconnected":
		panel.Notice = "CalDAV calendar disconnected. Events already written stay in that calendar."
	}
	if !connected {
		return panel
	}

	panel.CalendarName = connection.CalendarName
	if panel.CalendarName == "" {
		panel.CalendarName = "your calendar"
	}
	if parsed, err := url.Parse(connection.CalendarURL); err == nil {
		panel.CalendarHost = parsed.Host
	}
	panel.Username = connection.Username
	panel.ConnectedAt = formatGoogleTime(connection.ConnectedAt, "Unknown")
	panel.LastWrite = formatGoogleTime(connection.LastResultAt, "No bookings written yet")
	panel.Error = connection.LastError
	return panel
}

func BuildInvitePanel(pageSlug string, enabled bool, result string) InvitePanel {
	panel := InvitePanel{
		Enabled: enabled,
		Action:  "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/calendar/invites",
	}
	switch result {
	case "on":
		panel.Notice = "Calendar invites will be attached to your booking emails."
	case "off":
		panel.Notice = "Calendar invites are off."
	}
	return panel
}
