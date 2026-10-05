package webui

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/email"
	"gomeet/internal/google"
	"gomeet/internal/links"
	"gomeet/internal/payment"
)

func NewHandler(repo Repository) http.Handler {
	return NewHandlerWithCalendarClient(repo, defaultWorkspaceCalendarClient())
}

func NewHandlerWithNotifier(repo Repository, notifier *email.Notifier, publicURL string) http.Handler {
	return newWorkspaceHandler(repo, defaultWorkspaceCalendarClient(), defaultCalDAVClient(), notifier, publicURL, false)
}

// NewHandlerWithGoogle also shows the Google Calendar connection panel when
// Google OAuth credentials are configured.
func NewHandlerWithGoogle(repo Repository, notifier *email.Notifier, publicURL string, googleConfigured bool) http.Handler {
	return newWorkspaceHandler(repo, defaultWorkspaceCalendarClient(), defaultCalDAVClient(), notifier, publicURL, googleConfigured)
}

type workspaceCalendarClient interface {
	FetchCalendar(ctx context.Context, source calendar.Source) ([]byte, error)
}

func NewHandlerWithCalendarClient(repo Repository, calendarClient workspaceCalendarClient) http.Handler {
	return newWorkspaceHandler(repo, calendarClient, defaultCalDAVClient(), nil, "", false)
}

func newWorkspaceHandler(repo Repository, calendarClient workspaceCalendarClient, caldavClient calendar.CalDAVClient, notifier *email.Notifier, publicURL string, googleConfigured bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageSlug, action, eventSlug, ok := workspacePath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		switch action {
		case "workspace", "preview":
			handleWorkspace(w, r, repo, pageSlug, action == "preview", publicURL, googleConfigured)
		case "save-calendar":
			handleWorkspaceSaveCalendar(w, r, repo, pageSlug, publicURL, googleConfigured)
		case "sync-calendar":
			handleWorkspaceSyncCalendar(w, r, repo, calendarClient, pageSlug, publicURL, googleConfigured)
		case "save-caldav":
			handleWorkspaceSaveCalDAV(w, r, repo, caldavClient, pageSlug, publicURL, googleConfigured)
		case "save-invites":
			handleWorkspaceSaveInvites(w, r, repo, pageSlug)
		case "booking-detail":
			handleWorkspaceBookingDetail(w, r, repo, pageSlug, eventSlug)
		case "cancel-booking":
			handleWorkspaceCancelBooking(w, r, repo, notifier, publicURL, pageSlug, eventSlug)
		case "confirm-payment":
			handleWorkspaceConfirmPayment(w, r, repo, notifier, publicURL, pageSlug, eventSlug)
		case "new-event":
			handleNewEventForm(w, r, pageSlug)
		case "create-event":
			handleSaveEventForm(w, r, repo, pageSlug, "")
		case "edit-event":
			handleEditEventForm(w, r, repo, pageSlug, eventSlug)
		case "update-event":
			handleSaveEventForm(w, r, repo, pageSlug, eventSlug)
		default:
			http.NotFound(w, r)
		}
	})
}

func defaultWorkspaceCalendarClient() calendar.SourceClient {
	client := &http.Client{Timeout: 10 * time.Second}
	return calendar.SourceClient{ICal: calendar.ICalFetcher{Client: client}}
}

func handleWorkspaceCancelBooking(w http.ResponseWriter, r *http.Request, repo Repository, notifier *email.Notifier, publicURL, pageSlug, uid string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	saved, err := repo.LoadBookingByUID(uid)
	if err != nil {
		writePublicError(w, err)
		return
	}
	if saved.PageSlug != pageSlug {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		page, err := BuildBookingDetail(repo, pageSlug, uid)
		if err != nil {
			writePublicError(w, err)
			return
		}
		if !page.CanCancel {
			http.Redirect(w, r, page.BackURL, http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		page.Nav = appNavForRequest(r.Context(), pageSlug)
		_ = WorkspaceCancelBookingPage(page).Render(r.Context(), w)
		return
	}
	actorUID, actorEmail := currentUser(r.Context())
	if err := repo.ForceCancelBooking(uid, actorUID, actorEmail); err != nil {
		writePublicError(w, err)
		return
	}
	if notifier != nil {
		if cancelled, err := repo.LoadBookingByUID(uid); err == nil {
			sendWorkspaceCancellationNotifications(r.Context(), repo, notifier, cancelled, publicURL)
		}
	}

	http.Redirect(w, r, "/app/pages/"+url.PathEscape(pageSlug)+"/workspace/bookings/"+url.PathEscape(uid), http.StatusSeeOther)
}

func handleWorkspaceConfirmPayment(w http.ResponseWriter, r *http.Request, repo Repository, notifier *email.Notifier, publicURL, pageSlug, uid string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	if _, err := repo.ExpirePendingPaidBookings(time.Now().UTC()); err != nil {
		writePublicError(w, err)
		return
	}
	saved, err := repo.LoadBookingByUID(uid)
	if err != nil {
		writePublicError(w, err)
		return
	}
	if saved.PageSlug != pageSlug {
		http.NotFound(w, r)
		return
	}
	if saved.Status != booking.BookingStatusPending || saved.PaymentStatus != booking.PaymentStatusPending || strings.TrimSpace(saved.PaymentProviderID) == "" {
		if saved.Status == booking.BookingStatusExpired {
			http.Error(w, "booking payment hold expired", http.StatusBadRequest)
			return
		}
		http.Error(w, "booking cannot be confirmed manually", http.StatusBadRequest)
		return
	}
	actorUID, actorEmail := currentUser(r.Context())
	confirmed, err := repo.ConfirmPaidBooking(saved.PaymentProviderID, time.Now().UTC(), actorUID, actorEmail)
	if err != nil {
		writePublicError(w, err)
		return
	}
	if notifier != nil {
		config, err := repo.LoadEventConfigByPageSlug(confirmed.PageSlug, confirmed.EventSlug)
		if err == nil {
			notifier.SendBookingConfirmation(r.Context(), config, confirmed, links.BookingManageURL(publicURL, confirmed.UID, confirmed.ManageToken))
			sendHostWorkspaceNotification(r.Context(), repo, notifier, confirmed, publicURL, notifier.SendHostPaymentConfirmed)
		}
	}

	http.Redirect(w, r, "/app/pages/"+url.PathEscape(pageSlug)+"/workspace/bookings/"+url.PathEscape(uid), http.StatusSeeOther)
}

func handleWorkspaceBookingDetail(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug, uid string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	if _, err := repo.ExpirePendingPaidBookings(time.Now().UTC()); err != nil {
		writePublicError(w, err)
		return
	}
	page, err := BuildBookingDetail(repo, pageSlug, uid)
	if err != nil {
		writePublicError(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page.Nav = appNavForRequest(r.Context(), pageSlug)
	_ = WorkspaceBookingDetailPage(page).Render(r.Context(), w)
}

func handleWorkspace(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug string, partial bool, publicURL string, googleConfigured bool) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	date := time.Now().UTC().AddDate(0, 0, 1)
	if dateText := r.URL.Query().Get("date"); dateText != "" {
		parsed, err := time.Parse("2006-01-02", dateText)
		if err != nil {
			http.Error(w, "invalid date", http.StatusBadRequest)
			return
		}
		date = parsed
	}

	now := time.Now().UTC()
	if _, err := repo.ExpirePendingPaidBookings(now); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	workspace, err := BuildWorkspaceForHostView(repo, pageSlug, date, now, currentUserUID(r.Context()), CalendarSync{}, r.URL.Query().Get("meetings"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if user, ok := auth.CurrentUserFromContext(r.Context()); ok {
		workspace.CanManageAdmin = user.IsAdmin
	}
	setWorkspaceNavigation(repo, &workspace, r.Context())
	setWorkspaceGoogleCalendar(repo, &workspace, r, googleConfigured)
	setWorkspaceCalendarWrites(repo, &workspace, r)
	setWorkspacePublicURLs(&workspace, r, publicURL)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if partial {
		_ = PreviewPartial(workspace.Preview).Render(r.Context(), w)
		return
	}

	_ = WorkspacePage(workspace).Render(r.Context(), w)
}

func handleWorkspaceSaveCalendar(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug, publicURL string, googleConfigured bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}

	hostUserUID := currentWorkspaceHostUserUID(r, repo, pageSlug)
	sourceName := strings.TrimSpace(r.FormValue("source_name"))
	if sourceName == "" {
		sourceName = defaultWorkspaceCalendarSourceName
	}
	calendarURL := strings.TrimSpace(r.FormValue("calendar_url"))
	enabled := r.FormValue("enabled") != ""
	remove := r.FormValue("action") == "remove"
	result := CalendarSync{}
	if sourceName == "" {
		result.Error = "Calendar source name is required."
	} else if remove {
		if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: hostUserUID, Name: sourceName, URL: "", Enabled: false}); err != nil {
			result.Error = "Could not remove calendar source."
		} else {
			result.Message = "Calendar source removed."
		}
	} else if enabled || calendarURL != "" {
		if err := validateCalendarURL(calendarURL); err != nil {
			result.Error = err.Error()
		} else if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: hostUserUID, Name: sourceName, URL: calendarURL, Enabled: enabled}); err != nil {
			result.Error = "Could not save calendar source."
		} else {
			result.Message = "Calendar source saved."
		}
	} else if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: hostUserUID, Name: sourceName, URL: "", Enabled: false}); err != nil {
		result.Error = "Could not save calendar source."
	} else {
		result.Message = "Calendar sync disabled."
	}

	renderWorkspaceWithCalendarResult(w, r, repo, pageSlug, hostUserUID, result, publicURL, googleConfigured)
}

func handleWorkspaceSyncCalendar(w http.ResponseWriter, r *http.Request, repo Repository, client workspaceCalendarClient, pageSlug, publicURL string, googleConfigured bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	hostUserUID := currentWorkspaceHostUserUID(r, repo, pageSlug)
	result := CalendarSync{}
	allSources := r.FormValue("sync") == "all"
	sourceName := strings.TrimSpace(r.FormValue("source_name"))
	if sourceName == "" && !allSources {
		sourceName = defaultWorkspaceCalendarSourceName
	}
	sources, err := workspaceCalendarSources(repo, hostUserUID, sourceName, allSources)
	if err != nil {
		result.Error = err.Error()
	} else {
		imported := 0
		for _, source := range sources {
			count, syncErr := syncWorkspaceCalendarSource(r.Context(), repo, client, source)
			if syncErr != nil {
				result.Error = syncErr.Error()
				break
			}
			imported += count
		}
		if result.Error == "" {
			if len(sources) == 1 {
				result.Message = fmt.Sprintf("Calendar synced. Imported %d busy windows.", imported)
			} else {
				result.Message = fmt.Sprintf("Calendar synced. Imported %d busy windows from %d sources.", imported, len(sources))
			}
		}
	}

	renderWorkspaceWithCalendarResult(w, r, repo, pageSlug, hostUserUID, result, publicURL, googleConfigured)
}

func renderWorkspaceWithCalendarResult(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug, hostUserUID string, result CalendarSync, publicURL string, googleConfigured bool) {
	workspace, err := buildWorkspaceAfterAction(r, repo, pageSlug, hostUserUID, result, publicURL, googleConfigured)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if result.Error != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	_ = WorkspacePage(workspace).Render(r.Context(), w)
}

// buildWorkspaceAfterAction builds the full workspace page shown after a form
// post that has to render a result instead of redirecting.
func buildWorkspaceAfterAction(r *http.Request, repo Repository, pageSlug, hostUserUID string, result CalendarSync, publicURL string, googleConfigured bool) (Workspace, error) {
	now := time.Now().UTC()
	workspace, err := BuildWorkspaceForHostView(repo, pageSlug, now.AddDate(0, 0, 1), now, hostUserUID, result, r.URL.Query().Get("meetings"))
	if err != nil {
		return Workspace{}, err
	}
	if user, ok := auth.CurrentUserFromContext(r.Context()); ok {
		workspace.CanManageAdmin = user.IsAdmin
	}
	setWorkspaceNavigation(repo, &workspace, r.Context())
	setWorkspaceGoogleCalendar(repo, &workspace, r, googleConfigured)
	setWorkspaceCalendarWrites(repo, &workspace, r)
	setWorkspacePublicURLs(&workspace, r, publicURL)
	return workspace, nil
}

type googleConnectionLoader interface {
	LoadGoogleConnection(hostUserUID string) (google.Connection, bool, error)
}

func setWorkspaceGoogleCalendar(repo Repository, workspace *Workspace, r *http.Request, configured bool) {
	loader, ok := repo.(googleConnectionLoader)
	if !configured || !ok {
		return
	}
	connection, found, err := loader.LoadGoogleConnection(currentUserUID(r.Context()))
	workspace.Google = BuildGoogleCalendar(workspace.PageSlug, connection, found, r.URL.Query().Get("google"))
	if err != nil {
		workspace.Google.Error = "Could not load the Google Calendar connection."
	}
}

func setWorkspacePublicURLs(workspace *Workspace, r *http.Request, configuredURL string) {
	baseURL := strings.TrimRight(strings.TrimSpace(configuredURL), "/")
	if baseURL == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		baseURL = scheme + "://" + r.Host
	}
	for i := range workspace.Events {
		workspace.Events[i].PublicURL = baseURL + workspace.Events[i].BookingPath
	}
}

func setWorkspaceNavigation(repo Repository, workspace *Workspace, ctx context.Context) {
	workspace.WorkspaceName = humanizeSlug(workspace.PageSlug)
	workspace.WorkspaceOptions = []WorkspaceOption{{
		Slug:    workspace.PageSlug,
		Name:    workspace.WorkspaceName,
		URL:     "/app/pages/" + url.PathEscape(workspace.PageSlug) + "/workspace",
		Current: true,
	}}

	lister, ok := repo.(pageLister)
	if !ok {
		return
	}
	pages, err := lister.ListPagesWithMembers()
	if err != nil {
		return
	}
	currentUser, hasCurrentUser := auth.CurrentUserFromContext(ctx)
	options := make([]WorkspaceOption, 0, len(pages))
	for _, page := range pages {
		if page.Slug != workspace.PageSlug && !workspacePageVisible(page, currentUser, hasCurrentUser) {
			continue
		}
		name := fallbackString(strings.TrimSpace(page.Name), humanizeSlug(page.Slug))
		current := page.Slug == workspace.PageSlug
		if current {
			workspace.WorkspaceName = name
		}
		options = append(options, WorkspaceOption{
			Slug:    page.Slug,
			Name:    name,
			URL:     "/app/pages/" + url.PathEscape(page.Slug) + "/workspace",
			Current: current,
		})
	}
	if !workspaceOptionExists(options, workspace.PageSlug) {
		options = append(options, workspace.WorkspaceOptions[0])
	}
	sort.SliceStable(options, func(i, j int) bool {
		return strings.ToLower(options[i].Name) < strings.ToLower(options[j].Name)
	})
	workspace.WorkspaceOptions = options
}

func workspacePageVisible(page auth.ManagedPage, user auth.CurrentUser, hasCurrentUser bool) bool {
	if !hasCurrentUser {
		return false
	}
	if user.IsAdmin {
		return true
	}
	return managedPageHasUser(page, user.UID)
}

func managedPageHasUser(page auth.ManagedPage, userUID string) bool {
	for _, member := range page.Members {
		if member.UserUID == userUID {
			return true
		}
	}
	return false
}

func workspaceOptionExists(options []WorkspaceOption, pageSlug string) bool {
	for _, option := range options {
		if option.Slug == pageSlug {
			return true
		}
	}
	return false
}

func handleNewEventForm(w http.ResponseWriter, r *http.Request, pageSlug string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	page := NewEventFormPage(pageSlug, booking.EventConfig{PageSlug: pageSlug, HostUserUID: currentUserUID(r.Context())}, "/app/pages/"+url.PathEscape(pageSlug)+"/workspace/events")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page.Nav = appNavForRequest(r.Context(), pageSlug)
	_ = EventConfigFormPage(page).Render(r.Context(), w)
}

func handleEditEventForm(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug, eventSlug string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	config, err := repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	if err != nil {
		writePublicError(w, err)
		return
	}
	page := NewEventFormPage(pageSlug, config, "/app/pages/"+url.PathEscape(pageSlug)+"/workspace/events/"+url.PathEscape(eventSlug))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page.Nav = appNavForRequest(r.Context(), pageSlug)
	_ = EventConfigFormPage(page).Render(r.Context(), w)
}

func handleSaveEventForm(w http.ResponseWriter, r *http.Request, repo Repository, pageSlug, eventSlug string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}

	existing := booking.EventConfig{}
	if eventSlug != "" {
		var loadErr error
		existing, loadErr = repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
		if loadErr != nil {
			writePublicError(w, loadErr)
			return
		}
	}
	config, form, err := parseEventForm(r, pageSlug, eventSlug, existing)
	if err == nil {
		_, err = config.SlotRequest(time.Now().UTC(), time.Now().UTC())
	}
	if err == nil && eventSlug == "" {
		err = repo.CreateEventConfig(config)
	} else if err == nil {
		err = repo.SaveEventConfig(config)
	}
	if err != nil {
		action := "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/events"
		if eventSlug != "" {
			action += "/" + url.PathEscape(eventSlug)
		}
		form.AvailabilityDays = availabilityDays(form.Availability)
		page := EventFormPage{PageSlug: pageSlug, Title: "New event", Action: action, Form: form, Error: err.Error(), TimezoneOptions: commonTimezones(form.Timezone)}
		if eventSlug != "" {
			page.Title = "Edit event"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		status := http.StatusBadRequest
		if eventSlug == "" && strings.Contains(err.Error(), "already exists") {
			status = http.StatusConflict
		}
		w.WriteHeader(status)
		page.Nav = appNavForRequest(r.Context(), pageSlug)
		_ = EventConfigFormPage(page).Render(r.Context(), w)
		return
	}

	http.Redirect(w, r, "/app/pages/"+url.PathEscape(pageSlug)+"/workspace", http.StatusSeeOther)
}

type CheckoutProvider interface {
	CreateCheckout() (payment.Checkout, error)
}

func NewPublicBookingHandler(repo PublicRepository, provider CheckoutProvider) http.Handler {
	return NewPublicBookingHandlerWithNotifier(repo, provider, nil)
}

type PublicBookingConfig struct {
	PublicURL string
}

func NewPublicBookingHandlerWithNotifier(repo PublicRepository, provider CheckoutProvider, notifier *email.Notifier) http.Handler {
	return NewPublicBookingHandlerWithConfig(repo, provider, notifier, PublicBookingConfig{})
}

func NewPublicBookingHandlerWithConfig(repo PublicRepository, provider CheckoutProvider, notifier *email.Notifier, config PublicBookingConfig) http.Handler {
	if provider == nil {
		provider = payment.NewManualProvider()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if uid, ok := bookingSuccessPath(r.URL.Path); ok {
			handleBookingSuccess(w, r, repo, uid)
			return
		}

		pageSlug, eventSlug, action, ok := publicBookingPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		switch action {
		case "page":
			handleBookingPage(w, r, repo, pageSlug, eventSlug)
		case "calendar-month":
			handleBookingCalendar(w, r, repo, pageSlug, eventSlug, "month")
		case "calendar-week":
			handleBookingCalendar(w, r, repo, pageSlug, eventSlug, "week")
		case "booking-slots":
			handleBookingSlots(w, r, repo, pageSlug, eventSlug)
		case "book":
			handleBookingForm(w, r, repo, provider, notifier, config.PublicURL, pageSlug, eventSlug)
		default:
			http.NotFound(w, r)
		}
	})
}

func handleBookingPage(w http.ResponseWriter, r *http.Request, repo PublicRepository, pageSlug, eventSlug string) {
	setNoStore(w)
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	config, err := repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	if err != nil {
		writePublicErrorPage(w, r, err)
		return
	}
	now := time.Now().UTC()
	date, err := bookingDate(r, now.AddDate(0, 0, 1), config.Timezone)
	if err != nil {
		http.Error(w, "invalid date", http.StatusBadRequest)
		return
	}
	page, err := BuildBookingPage(repo, pageSlug, eventSlug, date, strings.TrimSpace(r.URL.Query().Get("view")), now)
	if err != nil {
		writePublicError(w, err)
		return
	}
	if r.URL.Query().Get("date") == "" && len(page.SlotSelector.Slots) == 0 {
		loc, locationErr := time.LoadLocation(config.Timezone)
		if locationErr == nil {
			for _, day := range page.Calendar.Month.Days {
				if !day.Available {
					continue
				}
				availableDate, parseErr := time.ParseInLocation("2006-01-02", day.Date, loc)
				if parseErr == nil && !availableDate.Before(date) {
					page, err = BuildBookingPage(repo, pageSlug, eventSlug, availableDate, "month", now)
					if err != nil {
						writePublicError(w, err)
						return
					}
					break
				}
			}
		}
	}
	page.Calendar.CustomerName = strings.TrimSpace(r.URL.Query().Get("name"))
	page.Calendar.CustomerEmail = strings.TrimSpace(r.URL.Query().Get("email"))
	page.Calendar.CustomerPhone = strings.TrimSpace(r.URL.Query().Get("phone"))
	if answer := strings.TrimSpace(r.URL.Query().Get("a1")); answer != "" {
		page.Calendar.CustomerNotes = answer
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = PublicBookingPage(page).Render(r.Context(), w)
}

func handleBookingCalendar(w http.ResponseWriter, r *http.Request, repo PublicRepository, pageSlug, eventSlug, view string) {
	setNoStore(w)
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	config, err := repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	if err != nil {
		writePublicError(w, err)
		return
	}
	date, err := bookingDate(r, time.Now().UTC().AddDate(0, 0, 1), config.Timezone)
	if err != nil {
		http.Error(w, "invalid date", http.StatusBadRequest)
		return
	}
	calendar, err := BuildBookingCalendar(repo, config, date, view, time.Now().UTC())
	if err != nil {
		calendar = BookingCalendar{View: view, Day: SlotSelector{Date: date.Format("2006-01-02"), DateLabel: date.Format("Mon, 2 Jan"), Timezone: config.Timezone, Error: err.Error()}}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = BookingCalendarPartial(calendar).Render(r.Context(), w)
}

func handleBookingSlots(w http.ResponseWriter, r *http.Request, repo PublicRepository, pageSlug, eventSlug string) {
	setNoStore(w)
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	config, err := repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	if err != nil {
		writePublicError(w, err)
		return
	}
	date, err := bookingDate(r, time.Time{}, config.Timezone)
	if err != nil {
		http.Error(w, "invalid date", http.StatusBadRequest)
		return
	}
	selector, err := BuildSlotSelector(repo, config, date, time.Now().UTC())
	if err != nil {
		selector = SlotSelector{Date: date.Format("2006-01-02"), DateLabel: date.Format("Mon, 2 Jan"), Timezone: config.Timezone, Error: err.Error()}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = BookingSlotsPartial(selector).Render(r.Context(), w)
}

func handleBookingForm(w http.ResponseWriter, r *http.Request, repo PublicRepository, provider CheckoutProvider, notifier *email.Notifier, publicURL, pageSlug, eventSlug string) {
	setNoStore(w)
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		renderBookingFormError(w, r, repo, pageSlug, eventSlug, time.Time{}, "We could not read the form. Please check your details and try again.", http.StatusBadRequest)
		return
	}

	startAt, err := time.Parse(time.RFC3339, strings.TrimSpace(r.FormValue("start_at")))
	if err != nil {
		renderBookingFormError(w, r, repo, pageSlug, eventSlug, time.Time{}, "Choose an available time and try again.", http.StatusBadRequest)
		return
	}
	config, err := repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	if err != nil {
		writePublicError(w, err)
		return
	}
	slotRequest, err := config.SlotRequest(startAt, time.Now().UTC())
	if err != nil {
		renderBookingFormError(w, r, repo, pageSlug, eventSlug, startAt, friendlyBookingFormError(err), http.StatusBadRequest)
		return
	}

	var checkout payment.Checkout
	if config.Paid {
		checkout, err = provider.CreateCheckout()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	saved, err := booking.CreateBooking(booking.CreateBookingRequest{
		Slot: booking.BookingSlotRequest{
			Slots:   slotRequest,
			StartAt: startAt,
		},
		PageSlug:          config.PageSlug,
		HostUserUID:       config.HostUserUID,
		OrganizerEmail:    config.OrganizerEmail,
		EventSlug:         config.Slug,
		Paid:              config.Paid,
		PaymentTTL:        config.PaymentTTL,
		PaymentProviderID: checkout.ProviderID,
		CustomerName:      r.FormValue("customer_name"),
		CustomerEmail:     r.FormValue("customer_email"),
		CustomerPhone:     r.FormValue("customer_phone"),
		CustomerNotes:     r.FormValue("customer_notes"),
		GuestEmails:       parseGuestEmails(r.Form["guest_email"]),
		Repository:        repo,
	})
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "booking overlaps existing booking") {
			status = http.StatusConflict
		}
		renderBookingFormError(w, r, repo, pageSlug, eventSlug, startAt, friendlyBookingFormError(err), status)
		return
	}
	if notifier != nil {
		manageURL := links.BookingManageURL(publicURL, saved.UID, saved.ManageToken)
		if saved.Status == booking.BookingStatusPending && saved.PaymentStatus == booking.PaymentStatusPending {
			notifier.SendBookingPendingPayment(r.Context(), config, saved, manageURL)
			sendHostWorkspaceNotification(r.Context(), repo, notifier, saved, publicURL, notifier.SendHostPaidHold)
		} else if saved.Status == booking.BookingStatusConfirmed {
			notifier.SendBookingConfirmation(r.Context(), config, saved, manageURL)
			sendHostWorkspaceNotification(r.Context(), repo, notifier, saved, publicURL, notifier.SendHostBookingConfirmed)
		}
	}

	location := "/bookings/" + url.PathEscape(saved.UID) + "/success?token=" + url.QueryEscape(saved.ManageToken)
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func renderBookingFormError(w http.ResponseWriter, r *http.Request, repo PublicRepository, pageSlug, eventSlug string, selected time.Time, message string, status int) {
	date := selected
	if date.IsZero() {
		date = time.Now().UTC().AddDate(0, 0, 1)
	}
	page, err := BuildBookingPage(repo, pageSlug, eventSlug, date, strings.TrimSpace(r.URL.Query().Get("view")), time.Now().UTC())
	if err != nil {
		writePublicError(w, err)
		return
	}
	if page.Calendar.CustomerNotes == "" {
		page.Calendar.CustomerNotes = page.InviteeDefault
	}
	page.Calendar.Error = message
	page.Calendar.CustomerName = r.FormValue("customer_name")
	page.Calendar.CustomerEmail = r.FormValue("customer_email")
	page.Calendar.CustomerPhone = r.FormValue("customer_phone")
	if _, ok := r.Form["customer_notes"]; ok {
		page.Calendar.CustomerNotes = r.FormValue("customer_notes")
	}
	page.Calendar.GuestEmails = parseGuestEmails(r.Form["guest_email"])

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = PublicBookingPage(page).Render(r.Context(), w)
}

func parseGuestEmails(values []string) []string {
	guests := make([]string, 0, len(values))
	for _, value := range values {
		if email := strings.TrimSpace(value); email != "" {
			guests = append(guests, email)
		}
	}
	return guests
}

func sendHostWorkspaceNotification(ctx context.Context, repo Repository, notifier *email.Notifier, b booking.Booking, publicURL string, send func(context.Context, booking.EventConfig, booking.Booking, string, string)) {
	config, err := repo.LoadEventConfigByPageSlug(b.PageSlug, b.EventSlug)
	if err != nil {
		return
	}
	hostEmail, err := repo.LoadUserEmailByUID(config.HostUserUID)
	if err != nil {
		return
	}
	send(ctx, config, b, hostEmail, links.WorkspaceBookingURL(publicURL, b.PageSlug, b.UID))
}

func sendWorkspaceCancellationNotifications(ctx context.Context, repo Repository, notifier *email.Notifier, b booking.Booking, publicURL string) {
	config, err := repo.LoadEventConfigByPageSlug(b.PageSlug, b.EventSlug)
	if err != nil {
		return
	}
	notifier.SendBookingCancellation(ctx, config, b, links.BookingManageURL(publicURL, b.UID, b.ManageToken))
	hostEmail, err := repo.LoadUserEmailByUID(config.HostUserUID)
	if err != nil {
		return
	}
	notifier.SendHostBookingCancellation(ctx, config, b, hostEmail, links.WorkspaceBookingURL(publicURL, b.PageSlug, b.UID))
}

func handleBookingSuccess(w http.ResponseWriter, r *http.Request, repo PublicRepository, uid string) {
	setNoStore(w)
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	if _, err := repo.ExpirePendingPaidBookings(time.Now().UTC()); err != nil {
		writePublicError(w, err)
		return
	}
	saved, err := repo.LoadBookingByUIDAndManageToken(uid, strings.TrimSpace(r.URL.Query().Get("token")))
	if err != nil {
		writePublicError(w, err)
		return
	}

	config, _ := repo.LoadEventConfigByPageSlug(saved.PageSlug, saved.EventSlug)
	success := NewBookingSuccess(saved, config)
	success.ApplyPublicContext(saved, config, publicPageDisplayName(repo, saved.PageSlug), publicHostEmail(repo, config.HostUserUID))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = BookingSuccessPage(success).Render(r.Context(), w)
}

func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

func workspacePath(path string) (pageSlug, action, eventSlug string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" {
		return parts[2], "workspace", "", true
	}
	if len(parts) == 6 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "bookings" && parts[5] != "" {
		return parts[2], "booking-detail", parts[5], true
	}
	if len(parts) == 7 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "bookings" && parts[5] != "" && parts[6] == "cancel" {
		return parts[2], "cancel-booking", parts[5], true
	}
	if len(parts) == 7 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "bookings" && parts[5] != "" && parts[6] == "confirm-payment" {
		return parts[2], "confirm-payment", parts[5], true
	}
	if len(parts) == 5 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "preview" {
		return parts[2], "preview", "", true
	}
	if len(parts) == 5 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "calendar" {
		return parts[2], "save-calendar", "", true
	}
	if len(parts) == 6 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "calendar" && parts[5] == "sync" {
		return parts[2], "sync-calendar", "", true
	}
	if len(parts) == 6 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "calendar" && parts[5] == "caldav" {
		return parts[2], "save-caldav", "", true
	}
	if len(parts) == 6 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "calendar" && parts[5] == "invites" {
		return parts[2], "save-invites", "", true
	}
	if len(parts) == 6 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "events" && parts[5] == "new" {
		return parts[2], "new-event", "", true
	}
	if len(parts) == 5 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "events" {
		return parts[2], "create-event", "", true
	}
	if len(parts) == 7 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "events" && parts[5] != "" && parts[6] == "edit" {
		return parts[2], "edit-event", parts[5], true
	}
	if len(parts) == 6 && parts[0] == "app" && parts[1] == "pages" && parts[2] != "" && parts[3] == "workspace" && parts[4] == "events" && parts[5] != "" {
		return parts[2], "update-event", parts[5], true
	}

	return "", "", "", false
}

func parseEventForm(r *http.Request, pageSlug, eventSlug string, existing booking.EventConfig) (booking.EventConfig, EventForm, error) {
	form := EventForm{
		Slug:                eventSlug,
		HostUserUID:         strings.TrimSpace(existing.HostUserUID),
		Name:                strings.TrimSpace(r.FormValue("name")),
		Description:         strings.TrimSpace(r.FormValue("description")),
		Location:            strings.TrimSpace(r.FormValue("location")),
		InviteeQuestion:     strings.TrimSpace(r.FormValue("invitee_question")),
		InviteeDefault:      strings.TrimSpace(r.FormValue("invitee_question_default")),
		Timezone:            strings.TrimSpace(r.FormValue("timezone")),
		DurationMinutes:     strings.TrimSpace(r.FormValue("duration_minutes")),
		SlotIntervalMinutes: strings.TrimSpace(r.FormValue("slot_interval_minutes")),
		BufferBeforeMinutes: strings.TrimSpace(r.FormValue("buffer_before_minutes")),
		BufferAfterMinutes:  strings.TrimSpace(r.FormValue("buffer_after_minutes")),
		MinNoticeMinutes:    strings.TrimSpace(r.FormValue("min_notice_minutes")),
		MaxFutureMinutes:    strings.TrimSpace(r.FormValue("max_future_minutes")),
		MaxFutureDays:       strings.TrimSpace(r.FormValue("max_future_days")),
		Paid:                r.FormValue("paid") != "",
		PriceCents:          strings.TrimSpace(r.FormValue("price_cents")),
		Currency:            strings.TrimSpace(r.FormValue("currency")),
		PaymentTTLMinutes:   strings.TrimSpace(r.FormValue("payment_ttl_minutes")),
		PaymentInstructions: strings.TrimSpace(r.FormValue("payment_instructions")),
	}
	if form.Slug == "" {
		form.Slug = slugFromName(form.Name)
	}
	if form.HostUserUID == "" {
		form.HostUserUID = currentUserUID(r.Context())
	}
	if form.HostUserUID == "" {
		form.HostUserUID = strings.TrimSpace(r.FormValue("host_user_uid"))
	}
	if form.HostUserUID == "" {
		form.HostUserUID = "system"
	}
	if form.MaxFutureDays != "" {
		days, err := strconv.ParseFloat(form.MaxFutureDays, 64)
		maxDays := booking.MaxBookingHorizon.Hours() / 24
		if err != nil || days <= 0 || days > maxDays || math.IsNaN(days) || math.IsInf(days, 0) {
			return booking.EventConfig{}, form, fmt.Errorf("booking window days must be greater than zero and no more than 365")
		}
		form.MaxFutureMinutes = strconv.Itoa(int(math.Round(days * 24 * 60)))
	}

	weekdays := r.Form["availability_weekday"]
	starts := r.Form["availability_start"]
	ends := r.Form["availability_end"]
	enabledWeekdays := make(map[string]bool)
	enabledWeekdaysProvided := r.FormValue("availability_enabled_present") != ""
	for _, weekday := range r.Form["availability_enabled"] {
		enabledWeekdays[strings.TrimSpace(weekday)] = true
	}
	availability := make([]booking.AvailabilityRule, 0, len(weekdays))
	for i := range weekdays {
		row := AvailabilityFormRow{Weekday: strings.TrimSpace(weekdays[i])}
		if i < len(starts) {
			row.Start = strings.TrimSpace(starts[i])
		}
		if i < len(ends) {
			row.End = strings.TrimSpace(ends[i])
		}
		if enabledWeekdaysProvided && !enabledWeekdays[row.Weekday] {
			row.Start = ""
			row.End = ""
		}
		form.Availability = append(form.Availability, row)
		if row.Start == "" && row.End == "" {
			continue
		}
		if row.Weekday == "" || row.Start == "" || row.End == "" {
			return booking.EventConfig{}, form, fmt.Errorf("availability rows must include weekday, start, and end")
		}
		weekday, err := parseFormWeekday(row.Weekday)
		if err != nil {
			return booking.EventConfig{}, form, err
		}
		availability = append(availability, booking.AvailabilityRule{Weekday: weekday, Start: row.Start, End: row.End})
	}
	if len(form.Availability) == 0 {
		form.Availability = defaultAvailabilityRows()
	}
	if err := validateAvailabilityRules(availability); err != nil {
		return booking.EventConfig{}, form, err
	}

	durationMinutes, err := parseFormInt(form.DurationMinutes, "duration_minutes")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	slotIntervalMinutes, err := parseFormInt(form.SlotIntervalMinutes, "slot_interval_minutes")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	bufferBeforeMinutes, err := parseFormInt(form.BufferBeforeMinutes, "buffer_before_minutes")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	bufferAfterMinutes, err := parseFormInt(form.BufferAfterMinutes, "buffer_after_minutes")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	minNoticeMinutes, err := parseFormInt(form.MinNoticeMinutes, "min_notice_minutes")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	maxFutureMinutes, err := parseFormInt(form.MaxFutureMinutes, "max_future_minutes")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	priceCents, err := parseOptionalFormInt(form.PriceCents, "price_cents")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	paymentTTLMinutes, err := parseOptionalFormInt(form.PaymentTTLMinutes, "payment_ttl_minutes")
	if err != nil {
		return booking.EventConfig{}, form, err
	}
	if _, err := time.LoadLocation(form.Timezone); err != nil {
		return booking.EventConfig{}, form, fmt.Errorf("timezone is invalid: %w", err)
	}

	return booking.EventConfig{
		PageSlug:               pageSlug,
		HostUserUID:            form.HostUserUID,
		Slug:                   form.Slug,
		Name:                   form.Name,
		Description:            form.Description,
		Location:               form.Location,
		InviteeQuestion:        form.InviteeQuestion,
		InviteeQuestionDefault: form.InviteeDefault,
		Timezone:               form.Timezone,
		Duration:               time.Duration(durationMinutes) * time.Minute,
		SlotInterval:           time.Duration(slotIntervalMinutes) * time.Minute,
		BufferBefore:           time.Duration(bufferBeforeMinutes) * time.Minute,
		BufferAfter:            time.Duration(bufferAfterMinutes) * time.Minute,
		MinNotice:              time.Duration(minNoticeMinutes) * time.Minute,
		MaxFuture:              time.Duration(maxFutureMinutes) * time.Minute,
		Paid:                   form.Paid,
		PriceCents:             priceCents,
		Currency:               form.Currency,
		PaymentTTL:             time.Duration(paymentTTLMinutes) * time.Minute,
		PaymentInstructions:    form.PaymentInstructions,
		Availability:           availability,
	}, form, nil
}

func currentUserUID(ctx context.Context) string {
	uid, _ := currentUser(ctx)
	return uid

}

func currentUser(ctx context.Context) (string, string) {
	user, ok := auth.CurrentUserFromContext(ctx)
	if !ok {
		return "", ""
	}
	return strings.TrimSpace(user.UID), strings.TrimSpace(user.Email)
}

func currentWorkspaceHostUserUID(r *http.Request, repo Repository, pageSlug string) string {
	if uid := currentUserUID(r.Context()); uid != "" {
		return uid
	}
	configs, err := repo.ListEventConfigsByPageSlug(pageSlug)
	if err == nil && len(configs) > 0 && strings.TrimSpace(configs[0].HostUserUID) != "" {
		return strings.TrimSpace(configs[0].HostUserUID)
	}
	return "system"
}

func workspaceCalendarSources(repo Repository, hostUserUID, sourceName string, all bool) ([]calendar.Source, error) {
	sources, err := repo.ListCalendarSourcesForHost(hostUserUID)
	if err != nil {
		return nil, err
	}
	if all || sourceName == "" {
		selected := make([]calendar.Source, 0, len(sources))
		for _, source := range sources {
			if source.Enabled && strings.TrimSpace(source.URL) != "" {
				selected = append(selected, source)
			}
		}
		if len(selected) == 0 {
			return nil, fmt.Errorf("Save an enabled iCal URL before syncing.")
		}
		return selected, nil
	}
	for _, source := range sources {
		if source.Name == sourceName {
			if !source.Enabled {
				return nil, fmt.Errorf("Calendar sync is disabled. Enable it before syncing.")
			}
			if strings.TrimSpace(source.URL) == "" {
				return nil, fmt.Errorf("Enter an iCal URL before syncing.")
			}
			return []calendar.Source{source}, nil
		}
	}
	return nil, fmt.Errorf("Save an iCal URL before syncing.")
}

func syncWorkspaceCalendarSource(ctx context.Context, repo Repository, client workspaceCalendarClient, source calendar.Source) (int, error) {
	unlock := calendar.LockSourceSync(source.UID)
	defer unlock()
	data, fetchErr := client.FetchCalendar(ctx, source)
	if fetchErr != nil {
		return saveCalendarSyncError(repo, source, friendlyCalendarError(fetchErr))
	}
	now := time.Now().UTC()
	parsed, parseErr := calendar.ParseICal(calendar.ParseRequest{Source: source, From: now, Until: now.Add(booking.MaxBookingHorizon), Data: data})
	if parseErr != nil {
		return saveCalendarSyncError(repo, source, "Could not read that iCal feed. Check that the URL points to a valid calendar.")
	}
	if replaceErr := repo.ReplaceCalendarBusyWindows(source, parsed.Busy); replaceErr != nil {
		return saveCalendarSyncError(repo, source, "Could not update calendar busy times.")
	}

	return len(parsed.Busy), nil
}

func saveCalendarSyncError(repo Repository, source calendar.Source, message string) (int, error) {
	source.LastSyncAt = time.Now().UTC()
	source.LastSyncResult = message
	_ = repo.SaveCalendarSyncResult(source)
	return 0, fmt.Errorf("%s", message)
}

func validateCalendarURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" {
		return fmt.Errorf("Enter a valid iCal URL.")
	}
	if parsed.Scheme != "https" {
		return fmt.Errorf("Use an https iCal URL.")
	}
	return nil
}

func friendlyCalendarError(err error) string {
	text := err.Error()
	if strings.Contains(text, "host is not allowed") {
		return "That iCal URL points to a private or local address. Use a public https calendar URL."
	}
	if strings.Contains(text, "unsupported URL scheme") || strings.Contains(text, "host is required") {
		return "Enter a valid public https iCal URL."
	}
	if strings.Contains(text, "too large") {
		return "That iCal feed is too large to sync. Use a smaller calendar feed."
	}
	return "Could not fetch that iCal URL. Check the URL and try again."
}

func friendlyBookingFormError(err error) string {
	message := err.Error()
	if strings.Contains(message, "booking overlaps existing booking") || strings.Contains(message, "slot is not available") {
		return "That time was just taken or is no longer available. Please choose another time."
	}
	if strings.Contains(message, "min notice") || strings.Contains(message, "max future") || strings.Contains(message, "date") {
		return "That time cannot be booked. Please choose another available time."
	}
	return message
}

func slugFromName(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func validateAvailabilityRules(rules []booking.AvailabilityRule) error {
	byDay := make(map[time.Weekday][]booking.AvailabilityRule)
	for _, rule := range rules {
		if _, err := time.Parse("15:04", rule.Start); err != nil {
			return fmt.Errorf("availability start time is invalid")
		}
		if _, err := time.Parse("15:04", rule.End); err != nil {
			return fmt.Errorf("availability end time is invalid")
		}
		start, _ := time.Parse("15:04", rule.Start)
		end, _ := time.Parse("15:04", rule.End)
		if !end.After(start) {
			return fmt.Errorf("availability end must be after start")
		}
		byDay[rule.Weekday] = append(byDay[rule.Weekday], rule)
	}
	for day, dayRules := range byDay {
		sort.Slice(dayRules, func(i, j int) bool { return dayRules[i].Start < dayRules[j].Start })
		for i := 1; i < len(dayRules); i++ {
			if dayRules[i].Start < dayRules[i-1].End {
				return fmt.Errorf("availability ranges overlap on %s", day)
			}
			if dayRules[i].Start == dayRules[i-1].Start && dayRules[i].End == dayRules[i-1].End {
				return fmt.Errorf("availability ranges overlap on %s", day)
			}
		}
	}
	return nil
}

func parseFormInt(value, name string) (int, error) {
	if value == "" {
		return 0, fmt.Errorf("%s is required", name)
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number", name)
	}

	return parsed, nil
}

func parseOptionalFormInt(value, name string) (int, error) {
	if value == "" {
		return 0, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number", name)
	}

	return parsed, nil
}

func parseFormWeekday(value string) (time.Weekday, error) {
	for day := time.Sunday; day <= time.Saturday; day++ {
		if strings.EqualFold(value, day.String()) || value == strconv.Itoa(int(day)) {
			return day, nil
		}
	}

	return time.Sunday, fmt.Errorf("availability weekday is invalid")
}

func publicBookingPath(path string) (string, string, string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "pages" && parts[1] != "" && parts[2] == "events" && parts[3] != "" {
		return parts[1], parts[3], "page", true
	}
	if len(parts) == 5 && parts[0] == "pages" && parts[1] != "" && parts[2] == "events" && parts[3] != "" {
		return parts[1], parts[3], parts[4], true
	}

	return "", "", "", false
}

func bookingSuccessPath(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "bookings" && parts[1] != "" && parts[2] == "success" {
		return parts[1], true
	}

	return "", false
}

func bookingDate(r *http.Request, fallback time.Time, timezone string) (time.Time, error) {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, err
	}
	dateText := strings.TrimSpace(r.URL.Query().Get("date"))
	if dateText == "" {
		if fallback.IsZero() {
			return time.Time{}, fmt.Errorf("date is required")
		}
		local := fallback.In(location)
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location), nil
	}

	return time.ParseInLocation("2006-01-02", dateText, location)
}

// writePublicErrorPage is writePublicError for full pages an invitee opens
// directly: it keeps the status code but shows a styled page instead of
// internal error text.
func writePublicErrorPage(w http.ResponseWriter, r *http.Request, err error) {
	page := PublicErrorPage{
		Title:   "Something went wrong",
		Message: "This page could not be loaded. Please try again in a moment or contact the person who shared the link.",
	}
	status := http.StatusInternalServerError
	if strings.Contains(err.Error(), "not found") {
		status = http.StatusNotFound
		page.Title = "This booking link is not available"
		page.Message = "The link may be mistyped, or the host may have changed or removed this event. Please check the link or ask the host for a new one."
	} else {
		log.Printf("public booking page: %v", err)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = PublicErrorPageView(page).Render(r.Context(), w)
}

func writePublicError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if strings.Contains(err.Error(), "not found") {
		status = http.StatusNotFound
	}
	http.Error(w, err.Error(), status)
}
