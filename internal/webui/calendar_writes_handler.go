package webui

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gomeet/internal/calendar"
)

// calendarWritesRepository stores where a host's bookings are written and
// whether their notification emails carry calendar invites.
type calendarWritesRepository interface {
	LoadCalDAVConnection(hostUserUID string) (calendar.CalDAVConnection, bool, error)
	SaveCalDAVConnection(calendar.CalDAVConnection) error
	DeleteCalDAVConnection(hostUserUID string) error
	BookingInviteEmails(userUID string) (bool, error)
	SetBookingInviteEmails(userUID string, enabled bool) error
}

func defaultCalDAVClient() calendar.CalDAVClient {
	return calendar.CalDAVClient{Client: &http.Client{Timeout: 15 * time.Second}}
}

func setWorkspaceCalendarWrites(repo Repository, workspace *Workspace, r *http.Request) {
	writes, ok := repo.(calendarWritesRepository)
	if !ok {
		return
	}
	hostUserUID := currentUserUID(r.Context())
	workspace.CalendarWrites = true

	connection, connected, err := writes.LoadCalDAVConnection(hostUserUID)
	workspace.CalDAV = BuildCalDAVPanel(workspace.PageSlug, connection, connected, r.URL.Query().Get("caldav"))
	if err != nil {
		workspace.CalDAV.Error = "Could not load the CalDAV connection."
	}

	enabled, err := writes.BookingInviteEmails(hostUserUID)
	if err != nil {
		log.Printf("load booking invite preference for %s: %v", hostUserUID, err)
	}
	workspace.Invites = BuildInvitePanel(workspace.PageSlug, enabled, r.URL.Query().Get("invites"))
}

func handleWorkspaceSaveCalDAV(w http.ResponseWriter, r *http.Request, repo Repository, client calendar.CalDAVClient, pageSlug, publicURL string, googleConfigured bool) {
	writes, ok := repo.(calendarWritesRepository)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	hostUserUID := currentUserUID(r.Context())
	if hostUserUID == "" {
		http.Error(w, "sign in to connect a calendar", http.StatusForbidden)
		return
	}

	if r.FormValue("action") == "disconnect" {
		if err := writes.DeleteCalDAVConnection(hostUserUID); err != nil {
			http.Error(w, "could not disconnect the CalDAV calendar", http.StatusInternalServerError)
			return
		}
		redirectToCalendars(w, r, pageSlug, "caldav=disconnected")
		return
	}

	form := CalDAVForm{
		ServerURL:    strings.TrimSpace(r.FormValue("server_url")),
		Username:     strings.TrimSpace(r.FormValue("username")),
		CalendarName: strings.TrimSpace(r.FormValue("calendar_name")),
		Open:         true,
	}
	password := r.FormValue("password")
	if form.ServerURL == "" || form.Username == "" || password == "" {
		renderCalDAVError(w, r, repo, pageSlug, publicURL, googleConfigured, form, "Server URL, username, and app password are required.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	found, err := client.Discover(ctx, form.ServerURL, form.Username, password, form.CalendarName)
	if err != nil {
		renderCalDAVError(w, r, repo, pageSlug, publicURL, googleConfigured, form, "Could not connect: "+err.Error()+".")
		return
	}
	err = writes.SaveCalDAVConnection(calendar.CalDAVConnection{
		HostUserUID:  hostUserUID,
		CalendarURL:  found.URL,
		CalendarName: found.Name,
		Username:     form.Username,
		Password:     password,
		ConnectedAt:  time.Now().UTC(),
	})
	if err != nil {
		renderCalDAVError(w, r, repo, pageSlug, publicURL, googleConfigured, form, "Could not save the CalDAV connection.")
		return
	}
	redirectToCalendars(w, r, pageSlug, "caldav=connected")
}

func handleWorkspaceSaveInvites(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug string) {
	writes, ok := repo.(calendarWritesRepository)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	hostUserUID := currentUserUID(r.Context())
	enabled := r.FormValue("enabled") != ""
	if err := writes.SetBookingInviteEmails(hostUserUID, enabled); err != nil {
		http.Error(w, "could not save the invite preference", http.StatusInternalServerError)
		return
	}
	result := "invites=off"
	if enabled {
		result = "invites=on"
	}
	redirectToCalendars(w, r, pageSlug, result)
}

func renderCalDAVError(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug, publicURL string, googleConfigured bool, form CalDAVForm, message string) {
	workspace, err := buildWorkspaceAfterAction(r, repo, pageSlug, currentUserUID(r.Context()), CalendarSync{}, publicURL, googleConfigured)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	workspace.CalDAV.Notice = message
	workspace.CalDAV.NoticeIsError = true
	workspace.CalDAV.Form = form
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	_ = WorkspacePage(workspace).Render(r.Context(), w)
}

func redirectToCalendars(w http.ResponseWriter, r *http.Request, pageSlug, result string) {
	http.Redirect(w, r, "/app/pages/"+url.PathEscape(pageSlug)+"/workspace?"+result+"#calendar-sync", http.StatusSeeOther)
}
