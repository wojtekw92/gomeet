package webui

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/email"
)

func TestBuildWorkspaceListsEventCardsAndPreviewSlots(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		bookings: []booking.Booking{{
			UID:           "uid_1",
			PageSlug:      "sales",
			EventSlug:     "intro-call",
			CustomerName:  "Ada Lovelace",
			CustomerEmail: "ada@example.com",
			Start:         start,
			End:           start.Add(30 * time.Minute),
			Status:        booking.BookingStatusConfirmed,
			PaymentStatus: booking.PaymentStatusNone,
		}},
	}
	now := time.Date(2026, time.January, 11, 8, 0, 0, 0, time.UTC)
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, time.UTC)

	workspace, err := BuildWorkspace(repo, "sales", date, now)
	if err != nil {
		t.Fatalf("BuildWorkspace returned error: %v", err)
	}

	if workspace.PageSlug != "sales" || len(workspace.Events) != 1 {
		t.Fatalf("workspace = %#v, want sales with one event", workspace)
	}
	if workspace.Events[0].BookingPath != "/pages/sales/events/intro-call" {
		t.Fatalf("BookingPath = %q", workspace.Events[0].BookingPath)
	}
	if len(workspace.Preview.Events) != 1 || len(workspace.Preview.Events[0].Slots) != 2 {
		t.Fatalf("preview = %#v, want two slots", workspace.Preview)
	}
	if len(workspace.Scheduled) != 1 || workspace.Scheduled[0].Customer != "Ada Lovelace" || workspace.Scheduled[0].CustomerEmail != "ada@example.com" || workspace.Scheduled[0].Event != "Sales Intro" {
		t.Fatalf("scheduled = %#v", workspace.Scheduled)
	}
	if workspace.Scheduled[0].DetailURL != "/app/pages/sales/workspace/bookings/uid_1" {
		t.Fatalf("scheduled detail URL = %q", workspace.Scheduled[0].DetailURL)
	}
}

func TestBuildWorkspaceScheduledWeekUsesMondayStartBoundaries(t *testing.T) {
	location, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}
	weekStart := time.Date(2026, time.January, 12, 0, 0, 0, 0, location)
	repo := &fakeRepository{
		events: []booking.EventConfig{paidEventConfig()},
		bookings: []booking.Booking{
			workspaceBooking("before_week", weekStart.Add(-30*time.Minute), booking.PaymentStatusNone),
			workspaceBooking("week_start", weekStart, booking.PaymentStatusNone),
			workspaceBooking("week_end", weekStart.AddDate(0, 0, 7).Add(-30*time.Minute), booking.PaymentStatusPending),
			workspaceBooking("next_week", weekStart.AddDate(0, 0, 7), booking.PaymentStatusNone),
		},
	}
	repo.bookings[2].Status = booking.BookingStatusPending
	repo.bookings[2].PaymentProviderID = "manual_week_end"
	repo.bookings[2].ExpiresAt = weekStart.AddDate(0, 0, 7).Add(time.Hour)

	workspace, err := BuildWorkspaceForHostView(repo, "sales", weekStart.AddDate(0, 0, 2), weekStart.Add(-time.Hour), "host_a", CalendarSync{}, "week")
	if err != nil {
		t.Fatalf("BuildWorkspaceForHostView returned error: %v", err)
	}

	if got, want := scheduledUIDs(workspace.Scheduled), []string{"week_start", "week_end"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("scheduled UIDs = %v, want %v", got, want)
	}
	if workspace.ScheduledTitle != "Jan 12 - Jan 18, 2026" {
		t.Fatalf("ScheduledTitle = %q", workspace.ScheduledTitle)
	}
	if workspace.ScheduledPrevURL != "/app/pages/sales/workspace?meetings=week&date=2026-01-05" || workspace.ScheduledNextURL != "/app/pages/sales/workspace?meetings=week&date=2026-01-19" {
		t.Fatalf("week navigation = %q / %q", workspace.ScheduledPrevURL, workspace.ScheduledNextURL)
	}
	if workspace.Scheduled[0].HasPayment || workspace.Scheduled[0].Payment != "" {
		t.Fatalf("free booking payment state = %#v, want none", workspace.Scheduled[0])
	}
	if !workspace.Scheduled[1].HasPayment || !strings.Contains(workspace.Scheduled[1].Payment, "Waiting for host confirmation") || !strings.Contains(workspace.Scheduled[1].Payment, "hold expires") {
		t.Fatalf("paid pending booking payment state = %#v, want payment hold", workspace.Scheduled[1])
	}
}

func TestBuildWorkspaceScheduledMonthUsesFirstDayBoundaries(t *testing.T) {
	location, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}
	monthStart := time.Date(2026, time.January, 1, 0, 0, 0, 0, location)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		bookings: []booking.Booking{
			workspaceBooking("before_month", monthStart.Add(-30*time.Minute), booking.PaymentStatusNone),
			workspaceBooking("month_start", monthStart, booking.PaymentStatusNone),
			workspaceBooking("month_end", monthStart.AddDate(0, 1, 0).Add(-30*time.Minute), booking.PaymentStatusNone),
			workspaceBooking("next_month", monthStart.AddDate(0, 1, 0), booking.PaymentStatusNone),
		},
	}

	workspace, err := BuildWorkspaceForHostView(repo, "sales", monthStart.AddDate(0, 0, 14), monthStart.Add(-time.Hour), "host_a", CalendarSync{}, "month")
	if err != nil {
		t.Fatalf("BuildWorkspaceForHostView returned error: %v", err)
	}

	if got, want := scheduledUIDs(workspace.Scheduled), []string{"month_start", "month_end"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("scheduled UIDs = %v, want %v", got, want)
	}
	if workspace.ScheduledTitle != "January 2026" {
		t.Fatalf("ScheduledTitle = %q", workspace.ScheduledTitle)
	}
	if workspace.ScheduledPrevURL != "/app/pages/sales/workspace?meetings=month&date=2025-12-01" || workspace.ScheduledNextURL != "/app/pages/sales/workspace?meetings=month&date=2026-02-01" {
		t.Fatalf("month navigation = %q / %q", workspace.ScheduledPrevURL, workspace.ScheduledNextURL)
	}
}

func TestBuildWorkspaceScheduledWeekUsesDateTimezone(t *testing.T) {
	location, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}
	weekStart := time.Date(2026, time.January, 12, 0, 0, 0, 0, location)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		bookings: []booking.Booking{
			workspaceBooking("before_local_week", weekStart.Add(-time.Nanosecond).UTC(), booking.PaymentStatusNone),
			workspaceBooking("local_week_start", weekStart.UTC(), booking.PaymentStatusNone),
		},
	}

	workspace, err := BuildWorkspaceForHostView(repo, "sales", weekStart.AddDate(0, 0, 2), weekStart.Add(-time.Hour), "host_a", CalendarSync{}, "week")
	if err != nil {
		t.Fatalf("BuildWorkspaceForHostView returned error: %v", err)
	}

	if got, want := scheduledUIDs(workspace.Scheduled), []string{"local_week_start"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("scheduled UIDs = %v, want %v", got, want)
	}
}

func TestPersistedBookingTimesUseEventTimezone(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}
	config := validEventConfig()
	config.Timezone = location.String()
	start := time.Date(2026, time.July, 14, 3, 0, 0, 0, time.UTC)
	saved := booking.Booking{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusNone,
		Start:         start,
		End:           start.Add(30 * time.Minute),
	}
	repo := &fakeRepository{events: []booking.EventConfig{config}, bookings: []booking.Booking{saved}}

	workspace, err := BuildWorkspace(repo, "sales", start.In(location), start.Add(-time.Hour))
	if err != nil {
		t.Fatalf("BuildWorkspace returned error: %v", err)
	}
	if len(workspace.Scheduled) != 1 || workspace.Scheduled[0].Time != "2026-07-13 23:00-23:30" {
		t.Fatalf("scheduled = %#v, want New York time", workspace.Scheduled)
	}
	detail, err := BuildBookingDetail(repo, "sales", "uid_1")
	if err != nil {
		t.Fatalf("BuildBookingDetail returned error: %v", err)
	}
	if detail.Time != "2026-07-13 23:00-23:30" {
		t.Fatalf("detail time = %q, want New York time", detail.Time)
	}

	success := NewBookingSuccess(saved, config)
	if success.Start != "2026-07-13 23:00" || success.End != "23:30" {
		t.Fatalf("success time = %q-%q, want New York time", success.Start, success.End)
	}
	manage := NewBookingCancelPage(saved, "manage_token", false)
	manage.ApplyPublicContext(saved, config, "", "")
	if manage.Start != "2026-07-13 23:00" || manage.End != "23:30" {
		t.Fatalf("manage time = %q-%q, want New York time", manage.Start, manage.End)
	}
	reschedule := NewBookingReschedulePage(saved, "manage_token", config, start, nil, nil, false)
	if reschedule.CurrentStart != "2026-07-13 23:00" || reschedule.CurrentEnd != "23:30" || reschedule.Date != "2026-07-13" {
		t.Fatalf("reschedule time = %q-%q, want New York time", reschedule.CurrentStart, reschedule.CurrentEnd)
	}
}

func TestHandlerServesWorkspaceAndPreviewPartial(t *testing.T) {
	now := time.Now().UTC()
	bookingDate := futureBookingMonday(t)
	dateQuery := bookingDate.Format("2006-01-02")
	repo := &fakeRepository{
		events: []booking.EventConfig{paidEventConfig()},
		bookings: []booking.Booking{{
			UID:               "uid_pending",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			CustomerName:      "Grace Hopper",
			Status:            booking.BookingStatusPending,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_123",
			PaymentReference:  "transfer ABC-123",
			ExpiresAt:         now.Add(2 * time.Hour),
			Start:             now.Add(24 * time.Hour),
			End:               now.Add(24*time.Hour + 30*time.Minute),
		}, {
			UID:               "uid_pending_soon",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			CustomerName:      "Katherine Johnson",
			Status:            booking.BookingStatusPending,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_soon",
			ExpiresAt:         now.Add(time.Hour),
			Start:             now.Add(25 * time.Hour),
			End:               now.Add(25*time.Hour + 30*time.Minute),
		}},
	}
	handler := NewHandler(repo)

	workspaceRecorder := httptest.NewRecorder()
	handler.ServeHTTP(workspaceRecorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace?date="+dateQuery, nil))
	if workspaceRecorder.Code != http.StatusOK {
		t.Fatalf("workspace status = %d, body %s", workspaceRecorder.Code, workspaceRecorder.Body.String())
	}
	if !strings.Contains(workspaceRecorder.Body.String(), "Sales Intro") || !strings.Contains(workspaceRecorder.Body.String(), "/ui/assets/style.css") {
		t.Fatalf("workspace body missing expected content: %s", workspaceRecorder.Body.String())
	}
	for _, want := range []string{`/ui/assets/htmx.min.js`, `/ui/assets/alpine.min.js`, `hx-get="/app/pages/sales/workspace/preview"`, `hx-swap="innerHTML transition:true"`, `x-data="{ copied: false }"`, `x-text="copied ?`, `workspace-masthead`, `<h1>Sales</h1>`, `Workspace overview`, `href="#scheduled-meetings"`, `href="#event-links"`, `href="#availability-preview"`, `href="#calendar-sync"`, `Workspace ready to share checklist`} {
		if !strings.Contains(workspaceRecorder.Body.String(), want) {
			t.Fatalf("workspace missing interactive enhancement %q: %s", want, workspaceRecorder.Body.String())
		}
	}
	for _, notWant := range []string{`unpkg.com`, `htmx.org@`, `alpinejs@`} {
		if strings.Contains(workspaceRecorder.Body.String(), notWant) {
			t.Fatalf("workspace references CDN asset %q: %s", notWant, workspaceRecorder.Body.String())
		}
	}
	if strings.Contains(workspaceRecorder.Body.String(), "/pages/sales/events/intro-call/slots") || !strings.Contains(workspaceRecorder.Body.String(), `href="/pages/sales/events/intro-call"`) {
		t.Fatalf("workspace event link is wrong: %s", workspaceRecorder.Body.String())
	}
	if !strings.Contains(workspaceRecorder.Body.String(), `value="http://example.com/pages/sales/events/intro-call"`) {
		t.Fatalf("workspace public URL is not shareable: %s", workspaceRecorder.Body.String())
	}
	if !strings.Contains(workspaceRecorder.Body.String(), `href="/app/pages/sales/workspace/bookings/uid_pending"`) || !strings.Contains(workspaceRecorder.Body.String(), "scheduled-row-link") {
		t.Fatalf("workspace missing compact booking detail link: %s", workspaceRecorder.Body.String())
	}
	body := workspaceRecorder.Body.String()
	if strings.Index(body, "Scheduled meetings") > strings.Index(body, "Public booking URL") || strings.Index(body, "Public booking URL") > strings.Index(body, "Workspace ready to share checklist") {
		t.Fatalf("workspace operational content must appear before onboarding: %s", body)
	}
	if !strings.Contains(body, "Pending paid holds") || !strings.Contains(body, "Pending hold / payment: Waiting for host confirmation (hold expires") || !strings.Contains(body, "Reference submitted, waiting for host confirmation") || !strings.Contains(body, "Payment reference: transfer ABC-123") {
		t.Fatalf("workspace missing pending payment hold state/reference: %s", body)
	}
	if strings.Index(body, "Katherine Johnson") > strings.Index(body, "Grace Hopper") {
		t.Fatalf("pending holds not sorted by soonest expiry: %s", body)
	}
	if strings.Contains(body, "/app/pages/sales/workspace/bookings/uid_pending/cancel") || strings.Contains(body, "/app/pages/sales/workspace/bookings/uid_pending/confirm-payment") {
		t.Fatalf("workspace list exposes booking actions: %s", workspaceRecorder.Body.String())
	}
	if strings.Contains(workspaceRecorder.Body.String(), "manage_token") {
		t.Fatalf("workspace exposes manage token: %s", workspaceRecorder.Body.String())
	}
	if !strings.Contains(workspaceRecorder.Body.String(), "Public booking URL") || !strings.Contains(workspaceRecorder.Body.String(), `value="http://example.com/pages/sales/events/intro-call"`) {
		t.Fatalf("workspace missing copyable public URL: %s", workspaceRecorder.Body.String())
	}

	previewRecorder := httptest.NewRecorder()
	handler.ServeHTTP(previewRecorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace/preview?date="+dateQuery, nil))
	if previewRecorder.Code != http.StatusOK {
		t.Fatalf("preview status = %d, body %s", previewRecorder.Code, previewRecorder.Body.String())
	}
	if strings.Contains(previewRecorder.Body.String(), "<!doctype html>") || !strings.Contains(previewRecorder.Body.String(), "09:00") {
		t.Fatalf("preview body = %s", previewRecorder.Body.String())
	}
}

func TestWorkspaceSwitcherShowsAllWorkspacesToGlobalAdmin(t *testing.T) {
	repo := &fakeRepository{pages: []auth.ManagedPage{{Slug: "acme", Name: "Acme"}, {Slug: "default", Name: "Default"}, {Slug: "sales", Name: "Sales"}}}
	handler := NewHandler(repo)
	request := httptest.NewRequest(http.MethodGet, "/app/pages/acme/workspace?date=2026-06-29", nil)
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "admin", IsAdmin: true}))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", response.Code, response.Body.String())
	}
	for _, want := range []string{`data-workspace-switcher`, `Acme`, `href="/app/pages/default/workspace"`, `href="/app/pages/sales/workspace"`, `aria-current="page"`} {
		if !strings.Contains(response.Body.String(), want) {
			t.Fatalf("global workspace switcher missing %q: %s", want, response.Body.String())
		}
	}
}

func TestWorkspaceSwitcherOnlyShowsAssignedWorkspacesToMember(t *testing.T) {
	repo := &fakeRepository{pages: []auth.ManagedPage{
		{Slug: "acme", Name: "Acme", Members: []auth.PageMember{{UserUID: "alice", Role: "owner"}}},
		{Slug: "sales", Name: "Sales", Members: []auth.PageMember{{UserUID: "alice", Role: "member"}}},
		{Slug: "private", Name: "Private", Members: []auth.PageMember{{UserUID: "bob", Role: "owner"}}},
	}}
	handler := NewHandler(repo)
	request := httptest.NewRequest(http.MethodGet, "/app/pages/acme/workspace?date=2026-06-29", nil)
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "alice"}))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", response.Code, response.Body.String())
	}
	for _, want := range []string{`aria-current="page"`, `href="/app/pages/sales/workspace"`} {
		if !strings.Contains(response.Body.String(), want) {
			t.Fatalf("member workspace switcher missing %q: %s", want, response.Body.String())
		}
	}
	if strings.Contains(response.Body.String(), `href="/app/pages/private/workspace"`) {
		t.Fatalf("member workspace switcher exposes unassigned workspace: %s", response.Body.String())
	}
}

func TestWorkspaceSwitcherIsStaticWhenOnlyCurrentWorkspaceIsAvailable(t *testing.T) {
	repo := &fakeRepository{pages: []auth.ManagedPage{{Slug: "acme", Name: "Acme"}}}
	handler := NewHandler(repo)
	request := httptest.NewRequest(http.MethodGet, "/app/pages/acme/workspace?date=2026-06-29", nil)
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "admin", IsAdmin: true}))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `class="workspace-switcher workspace-switcher-static"`) {
		t.Fatalf("single workspace is not static: %s", response.Body.String())
	}
	if strings.Contains(response.Body.String(), `<details class="workspace-switcher workspace-switcher-static"`) {
		t.Fatalf("single workspace renders an unnecessary disclosure: %s", response.Body.String())
	}
}

func TestHandlerServesEmptyWorkspaceOnboarding(t *testing.T) {
	repo := &fakeRepository{}
	handler := NewHandler(repo)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace?date=2026-06-29", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Not ready to share", "Open action", "Create your first booking link", "Workspace ready to share checklist", "First event created", "Signed-out test booking completed", "Calendar sync", "Paid flow", "Create first event", "Add a calendar source", "Configure SMTP", "Copy the public booking URL", "Run one free or paid test booking", "/app/pages/sales/workspace/events/new"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("empty workspace missing %q: %s", want, recorder.Body.String())
		}
	}
}

func TestParseEventFormAcceptsFractionalDayBookingWindow(t *testing.T) {
	form := validEventForm()
	form.Set("max_future_days", "0.0625")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events/intro-call", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := request.ParseForm(); err != nil {
		t.Fatalf("ParseForm returned error: %v", err)
	}

	config, _, err := parseEventForm(request, "sales", "intro-call", booking.EventConfig{HostUserUID: "host", MaxFuture: 90 * time.Minute})
	if err != nil {
		t.Fatalf("parseEventForm returned error: %v", err)
	}
	if config.MaxFuture != 90*time.Minute {
		t.Fatalf("MaxFuture = %v, want 90m", config.MaxFuture)
	}
}

func TestHandlerRejectsBookingWindowOutsideOneYearHorizonBeforeSave(t *testing.T) {
	for _, days := range []string{"0", "-1", "365.0001"} {
		t.Run(days, func(t *testing.T) {
			repo := &fakeRepository{}
			form := validEventForm()
			form.Set("max_future_days", days)
			request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			response := httptest.NewRecorder()

			NewHandler(repo).ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusBadRequest, response.Body.String())
			}
			if !strings.Contains(response.Body.String(), "booking window days must be greater than zero and no more than 365") {
				t.Fatalf("body missing booking horizon error: %s", response.Body.String())
			}
			if len(repo.events) != 0 {
				t.Fatalf("saved events = %#v, want none", repo.events)
			}
		})
	}
}

func TestBuildWorkspaceOnboardingChecklistTracksLaunchWork(t *testing.T) {
	now := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	items := BuildWorkspaceOnboardingChecklist("sales", []booking.EventConfig{paidEventConfig()}, []CalendarSource{{Enabled: true, LastSuccessfulSync: "2026-01-12 08:00"}}, []booking.Booking{{Status: booking.BookingStatusConfirmed, PaymentStatus: booking.PaymentStatusPaid, Start: now, End: now.Add(30 * time.Minute)}})

	for _, want := range []string{"First event created", "Signed-out test booking completed", "Calendar sync verified", "Paid flow rehearsed"} {
		item, ok := onboardingItem(items, want)
		if !ok || !item.Done || item.Status != "Verified" {
			t.Fatalf("checklist item %q = %#v, want done in %#v", want, item, items)
		}
	}
}

func TestBuildWorkspaceOnboardingChecklistShowsNotReadyAndOptionalFlows(t *testing.T) {
	items := BuildWorkspaceOnboardingChecklist("sales", []booking.EventConfig{validEventConfig()}, nil, nil)

	bookingItem, ok := onboardingItem(items, "Signed-out test booking completed")
	if !ok || bookingItem.Done || bookingItem.Status != "Not ready" {
		t.Fatalf("booking item = %#v in %#v, want not ready", bookingItem, items)
	}
	calendarItem, ok := onboardingItem(items, "Calendar sync")
	if !ok || !calendarItem.Done || calendarItem.Status != "Not needed" {
		t.Fatalf("calendar item = %#v in %#v, want not needed", calendarItem, items)
	}
	paidItem, ok := onboardingItem(items, "Paid flow")
	if !ok || !paidItem.Done || paidItem.Status != "Not needed" {
		t.Fatalf("paid item = %#v in %#v, want not needed", paidItem, items)
	}
}

func TestWorkspaceCalendarSyncUIRendersMultipleSavedSources(t *testing.T) {
	lastSyncAt := time.Date(2026, time.June, 16, 9, 30, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{
			{
				UID:            "host_a:work",
				HostUserUID:    "host_a",
				Name:           "work",
				URL:            "https://calendar.example/work.ics",
				Enabled:        true,
				LastSyncAt:     lastSyncAt,
				LastSyncResult: "Imported 3 busy windows.",
				ImportedBusy:   3,
			},
			{
				UID:         "host_a:personal",
				HostUserUID: "host_a",
				Name:        "personal",
				URL:         "https://calendar.example/personal.ics",
			},
		},
	}
	recorder := httptest.NewRecorder()

	NewHandler(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace?date=2026-06-29", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Calendar sync", "sync automatically", "Sync now", `value="work"`, `value="personal"`, `value="https://calendar.example/work.ics"`, `value="https://calendar.example/personal.ics"`, "Enable calendar sync", "Enabled", "Disabled", "2026-06-16 09:30 - Imported 3 busy windows.", "Imported busy windows", "3"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("calendar UI missing %q: %s", want, recorder.Body.String())
		}
	}
}

func TestWorkspaceCalendarSyncUIWarnsForManualSyncAttention(t *testing.T) {
	lastSyncAt := time.Date(2026, time.June, 16, 9, 30, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{
			{
				UID:         "host_a:never",
				HostUserUID: "host_a",
				Name:        "never",
				URL:         "https://calendar.example/never.ics",
				Enabled:     true,
			},
			{
				UID:            "host_a:failed",
				HostUserUID:    "host_a",
				Name:           "failed",
				URL:            "https://calendar.example/failed.ics",
				Enabled:        true,
				LastSyncAt:     lastSyncAt,
				LastSyncResult: "Could not fetch that iCal URL. Check the URL and try again.",
			},
		},
	}
	recorder := httptest.NewRecorder()

	NewHandler(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace?date=2026-06-29", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Waiting for the first automatic sync", "last sync failed", "Availability may be stale"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("calendar UI missing warning %q: %s", want, recorder.Body.String())
		}
	}
}

func TestWorkspaceCalendarSaveSource(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	handler := NewHandler(repo)
	form := url.Values{}
	form.Set("source_name", "work")
	form.Set("calendar_url", "https://calendar.example/work.ics")
	form.Set("enabled", "on")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "host_current"}))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.calendarSources) != 1 || repo.calendarSources[0].HostUserUID != "host_current" || repo.calendarSources[0].Name != "work" || repo.calendarSources[0].URL != "https://calendar.example/work.ics" || !repo.calendarSources[0].Enabled {
		t.Fatalf("calendar sources = %#v", repo.calendarSources)
	}
	if !strings.Contains(recorder.Body.String(), "Calendar source saved.") {
		t.Fatalf("save response missing success: %s", recorder.Body.String())
	}
}

func TestWorkspaceCalendarSaveSourceUsesAuthenticatedHost(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	handler := NewHandler(repo)
	form := url.Values{}
	form.Set("source_name", "work")
	form.Set("calendar_url", "https://calendar.example/work.ics")
	form.Set("enabled", "on")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "host_current"}))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.calendarSources) != 1 || repo.calendarSources[0].HostUserUID != "host_current" {
		t.Fatalf("calendar sources = %#v", repo.calendarSources)
	}
	if got := len(repo.savedForHost["system"]); got != 0 {
		t.Fatalf("system saved sources = %d, want none", got)
	}
}

func TestWorkspaceCalendarUpdateSourceByName(t *testing.T) {
	repo := &fakeRepository{
		events:          []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{{HostUserUID: "host_a", Name: "work", URL: "https://calendar.example/old.ics", Enabled: true}},
	}
	form := url.Values{}
	form.Set("source_name", "work")
	form.Set("calendar_url", "https://calendar.example/new.ics")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewHandler(repo).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.calendarSources) != 1 || repo.calendarSources[0].Name != "work" || repo.calendarSources[0].URL != "https://calendar.example/new.ics" || repo.calendarSources[0].Enabled {
		t.Fatalf("calendar sources = %#v", repo.calendarSources)
	}
}

func TestWorkspaceCalendarRemoveSourceDisablesAndClearsURL(t *testing.T) {
	repo := &fakeRepository{
		events:          []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{{HostUserUID: "host_a", Name: "work", URL: "https://calendar.example/work.ics", Enabled: true}},
	}
	form := url.Values{}
	form.Set("source_name", "work")
	form.Set("action", "remove")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewHandler(repo).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.calendarSources) != 1 || repo.calendarSources[0].URL != "" || repo.calendarSources[0].Enabled {
		t.Fatalf("calendar sources = %#v", repo.calendarSources)
	}
	if !strings.Contains(recorder.Body.String(), "Calendar source removed.") {
		t.Fatalf("remove response missing success: %s", recorder.Body.String())
	}
}

func TestWorkspaceCalendarSaveRejectsInvalidURL(t *testing.T) {
	tests := []struct {
		name   string
		rawURL string
		want   string
	}{
		{name: "invalid URL", rawURL: "not a url", want: "Enter a valid iCal URL."},
		{name: "non-HTTPS URL", rawURL: "http://calendar.example/work.ics", want: "Use an https iCal URL."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
			handler := NewHandler(repo)
			form := url.Values{}
			form.Set("source_name", "work")
			form.Set("calendar_url", tt.rawURL)
			form.Set("enabled", "on")
			request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar", strings.NewReader(form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
			}
			if len(repo.calendarSources) != 0 {
				t.Fatalf("calendar sources = %#v, want none", repo.calendarSources)
			}
			if !strings.Contains(recorder.Body.String(), tt.want) {
				t.Fatalf("save response missing %q: %s", tt.want, recorder.Body.String())
			}
		})
	}
}

func TestWorkspaceCalendarSyncUpdatesBusyWindows(t *testing.T) {
	start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{{
			UID:         "host_a:work",
			HostUserUID: "host_a",
			Name:        "work",
			URL:         "https://calendar.example/work.ics",
			Enabled:     true,
		}},
	}
	handler := NewHandlerWithCalendarClient(repo, fakeCalendarClient{data: []byte(testICal(start))})
	form := url.Values{}
	form.Set("source_name", "work")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar/sync", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.replacedBusy) != 1 || repo.replacedBusy[0].EventUID != "busy-1" {
		t.Fatalf("replaced busy = %#v", repo.replacedBusy)
	}
	if !strings.Contains(recorder.Body.String(), "Calendar synced. Imported 1 busy windows.") {
		t.Fatalf("sync response missing success: %s", recorder.Body.String())
	}
}

func TestWorkspaceCalendarSyncRecurringSourceStoresBusyWindows(t *testing.T) {
	start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{{
			UID:         "host_a:work",
			HostUserUID: "host_a",
			Name:        "work",
			URL:         "https://calendar.example/work.ics",
			Enabled:     true,
		}},
	}
	handler := NewHandlerWithCalendarClient(repo, fakeCalendarClient{data: []byte(testRecurringICal(start))})
	form := url.Values{}
	form.Set("source_name", "work")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar/sync", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.replacedBusy) != 3 || len(repo.busy) != 3 {
		t.Fatalf("replaced busy = %#v, public busy = %#v, want 3", repo.replacedBusy, repo.busy)
	}
	if !repo.replacedBusy[1].Start.Equal(start.AddDate(0, 0, 1)) {
		t.Fatalf("second recurring busy start = %s, want %s", repo.replacedBusy[1].Start, start.AddDate(0, 0, 1))
	}
	if !strings.Contains(recorder.Body.String(), "Calendar synced. Imported 3 busy windows.") {
		t.Fatalf("sync response missing success: %s", recorder.Body.String())
	}
}

func TestWorkspaceCalendarSyncAllSources(t *testing.T) {
	start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	fetched := []string{}
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{
			{UID: "host_a:work", HostUserUID: "host_a", Name: "work", URL: "https://calendar.example/work.ics", Enabled: true},
			{UID: "host_a:personal", HostUserUID: "host_a", Name: "personal", URL: "https://calendar.example/personal.ics", Enabled: true},
			{UID: "host_a:disabled", HostUserUID: "host_a", Name: "disabled", URL: "https://calendar.example/disabled.ics"},
		},
	}
	form := url.Values{}
	form.Set("sync", "all")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar/sync", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewHandlerWithCalendarClient(repo, fakeCalendarClient{data: []byte(testICal(start)), fetched: &fetched}).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if strings.Join(fetched, ",") != "work,personal" {
		t.Fatalf("fetched sources = %#v", fetched)
	}
	if strings.Join(repo.replacedSources, ",") != "work,personal" {
		t.Fatalf("replaced sources = %#v", repo.replacedSources)
	}
	if !strings.Contains(recorder.Body.String(), "Calendar synced. Imported 2 busy windows from 2 sources.") {
		t.Fatalf("sync response missing success: %s", recorder.Body.String())
	}
}

func TestWorkspaceCalendarSyncDisabledSource(t *testing.T) {
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		calendarSources: []calendar.Source{{
			UID:         "host_a:work",
			HostUserUID: "host_a",
			Name:        "work",
			URL:         "https://calendar.example/work.ics",
		}},
	}
	form := url.Values{}
	form.Set("source_name", "work")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar/sync", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewHandlerWithCalendarClient(repo, fakeCalendarClient{data: []byte(testICal(time.Now().UTC().Add(24 * time.Hour)))}).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.replacedBusy) != 0 {
		t.Fatalf("replaced busy = %#v, want none", repo.replacedBusy)
	}
	if !strings.Contains(recorder.Body.String(), "Calendar sync is disabled") {
		t.Fatalf("disabled response missing friendly error: %s", recorder.Body.String())
	}
}

func TestWorkspaceCalendarSyncFailureMessages(t *testing.T) {
	tests := []struct {
		name   string
		client fakeCalendarClient
		want   string
	}{
		{
			name:   "blocked private or localhost URL",
			client: fakeCalendarClient{err: fmt.Errorf("calendar URL host is not allowed")},
			want:   "That iCal URL points to a private or local address. Use a public https calendar URL.",
		},
		{
			name:   "invalid iCal",
			client: fakeCalendarClient{data: []byte("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:broken\n")},
			want:   "Could not read that iCal feed. Check that the URL points to a valid calendar.",
		},
		{
			name:   "fetch failure",
			client: fakeCalendarClient{err: fmt.Errorf("fetch iCal: dial tcp: connection refused")},
			want:   "Could not fetch that iCal URL. Check the URL and try again.",
		},
		{
			name:   "oversized response",
			client: fakeCalendarClient{err: fmt.Errorf("read iCal response: calendar response too large")},
			want:   "That iCal feed is too large to sync. Use a smaller calendar feed.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeRepository{
				events: []booking.EventConfig{validEventConfig()},
				calendarSources: []calendar.Source{{
					UID:         "host_a:ical",
					HostUserUID: "host_a",
					Name:        defaultWorkspaceCalendarSourceName,
					URL:         "https://calendar.example/work.ics",
					Enabled:     true,
				}},
			}
			handler := NewHandlerWithCalendarClient(repo, tt.client)
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar/sync", nil))

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
			}
			if len(repo.replacedBusy) != 0 {
				t.Fatalf("replaced busy = %#v, want none", repo.replacedBusy)
			}
			if !strings.Contains(recorder.Body.String(), tt.want) {
				t.Fatalf("sync response missing %q: %s", tt.want, recorder.Body.String())
			}
			if len(repo.calendarSources) != 1 || repo.calendarSources[0].LastSyncAt.IsZero() || repo.calendarSources[0].LastSyncResult != tt.want || repo.calendarSources[0].ImportedBusy != 0 {
				t.Fatalf("calendar sync result = %#v", repo.calendarSources)
			}
		})
	}
}

func TestBuildBookingDetailIncludesCustomerGuestsStatusAndActions(t *testing.T) {
	createdAt := time.Date(2026, time.January, 11, 8, 30, 0, 0, time.UTC)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{paidEventConfig()},
		paymentEvents: map[string][]booking.PaymentEvent{
			"uid_1": {{Type: booking.PaymentEventReferenceSubmitted, Message: "payment reference submitted", CreatedAt: time.Date(2026, time.January, 11, 8, 45, 0, 0, time.UTC)}},
		},
		bookings: []booking.Booking{{
			UID:               "uid_1",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			Status:            booking.BookingStatusPending,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_123",
			PaymentReference:  "transfer ABC-123",
			ExpiresAt:         time.Date(2026, time.January, 11, 9, 0, 0, 0, time.UTC),
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			CustomerPhone:     "+48123456789",
			CustomerNotes:     "Discuss scope.",
			Guests:            []booking.BookingGuest{{Email: "grace@example.com", Status: booking.BookingGuestStatusInvited}},
			Start:             start,
			End:               start.Add(30 * time.Minute),
			CreatedAt:         createdAt,
		}},
	}

	page, err := BuildBookingDetail(repo, "sales", "uid_1")
	if err != nil {
		t.Fatalf("BuildBookingDetail returned error: %v", err)
	}

	if page.CustomerName != "Ada Lovelace" || page.CustomerEmail != "ada@example.com" || page.CustomerPhone != "+48123456789" || page.Notes != "Discuss scope." {
		t.Fatalf("customer detail = %#v", page)
	}
	if page.Event != "Paid Sales Intro" || page.Location != "Room 4 or https://meet.example.com/intro" || page.StatusLabel != "Pending hold" || page.PaymentStatusLabel != "Reference submitted, waiting for host confirmation" || page.PaymentExpiry != "2026-01-11 10:00" || page.PaymentReference != "transfer ABC-123" || page.PaymentInstructions != "Send a bank transfer to ACME before the hold expires." || page.CreatedAt != "2026-01-11 09:30" {
		t.Fatalf("booking detail = %#v", page)
	}
	if len(page.Guests) != 1 || page.Guests[0].Email != "grace@example.com" || page.Guests[0].Status != booking.BookingGuestStatusInvited {
		t.Fatalf("guests = %#v", page.Guests)
	}
	if !page.CanConfirm || !page.CanCancel || page.ConfirmAction != "/app/pages/sales/workspace/bookings/uid_1/confirm-payment" || page.CancelAction != "/app/pages/sales/workspace/bookings/uid_1/cancel" {
		t.Fatalf("actions = %#v", page)
	}
	if len(page.PaymentEvents) != 1 || page.PaymentEvents[0].Type != "Reference submitted" || page.PaymentEvents[0].CreatedAt != "2026-01-11 09:45" {
		t.Fatalf("payment events = %#v", page.PaymentEvents)
	}
}

func TestBuildBookingDetailExplainsUnavailableManualConfirm(t *testing.T) {
	repo := &fakeRepository{
		events: []booking.EventConfig{paidEventConfig()},
		paymentEvents: map[string][]booking.PaymentEvent{
			"uid_1": {{Type: booking.PaymentEventConfirmAttempt, Message: "manual payment confirmation attempted", ActorUID: "admin_uid", ActorEmail: "admin@example.com", CreatedAt: time.Date(2026, time.January, 11, 8, 45, 0, 0, time.UTC)}},
		},
		bookings: []booking.Booking{{
			UID:               "uid_1",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			Status:            booking.BookingStatusExpired,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_123",
		}},
	}

	page, err := BuildBookingDetail(repo, "sales", "uid_1")
	if err != nil {
		t.Fatalf("BuildBookingDetail returned error: %v", err)
	}
	if page.CanConfirm || !strings.Contains(page.ConfirmUnavailable, "payment hold expired") || !strings.Contains(page.ConfirmUnavailable, "cannot be manually confirmed") {
		t.Fatalf("manual confirm state = %#v", page)
	}
}

func TestWorkspaceBookingDetailRenderAndRoute(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{paidEventConfig()},
		paymentEvents: map[string][]booking.PaymentEvent{
			"uid_1": {{Type: booking.PaymentEventConfirmAttempt, Message: "manual payment confirmation attempted", ActorUID: "admin_uid", ActorEmail: "admin@example.com", CreatedAt: time.Date(2026, time.January, 11, 8, 45, 0, 0, time.UTC)}},
		},
		bookings: []booking.Booking{{
			UID:               "uid_1",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			Status:            booking.BookingStatusPending,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_123",
			PaymentReference:  "transfer ABC-123",
			ExpiresAt:         time.Date(2026, time.January, 11, 9, 0, 0, 0, time.UTC),
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			CustomerNotes:     "Discuss scope.",
			Guests:            []booking.BookingGuest{{Email: "grace@example.com", Status: booking.BookingGuestStatusInvited}},
			Start:             start,
			End:               start.Add(30 * time.Minute),
			CreatedAt:         time.Date(2026, time.January, 11, 8, 30, 0, 0, time.UTC),
		}},
	}
	handler := NewHandler(repo)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace/bookings/uid_1", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Booking details", "Ada Lovelace", "ada@example.com", "Discuss scope.", "Payment reference/note", "transfer ABC-123", "grace@example.com", "invited", "Expired", "Reference submitted, waiting for host confirmation", "2026-01-11 09:30", "Payment history", "Confirm attempt", "admin_uid (admin@example.com)"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("detail page missing %q: %s", want, recorder.Body.String())
		}
	}
	for _, notWant := range []string{"Payment hold expires", "Payment instructions", "/app/pages/sales/workspace/bookings/uid_1/cancel", "/app/pages/sales/workspace/bookings/uid_1/confirm-payment"} {
		if strings.Contains(recorder.Body.String(), notWant) {
			t.Fatalf("detail page should not include %q after expiry: %s", notWant, recorder.Body.String())
		}
	}
}

func TestWorkspaceCancelActionIsPageScoped(t *testing.T) {
	repo := &fakeRepository{bookings: []booking.Booking{{UID: "uid_1", PageSlug: "support"}}}
	handler := NewHandler(repo)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/uid_1/cancel", nil))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
	if repo.bookings[0].Status == booking.BookingStatusCancelled {
		t.Fatalf("other page booking was cancelled: %#v", repo.bookings[0])
	}
}

func TestWorkspaceCancelGETConfirmsWithoutCancelling(t *testing.T) {
	start := time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{validEventConfig()},
		bookings: []booking.Booking{{
			UID:           "uid_1",
			PageSlug:      "sales",
			EventSlug:     "intro-call",
			CustomerName:  "Ada Lovelace",
			CustomerEmail: "ada@example.com",
			Status:        booking.BookingStatusConfirmed,
			PaymentStatus: booking.PaymentStatusNone,
			Start:         start,
			End:           start.Add(30 * time.Minute),
		}},
	}
	recorder := httptest.NewRecorder()

	NewHandler(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace/bookings/uid_1/cancel", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Cancel this booking?", "Ada Lovelace", "Confirm cancellation", "Keep booking"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("confirmation page missing %q: %s", want, recorder.Body.String())
		}
	}
	if repo.bookings[0].Status == booking.BookingStatusCancelled {
		t.Fatalf("GET cancelled booking: %#v", repo.bookings[0])
	}
}

func TestWorkspaceCancelSendsHostNotification(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		events:     []booking.EventConfig{validEventConfig()},
		hostEmails: map[string]string{"host_a": "host@example.com"},
		bookings: []booking.Booking{{
			UID:            "uid_1",
			PageSlug:       "sales",
			HostUserUID:    "host_a",
			OrganizerEmail: "host@example.com",
			Sequence:       2,
			EventSlug:      "intro-call",
			CustomerName:   "Ada Lovelace",
			CustomerEmail:  "ada@example.com",
			Status:         booking.BookingStatusConfirmed,
			PaymentStatus:  booking.PaymentStatusNone,
			Start:          start,
			End:            start.Add(30 * time.Minute),
		}},
	}
	sender := &recordingEmailSender{}
	notifier := email.NewNotifier(sender, nil)
	recorder := httptest.NewRecorder()

	NewHandlerWithNotifier(repo, &notifier, "https://meet.example.com").ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/uid_1/cancel", nil))

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(sender.messages) != 2 {
		t.Fatalf("messages = %#v, want customer and host cancellation", sender.messages)
	}
	if sender.messages[0].To[0] != "ada@example.com" || !strings.Contains(sender.messages[0].TextBody, "cancelled") {
		t.Fatalf("customer cancellation = %#v", sender.messages[0])
	}
	if !strings.Contains(string(sender.messages[0].Attachments[0].Data), "SEQUENCE:3\r\n") {
		t.Fatalf("customer cancellation iCal missing incremented sequence: %s", sender.messages[0].Attachments[0].Data)
	}
	if sender.messages[1].To[0] != "host@example.com" || !strings.Contains(sender.messages[1].TextBody, "Workspace booking: https://meet.example.com/app/pages/sales/workspace/bookings/uid_1") {
		t.Fatalf("host cancellation = %#v", sender.messages[1])
	}
}

type recordingEmailSender struct {
	messages []email.Message
}

func (s *recordingEmailSender) Send(_ context.Context, msg email.Message) error {
	s.messages = append(s.messages, msg)
	return nil
}

func TestWorkspaceManualConfirmAction(t *testing.T) {
	repo := &fakeRepository{bookings: []booking.Booking{{
		UID:               "uid_1",
		PageSlug:          "sales",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_123",
	}}}
	handler := NewHandler(repo)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/uid_1/confirm-payment", nil))

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if recorder.Header().Get("Location") != "/app/pages/sales/workspace/bookings/uid_1" {
		t.Fatalf("Location = %q", recorder.Header().Get("Location"))
	}
	if repo.bookings[0].PaymentStatus != booking.PaymentStatusPaid {
		t.Fatalf("payment status = %q, want paid", repo.bookings[0].PaymentStatus)
	}
}

func TestWorkspaceManualConfirmAfterExpiryFailsClearly(t *testing.T) {
	repo := &fakeRepository{bookings: []booking.Booking{{
		UID:               "uid_1",
		PageSlug:          "sales",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_123",
		ExpiresAt:         time.Now().UTC().Add(-time.Minute),
	}}}
	handler := NewHandler(repo)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/uid_1/confirm-payment", nil))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "booking payment hold expired") {
		t.Fatalf("body missing expiry message: %s", recorder.Body.String())
	}
	if repo.bookings[0].Status != booking.BookingStatusExpired || repo.bookings[0].PaymentStatus != booking.PaymentStatusPending {
		t.Fatalf("booking = %#v, want expired pending", repo.bookings[0])
	}
}

func TestPublicBookingPageRendersThreeRegionLayoutWithoutDatePicker(t *testing.T) {
	config := validEventConfig()
	config.Location = "Room 4 or https://meet.example.com/intro"
	config.PaymentInstructions = "This stale payment copy must stay hidden."
	repo := &fakeRepository{
		events:     []booking.EventConfig{config},
		pages:      []auth.ManagedPage{{Slug: "sales", Name: "Sales Team"}},
		hostEmails: map[string]string{"host_a": "host@example.com"},
	}
	handler := NewPublicBookingHandler(repo, nil)
	recorder := httptest.NewRecorder()
	bookingDate := futureBookingMonday(t).Format("2006-01-02")

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call?view=month&date="+bookingDate, nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if strings.Contains(body, `type="date"`) || strings.Contains(body, "Show slots") {
		t.Fatalf("booking page still exposes date picker form: %s", body)
	}
	for _, want := range []string{"booking-details-region", "booking-calendar-region", "booking-panel-region", "Hosted by Sales Team", "booking-facts", "Duration", "30 min", "Timezone", "Europe/Warsaw", "booking-guidance", "Booking and privacy details", "After you submit, you will see a confirmation page and receive the manage link by email.", "Your details are shared with the host only for scheduling and notifications.", "booking-support", `class="booking-contact"`, "Questions? Contact host@example.com.", "Use the manage link in your confirmation email to cancel or reschedule while the booking is active.", "Choose a time that works for you.", "Choose a date", "Choose a time", "Times shown in", "month-weekdays", "calendar-nav-suffix", "slot-state-selected", "Selected", "Final step", "Your details", "We will send the booking update and manage link to your email.", "Choose another time", `x-data="bookingFlow(false)"`, `hx-target="#booking-calendar"`, `hx-swap="innerHTML transition:true"`, `x-on:change="selectSlot($event)"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("booking page missing %q: %s", want, body)
		}
	}
	for _, want := range []string{`/ui/assets/htmx.min.js`, `/ui/assets/workspace.js`, `/ui/assets/alpine.min.js`} {
		if !strings.Contains(body, want) {
			t.Fatalf("booking page missing local asset %q: %s", want, body)
		}
	}
	if strings.Index(body, `/ui/assets/workspace.js`) > strings.Index(body, `/ui/assets/alpine.min.js`) {
		t.Fatalf("workspace.js must load before Alpine so bookingFlow exists: %s", body)
	}
	for _, notWant := range []string{`unpkg.com`, `htmx.org@`, `alpinejs@`, `data-confirmation-step hidden`, `data-confirmation-step x-bind:hidden="!confirming" x-show="confirming" x-cloak`} {
		if strings.Contains(body, notWant) {
			t.Fatalf("booking page contains non-progressive markup %q: %s", notWant, body)
		}
	}
	if strings.Contains(strings.ToLower(body), "payment") {
		t.Fatalf("free booking page contains payment copy: %s", body)
	}
	for _, want := range []string{`name="customer_name"`, `name="customer_email"`, `type="submit"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("booking page missing fallback form field %q: %s", want, body)
		}
	}
	if !strings.Contains(body, "month-grid") || !strings.Contains(body, "Choose a time") {
		t.Fatalf("booking page missing calendar: %s", body)
	}
}

func TestBuildBookingPageIncludesEventLocation(t *testing.T) {
	config := validEventConfig()
	config.Location = "Room 4 or https://meet.example.com/intro"
	repo := &fakeRepository{events: []booking.EventConfig{config}}

	page, err := BuildBookingPage(repo, "sales", "intro-call", futureBookingMonday(t), "month", time.Now().UTC())
	if err != nil {
		t.Fatalf("BuildBookingPage returned error: %v", err)
	}
	if page.Location != config.Location {
		t.Fatalf("Location = %q, want %q", page.Location, config.Location)
	}
}

func TestBookingViewModelsIncludeEventLocation(t *testing.T) {
	config := validEventConfig()
	config.Location = "Room 4 or https://meet.example.com/intro"
	saved := booking.Booking{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusNone,
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}

	success := NewBookingSuccess(saved, config)
	manage := NewBookingCancelPage(saved, saved.ManageToken, false)
	manage.ApplyPublicContext(saved, config, "", "")
	reschedule := NewBookingReschedulePage(saved, saved.ManageToken, config, saved.Start, nil, nil, false)
	form := NewEventForm(config)

	if success.Location != config.Location || manage.Location != config.Location || reschedule.Location != config.Location || form.Location != config.Location {
		t.Fatalf("locations = success:%q manage:%q reschedule:%q form:%q, want %q", success.Location, manage.Location, reschedule.Location, form.Location, config.Location)
	}
}

func TestPublicBookingPageUsesDefaultSupportCopyWithoutHostEmail(t *testing.T) {
	repo := &fakeRepository{
		events:     []booking.EventConfig{validEventConfig()},
		hostEmails: map[string]string{},
	}
	recorder := httptest.NewRecorder()

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call?date=2026-06-29", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Booking and privacy details", "After you submit, you will see a confirmation page and receive the manage link by email.", "Questions? Reply to your booking email or use the contact details the host shared with you."} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("booking page missing %q: %s", want, recorder.Body.String())
		}
	}
}

func TestPublicBookingPageSelectsFirstAvailableDateByDefault(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	recorder := httptest.NewRecorder()

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	location, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}
	expected := time.Now().In(location).AddDate(0, 0, 1)
	for expected.Weekday() != time.Monday {
		expected = expected.AddDate(0, 0, 1)
	}
	want := `aria-label="` + expected.Format("Monday, January 2, 2006") + `" aria-current="date"`
	if !strings.Contains(recorder.Body.String(), want) {
		t.Fatalf("booking page did not select first available date %q: %s", want, recorder.Body.String())
	}
}

func TestPublicBookingPagePrefillsInviteeDetailsFromQuery(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call?date=2026-06-29&name=Ada+Lovelace&email=ada%40example.com&phone=%2B48123456789&a1=Enterprise+tier", nil)

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{`value="Ada Lovelace"`, `value="ada@example.com"`, `value="+48123456789"`, `>Enterprise tier</textarea>`} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("booking page missing prefilled value %q: %s", want, recorder.Body.String())
		}
	}
}

func TestPublicPaidBookingPageShowsManualPaymentCopy(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{paidEventConfig()}}
	recorder := httptest.NewRecorder()

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call?view=month&date=2026-06-29", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Payment required: 50.00 PLN", "paid-booking-steps", "How payment works", "Choose a time and submit your details to hold it.", "Follow the host's instructions and add your payment reference in Manage booking.", "The host verifies payment and confirms the booking.", "Submitting creates a temporary hold.", "Complete payment, add your reference in Manage booking", "Payment instructions", "Send a bank transfer to ACME before the hold expires.", "Hold time for payment"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("paid booking page missing %q: %s", want, recorder.Body.String())
		}
	}
}

func TestBookingNoSlotPartialsSuggestNextStep(t *testing.T) {
	var dayBody bytes.Buffer
	if err := BookingSlotsPartial(SlotSelector{Date: "2026-06-29"}).Render(t.Context(), &dayBody); err != nil {
		t.Fatalf("render day slots: %v", err)
	}
	for _, want := range []string{"No open slots on this date", "Choose another available date"} {
		if !strings.Contains(dayBody.String(), want) {
			t.Fatalf("day slots missing %q: %s", want, dayBody.String())
		}
	}

	var weekBody bytes.Buffer
	week := WeekCalendar{Days: []WeekDay{{Weekday: "Mon", DayNumber: "22"}}}
	if err := BookingWeekPartial(week).Render(t.Context(), &weekBody); err != nil {
		t.Fatalf("render week slots: %v", err)
	}
	for _, want := range []string{"No open slots", "Try another week", "choose a different available day"} {
		if !strings.Contains(weekBody.String(), want) {
			t.Fatalf("week slots missing %q: %s", want, weekBody.String())
		}
	}
}

func TestPublicBookingFormMissingSelectedTimeRendersBookingPageErrorAndPreservesFields(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	form := url.Values{}
	form.Set("customer_name", "Ada Lovelace")
	form.Set("customer_email", "ada@example.com")
	form.Set("customer_phone", "+48123")
	form.Set("customer_notes", "Please send notes")
	form.Add("guest_email", "grace@example.com")
	request := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/book", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	assertPublicBookingErrorPage(t, recorder.Body.String(), "Choose an available time and try again.")
	for _, want := range []string{`value="Ada Lovelace"`, `value="ada@example.com"`, `value="+48123"`, "Please send notes", `value="grace@example.com"`} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("error page did not preserve %q: %s", want, recorder.Body.String())
		}
	}
}

func TestPublicBookingFormInvalidCustomerFieldsRendersBookingPageError(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	form := url.Values{}
	form.Set("start_at", "2026-06-29T09:00:00+02:00")
	form.Set("customer_email", "ada@example.com")
	request := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/book", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	assertPublicBookingErrorPage(t, recorder.Body.String(), "customer name is required")
	if !strings.Contains(recorder.Body.String(), `value="ada@example.com"`) {
		t.Fatalf("error page did not preserve email: %s", recorder.Body.String())
	}
}

func TestPublicBookingFormTakenSlotRendersBookingPageConflictAndPreservesFields(t *testing.T) {
	repo := &fakeRepository{
		events:  []booking.EventConfig{validEventConfig()},
		saveErr: fmt.Errorf("booking overlaps existing booking"),
	}
	form := url.Values{}
	form.Set("start_at", futureBookingMonday(t).Add(9*time.Hour).Format(time.RFC3339))
	form.Set("customer_name", "Ada Lovelace")
	form.Set("customer_email", "ada@example.com")
	form.Set("customer_notes", "Keep me posted")
	request := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/book", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	assertPublicBookingErrorPage(t, recorder.Body.String(), "That time was just taken or is no longer available")
	for _, want := range []string{`value="Ada Lovelace"`, `value="ada@example.com"`, "Keep me posted"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("error page did not preserve %q: %s", want, recorder.Body.String())
		}
	}
}

func assertPublicBookingErrorPage(t *testing.T, body, message string) {
	t.Helper()
	for _, want := range []string{"<!doctype html>", "booking-shell", "Confirm booking", `x-data="bookingFlow(true)"`, message} {
		if !strings.Contains(body, want) {
			t.Fatalf("booking error page missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "http.Error") {
		t.Fatalf("booking error page contains raw error marker: %s", body)
	}
}

func TestPublicBookingMonthStartsMonday(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	handler := NewPublicBookingHandler(repo, nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/calendar-month?date=2026-06-29", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	firstMonday := strings.Index(body, `aria-label="Monday, June 1, 2026"`)
	firstSunday := strings.Index(body, `aria-label="Sunday, June 7, 2026"`)
	if firstMonday < 0 || firstSunday < 0 || firstMonday > firstSunday {
		t.Fatalf("month calendar is not Monday-first: %s", body)
	}
}

func TestPublicBookingWeekStartsMondayAndUsesCompactSlots(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	handler := NewPublicBookingHandler(repo, nil)
	recorder := httptest.NewRecorder()
	bookingDate := futureBookingMonday(t)

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/calendar-week?date="+bookingDate.Format("2006-01-02"), nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	firstMonday := strings.Index(body, fmt.Sprintf("<h3>Mon <span>%d</span></h3>", bookingDate.Day()))
	firstSunday := strings.Index(body, fmt.Sprintf("<h3>Sun <span>%d</span></h3>", bookingDate.AddDate(0, 0, 6).Day()))
	if firstMonday < 0 || firstSunday < 0 || firstMonday > firstSunday {
		t.Fatalf("week calendar is not Monday-first: %s", body)
	}
	for _, want := range []string{"calendar-nav-suffix", "compact-slot", "compact-slot-state", "Selected", "09:00"} {
		if !strings.Contains(body, want) {
			t.Fatalf("week calendar missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "week-slot-option") {
		t.Fatalf("week calendar still uses full slot row styles: %s", body)
	}
}

func TestPublicBookingCalendarPartials(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	handler := NewPublicBookingHandler(repo, nil)
	bookingDate := futureBookingMonday(t).Format("2006-01-02")

	month := httptest.NewRecorder()
	handler.ServeHTTP(month, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/calendar-month?date=2026-06-29", nil))
	if month.Code != http.StatusOK {
		t.Fatalf("month status = %d, body %s", month.Code, month.Body.String())
	}
	if strings.Contains(month.Body.String(), "<!doctype html>") || !strings.Contains(month.Body.String(), "month-grid") {
		t.Fatalf("month partial = %s", month.Body.String())
	}

	week := httptest.NewRecorder()
	handler.ServeHTTP(week, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/calendar-week?date="+bookingDate, nil))
	if week.Code != http.StatusOK {
		t.Fatalf("week status = %d, body %s", week.Code, week.Body.String())
	}
	if strings.Contains(week.Body.String(), "<!doctype html>") || !strings.Contains(week.Body.String(), "week-grid") || !strings.Contains(week.Body.String(), "09:00") {
		t.Fatalf("week partial = %s", week.Body.String())
	}
}

func TestPublicBookingDateOnlyQueriesUseEventTimezone(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}
	date := time.Now().In(location).AddDate(0, 0, 14)
	for date.Weekday() != time.Monday {
		date = date.AddDate(0, 0, 1)
	}
	dateText := date.Format("2006-01-02")
	config := validEventConfig()
	config.Timezone = location.String()
	repo := &fakeRepository{events: []booking.EventConfig{config}}
	handler := NewPublicBookingHandler(repo, nil)

	for _, path := range []string{
		"/pages/sales/events/intro-call?date=" + dateText,
		"/pages/sales/events/intro-call/calendar-week?date=" + dateText,
		"/pages/sales/events/intro-call/booking-slots?date=" + dateText,
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body %s", path, recorder.Code, recorder.Body.String())
		}
		if !strings.Contains(recorder.Body.String(), "09:00") {
			t.Fatalf("GET %s missing Monday slots in New York: %s", path, recorder.Body.String())
		}
	}
}

func TestBuildMonthCalendarLoadsBusyWindowsOnceForGrid(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	date := time.Date(2026, time.June, 22, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.June, 1, 8, 0, 0, 0, time.UTC)

	month := buildMonthCalendar(repo, validEventConfig(), date, now, "/pages/sales/events/intro-call")

	if len(month.Days) != 42 {
		t.Fatalf("month days = %d, want 42", len(month.Days))
	}
	if repo.busyWindowCalls != 1 {
		t.Fatalf("BusyWindowsForHost calls = %d, want 1", repo.busyWindowCalls)
	}
}

func TestBuildWeekCalendarLoadsBusyWindowsOnceForGrid(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	date := time.Date(2026, time.June, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.June, 1, 8, 0, 0, 0, time.UTC)

	week := buildWeekCalendar(repo, validEventConfig(), date, now, "/pages/sales/events/intro-call")

	if len(week.Days) != 7 {
		t.Fatalf("week days = %d, want 7", len(week.Days))
	}
	if repo.busyWindowCalls != 1 {
		t.Fatalf("BusyWindowsForHost calls = %d, want 1", repo.busyWindowCalls)
	}
}

func TestBookingCalendarAjaxPreservesCustomerFields(t *testing.T) {
	js, err := os.ReadFile("assets/workspace.js")
	if err != nil {
		t.Fatalf("read workspace.js: %v", err)
	}
	body := string(js)
	for _, want := range []string{"customerFields", "customer_name", "customer_email", "customer_phone", "input.value = value", "htmx:beforeRequest", "globalViewTransitions", "window.bookingFlow"} {
		if !strings.Contains(body, want) {
			t.Fatalf("workspace.js missing %q preservation behavior: %s", want, body)
		}
	}
}

func TestBookingCalendarLocalizesSlotsToBrowserTimezone(t *testing.T) {
	js, err := os.ReadFile("assets/workspace.js")
	if err != nil {
		t.Fatalf("read workspace.js: %v", err)
	}
	body := string(js)
	for _, want := range []string{"resolvedOptions().timeZone", "localizeBookingTimes", "data-slot-start", "data-slot-end", "data-booking-timezone"} {
		if !strings.Contains(body, want) {
			t.Fatalf("workspace.js missing %q timezone behavior: %s", want, body)
		}
	}
}

func TestHandlerCreatesEventConfigAndRedirects(t *testing.T) {
	repo := &fakeRepository{}
	handler := NewHandler(repo)
	recorder := httptest.NewRecorder()
	form := validEventForm()
	form.Set("location", "Room 4 or https://meet.example.com/intro")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "host_current"}))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if recorder.Header().Get("Location") != "/app/pages/sales/workspace" {
		t.Fatalf("Location = %q", recorder.Header().Get("Location"))
	}
	if len(repo.events) != 1 {
		t.Fatalf("saved %d events, want 1", len(repo.events))
	}
	saved := repo.events[0]
	if saved.PageSlug != "sales" || saved.Slug != "demo-event" || saved.HostUserUID != "host_current" || saved.Location != "Room 4 or https://meet.example.com/intro" || len(saved.Availability) != 1 {
		t.Fatalf("saved config = %#v", saved)
	}
}

func TestHandlerEditLoadsAndUpdatesPaidFields(t *testing.T) {
	config := validEventConfig()
	config.Paid = true
	config.PriceCents = 2500
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	config.PaymentInstructions = "Old transfer details"
	repo := &fakeRepository{events: []booking.EventConfig{config}}
	handler := NewHandler(repo)

	editRecorder := httptest.NewRecorder()
	handler.ServeHTTP(editRecorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace/events/intro-call/edit", nil))
	if editRecorder.Code != http.StatusOK {
		t.Fatalf("edit status = %d, body %s", editRecorder.Code, editRecorder.Body.String())
	}
	if !strings.Contains(editRecorder.Body.String(), "checked") || !strings.Contains(editRecorder.Body.String(), "2500") || !strings.Contains(editRecorder.Body.String(), "PLN") || !strings.Contains(editRecorder.Body.String(), "Old transfer details") {
		t.Fatalf("edit body missing paid fields: %s", editRecorder.Body.String())
	}
	for _, want := range []string{`x-data="{ paid: false }"`, `x-init="paid = $refs.paid.checked"`, `x-model="paid"`, `x-show="paid"`} {
		if !strings.Contains(editRecorder.Body.String(), want) {
			t.Fatalf("edit body missing Alpine paid-field enhancement %q: %s", want, editRecorder.Body.String())
		}
	}

	form := validEventForm()
	form.Set("name", "Paid Intro")
	form.Set("paid", "1")
	form.Set("price_cents", "5000")
	form.Set("currency", "EUR")
	form.Set("payment_ttl_minutes", "30")
	form.Set("payment_instructions", "New bank transfer instructions")
	updateRecorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events/intro-call", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	handler.ServeHTTP(updateRecorder, request)

	if updateRecorder.Code != http.StatusSeeOther {
		t.Fatalf("update status = %d, body %s", updateRecorder.Code, updateRecorder.Body.String())
	}
	saved, err := repo.LoadEventConfigByPageSlug("sales", "intro-call")
	if err != nil {
		t.Fatalf("LoadEventConfigByPageSlug returned error: %v", err)
	}
	if saved.Slug != "intro-call" || !saved.Paid || saved.PriceCents != 5000 || saved.Currency != "EUR" || saved.PaymentTTL != 30*time.Minute || saved.PaymentInstructions != "New bank transfer instructions" || saved.Name != "Paid Intro" {
		t.Fatalf("saved paid config = %#v", saved)
	}
}

func TestHandlerEditPreservesExistingHost(t *testing.T) {
	config := validEventConfig()
	config.HostUserUID = "original_host"
	repo := &fakeRepository{events: []booking.EventConfig{config}}
	form := validEventForm()
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events/intro-call", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "editing_user"}))
	recorder := httptest.NewRecorder()

	NewHandler(repo).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if repo.events[0].HostUserUID != "original_host" {
		t.Fatalf("HostUserUID = %q, want original_host", repo.events[0].HostUserUID)
	}
}

func TestHandlerCreateExistingSlugReturnsConflictWithoutOverwrite(t *testing.T) {
	existing := validEventConfig()
	repo := &fakeRepository{events: []booking.EventConfig{existing}}
	form := validEventForm()
	form.Set("name", "Intro Call")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewHandler(repo).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "event slug already exists") {
		t.Fatalf("body missing friendly conflict: %s", recorder.Body.String())
	}
	if len(repo.events) != 1 || repo.events[0].Name != existing.Name || repo.events[0].HostUserUID != existing.HostUserUID {
		t.Fatalf("events = %#v, existing event was overwritten", repo.events)
	}
}

func TestHandlerParsesMultipleAvailabilityRanges(t *testing.T) {
	repo := &fakeRepository{}
	handler := NewHandler(repo)
	form := validEventForm()
	form.Add("availability_weekday", "Monday")
	form.Add("availability_start", "13:00")
	form.Add("availability_end", "15:00")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.events) != 1 || len(repo.events[0].Availability) != 2 {
		t.Fatalf("saved events = %#v", repo.events)
	}
}

func TestHandlerRejectsOverlappingAvailabilityRanges(t *testing.T) {
	repo := &fakeRepository{}
	handler := NewHandler(repo)
	form := validEventForm()
	form.Add("availability_weekday", "Monday")
	form.Add("availability_start", "09:30")
	form.Add("availability_end", "11:00")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "availability ranges overlap on Monday") {
		t.Fatalf("body missing overlap error: %s", recorder.Body.String())
	}
}

func TestHandlerRejectsInvalidTimezone(t *testing.T) {
	repo := &fakeRepository{}
	handler := NewHandler(repo)
	form := validEventForm()
	form.Set("timezone", "No/Such_Zone")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "timezone is invalid") {
		t.Fatalf("body missing timezone error: %s", recorder.Body.String())
	}
}

func TestHandlerInvalidEventFormReturnsBadRequestWithError(t *testing.T) {
	repo := &fakeRepository{}
	handler := NewHandler(repo)
	form := validEventForm()
	form.Set("duration_minutes", "nope")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "duration_minutes must be a whole number") {
		t.Fatalf("body missing validation error: %s", recorder.Body.String())
	}
}

func TestBookingSuccessPendingPaymentDoesNotExposeSelfConfirmAction(t *testing.T) {
	success := NewBookingSuccess(booking.Booking{
		UID:               "uid_1",
		ManageToken:       "manage_token",
		PageSlug:          "sales",
		EventSlug:         "intro-call",
		CustomerName:      "Ada Lovelace",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_123",
		ExpiresAt:         time.Date(2026, time.January, 12, 8, 45, 0, 0, time.UTC),
		Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}, booking.EventConfig{PaymentInstructions: "Send a bank transfer to ACME before the hold expires."})
	if success.CheckoutURL != "" {
		t.Fatalf("CheckoutURL = %q, want empty", success.CheckoutURL)
	}

	var body bytes.Buffer
	if err := BookingSuccessPage(success).Render(t.Context(), &body); err != nil {
		t.Fatalf("render success page: %v", err)
	}
	if strings.Contains(body.String(), "/payments/manual/") || strings.Contains(body.String(), "Confirm manual payment") {
		t.Fatalf("success page exposes self-confirm action: %s", body.String())
	}
	for _, want := range []string{"Your time is held", "we are holding 2026-01-12 09:00-09:30 while your manual payment is pending", "This booking is for intro-call with Sales.", "Payment status: Waiting for host confirmation", "Use Manage booking to add or update your payment reference for the host", "host or admin will confirm your payment manually", "booking is fully confirmed", "Please complete payment before 2026-01-12 08:45", "Payment instructions", "Send a bank transfer to ACME before the hold expires.", "Questions? Reply to your booking email or use the contact details the host shared with you.", `/bookings/uid_1/manage?token=manage_token`, "Manage booking", `/pages/sales/events/intro-call`, "Book another time"} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("success page missing %q: %s", want, body.String())
		}
	}
	if strings.Contains(body.String(), "You're booked") {
		t.Fatalf("pending paid success page should not say booked: %s", body.String())
	}
}

func TestBookingSuccessConfirmedStillSaysBooked(t *testing.T) {
	success := NewBookingSuccess(booking.Booking{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusNone,
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}, booking.EventConfig{})

	var body bytes.Buffer
	if err := BookingSuccessPage(success).Render(t.Context(), &body); err != nil {
		t.Fatalf("render success page: %v", err)
	}
	if !strings.Contains(body.String(), "You're booked") {
		t.Fatalf("confirmed success page missing booked wording: %s", body.String())
	}
	for _, notWant := range []string{"No payment required", "Payment status", "payment:"} {
		if strings.Contains(body.String(), notWant) {
			t.Fatalf("confirmed free success page includes payment text %q: %s", notWant, body.String())
		}
	}
}

func TestBookingSuccessConfirmedPaidExplainsHostPayment(t *testing.T) {
	success := NewBookingSuccess(booking.Booking{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusPaid,
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}, booking.EventConfig{})

	var body bytes.Buffer
	if err := BookingSuccessPage(success).Render(t.Context(), &body); err != nil {
		t.Fatalf("render success page: %v", err)
	}
	for _, want := range []string{"Your booking is confirmed", "paid booking is confirmed", "Payment status: Confirmed/paid", "host has confirmed payment"} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("confirmed paid success page missing %q: %s", want, body.String())
		}
	}
}

func TestBookingCancelPageShowsBookAnotherAfterCancellation(t *testing.T) {
	page := NewBookingCancelPage(booking.Booking{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusCancelled,
		PaymentStatus: booking.PaymentStatusNone,
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}, "manage_token", true)

	var body bytes.Buffer
	if err := BookingCancelPageView(page).Render(t.Context(), &body); err != nil {
		t.Fatalf("render cancel page: %v", err)
	}
	for _, want := range []string{"Your booking is cancelled", "This booking is for intro-call with Sales.", "No further action is needed for this booking.", "Book another time", `/pages/sales/events/intro-call`} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("cancel page missing %q: %s", want, body.String())
		}
	}
}

func TestBookingManagePendingPaymentShowsHeldWording(t *testing.T) {
	page := NewBookingCancelPage(booking.Booking{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusPending,
		PaymentStatus: booking.PaymentStatusPending,
		ExpiresAt:     time.Date(2026, time.January, 12, 8, 45, 0, 0, time.UTC),
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}, "manage_token", false)

	var body bytes.Buffer
	if err := BookingCancelPageView(page).Render(t.Context(), &body); err != nil {
		t.Fatalf("render manage page: %v", err)
	}
	for _, want := range []string{"Your time is held", "we are holding 2026-01-12 09:00-09:30 while your manual payment is pending", "This booking is for intro-call with Sales.", "Status: Pending hold / payment: Waiting for host confirmation", "Payment deadline: 2026-01-12 08:45", "host can confirm payment until this hold expires", "Pending paid holds are only reserved until the payment deadline", "Questions? Reply to your booking email", "Payment reference or note", "Share the transfer title, reference number, or note requested in the payment instructions"} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("manage page missing %q: %s", want, body.String())
		}
	}
	if strings.Contains(body.String(), "your booking is scheduled") {
		t.Fatalf("pending paid manage page should not say scheduled: %s", body.String())
	}
}

func TestBookingManageExpiredPaymentHoldShowsBookAnother(t *testing.T) {
	page := NewBookingCancelPage(booking.Booking{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusExpired,
		PaymentStatus: booking.PaymentStatusPending,
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}, "manage_token", false)

	var body bytes.Buffer
	if err := BookingCancelPageView(page).Render(t.Context(), &body); err != nil {
		t.Fatalf("render manage page: %v", err)
	}
	for _, want := range []string{"Hold expired", "this time is no longer reserved", "Book another time", `/pages/sales/events/intro-call`} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("expired manage page missing %q: %s", want, body.String())
		}
	}
	for _, notWant := range []string{"Reschedule", "Cancel this booking", "your booking is scheduled"} {
		if strings.Contains(body.String(), notWant) {
			t.Fatalf("expired manage page should not include %q: %s", notWant, body.String())
		}
	}
}

func TestBookingSuccessRouteShowsExpiredStateAfterHoldExpiry(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{paidEventConfig()},
		bookings: []booking.Booking{{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			CustomerName:      "Ada Lovelace",
			Status:            booking.BookingStatusPending,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_123",
			ExpiresAt:         start.Add(-15 * time.Minute),
			Start:             start,
			End:               start.Add(30 * time.Minute),
		}},
	}
	recorder := httptest.NewRecorder()

	NewPublicBookingHandler(repo, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/bookings/uid_1/success?token=manage_token", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Booking Expired", "Hold expired", "this time is no longer reserved", "Payment status: Waiting for host confirmation", "Book another time", `/pages/sales/events/intro-call`} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("success page missing %q: %s", want, recorder.Body.String())
		}
	}
	for _, notWant := range []string{"You're booked", "Manage booking", "Payment instructions", "Please complete payment before", "payment is pending"} {
		if strings.Contains(recorder.Body.String(), notWant) {
			t.Fatalf("success page should not include %q after expiry: %s", notWant, recorder.Body.String())
		}
	}
}

func TestWorkspaceConfirmPaymentSendsCustomerAndHostNotifications(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		events: []booking.EventConfig{{
			PageSlug:       "sales",
			Slug:           "intro-call",
			Name:           "Intro Call",
			HostUserUID:    "host_uid",
			OrganizerEmail: "host@example.com",
		}},
		hostEmails: map[string]string{"host_uid": "host@example.com"},
		bookings: []booking.Booking{{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			Status:            booking.BookingStatusPending,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_123",
			PaymentReference:  "transfer ABC-123",
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			Start:             start,
			End:               start.Add(30 * time.Minute),
			ExpiresAt:         time.Now().UTC().Add(time.Hour),
		}},
	}
	sender := &webuiRecordingSender{}
	notifier := email.NewNotifier(sender, nil)
	req := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/uid_1/confirm-payment", nil)
	req = req.WithContext(auth.WithCurrentUser(req.Context(), auth.CurrentUser{UID: "admin_uid", Email: "admin@example.com"}))
	recorder := httptest.NewRecorder()

	NewHandlerWithNotifier(repo, &notifier, "https://meet.example.com").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if len(sender.messages) != 2 {
		t.Fatalf("sent messages = %d, want customer and host messages", len(sender.messages))
	}
	if sender.messages[0].To[0] != "ada@example.com" || !strings.Contains(sender.messages[0].TextBody, "Payment confirmed. Your booking is confirmed/paid.") {
		t.Fatalf("customer message = %#v, want payment received confirmation", sender.messages[0])
	}
	if sender.messages[1].To[0] != "host@example.com" || sender.messages[1].Subject != "Booking confirmed/paid: Intro Call" || !strings.Contains(sender.messages[1].TextBody, "Payment reference: transfer ABC-123") {
		t.Fatalf("host message = %#v, want payment-confirmed notification", sender.messages[1])
	}
	if repo.bookings[0].Status != booking.BookingStatusConfirmed || repo.bookings[0].PaymentStatus != booking.PaymentStatusPaid || repo.bookings[0].ConfirmedBy != "admin_uid" {
		t.Fatalf("booking = %#v, want confirmed by admin", repo.bookings[0])
	}
}

type webuiRecordingSender struct {
	messages []email.Message
}

func (s *webuiRecordingSender) Send(_ context.Context, msg email.Message) error {
	s.messages = append(s.messages, msg)
	return nil
}

type fakeRepository struct {
	events          []booking.EventConfig
	pages           []auth.ManagedPage
	busy            []booking.TimeRange
	bookings        []booking.Booking
	paymentEvents   map[string][]booking.PaymentEvent
	saveErr         error
	calendarSources []calendar.Source
	savedForHost    map[string][]calendar.Source
	replacedBusy    []calendar.BusyWindow
	replacedSources []string
	busyWindowCalls int
	hostEmails      map[string]string
}

func (r *fakeRepository) ListPagesWithMembers() ([]auth.ManagedPage, error) {
	return r.pages, nil
}

func (r *fakeRepository) ListEventConfigsByPageSlug(pageSlug string) ([]booking.EventConfig, error) {
	configs := make([]booking.EventConfig, 0, len(r.events))
	for _, config := range r.events {
		if config.PageSlug == pageSlug {
			configs = append(configs, config)
		}
	}

	return configs, nil
}

func (r *fakeRepository) BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]booking.TimeRange, error) {
	r.busyWindowCalls++
	return r.busy, nil
}

func (r *fakeRepository) BusyWindows(start, end time.Time) ([]booking.TimeRange, error) {
	return r.busy, nil
}

func (r *fakeRepository) SaveBooking(b booking.Booking) error {
	if r.saveErr != nil {
		return r.saveErr
	}
	r.bookings = append(r.bookings, b)
	return nil
}

func (r *fakeRepository) RescheduleBooking(uid, manageToken string, start, end time.Time) (booking.Booking, error) {
	for i := range r.bookings {
		if r.bookings[i].UID == uid && r.bookings[i].ManageToken == manageToken {
			r.bookings[i].Start = start
			r.bookings[i].End = end
			r.bookings[i].Sequence++
			return r.bookings[i], nil
		}
	}
	return booking.Booking{}, errEventNotFound{}
}

func (r *fakeRepository) UpdatePaymentReference(uid, manageToken, reference string, now time.Time) (booking.Booking, error) {
	for i := range r.bookings {
		if r.bookings[i].UID == uid && r.bookings[i].ManageToken == manageToken {
			if r.bookings[i].Status != booking.BookingStatusPending || r.bookings[i].PaymentStatus != booking.PaymentStatusPending || (!r.bookings[i].ExpiresAt.IsZero() && !r.bookings[i].ExpiresAt.After(now)) {
				return booking.Booking{}, fmt.Errorf("booking cannot accept payment reference")
			}
			r.bookings[i].PaymentReference = strings.TrimSpace(reference)
			return r.bookings[i], nil
		}
	}
	return booking.Booking{}, errEventNotFound{}
}

func (r *fakeRepository) LoadBookingByUIDAndManageToken(uid, manageToken string) (booking.Booking, error) {
	for _, b := range r.bookings {
		if b.UID == uid && b.ManageToken == manageToken {
			return b, nil
		}
	}
	return booking.Booking{}, errEventNotFound{}
}

func (r *fakeRepository) LoadBookingByUID(uid string) (booking.Booking, error) {
	for _, b := range r.bookings {
		if b.UID == uid {
			return b, nil
		}
	}
	return booking.Booking{}, errEventNotFound{}
}

func (r *fakeRepository) LoadUserEmailByUID(uid string) (string, error) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return "", errEventNotFound{}
	}
	if r.hostEmails == nil {
		return uid + "@gomeet.local", nil
	}
	emailAddress := strings.TrimSpace(r.hostEmails[uid])
	if emailAddress == "" {
		return "", errEventNotFound{}
	}
	return emailAddress, nil
}

func (r *fakeRepository) ForceCancelBooking(uid, actorUID, actorEmail string) error {
	for i := range r.bookings {
		if r.bookings[i].UID == uid {
			r.bookings[i].Status = booking.BookingStatusCancelled
			r.bookings[i].Sequence++
			return nil
		}
	}
	return errEventNotFound{}
}

func (r *fakeRepository) ConfirmPaidBooking(providerID string, paidAt time.Time, actorUID, actorEmail string) (booking.Booking, error) {
	for i := range r.bookings {
		if r.bookings[i].PaymentProviderID == providerID {
			if r.bookings[i].Status != booking.BookingStatusPending || r.bookings[i].PaymentStatus != booking.PaymentStatusPending || (!r.bookings[i].ExpiresAt.IsZero() && !r.bookings[i].ExpiresAt.After(paidAt)) {
				return booking.Booking{}, errEventNotFound{}
			}
			r.bookings[i].Status = booking.BookingStatusConfirmed
			r.bookings[i].PaymentStatus = booking.PaymentStatusPaid
			r.bookings[i].PaidAt = paidAt
			r.bookings[i].ConfirmedAt = paidAt
			r.bookings[i].ConfirmedBy = strings.TrimSpace(actorUID)
			return r.bookings[i], nil
		}
	}
	return booking.Booking{}, errEventNotFound{}
}

func (r *fakeRepository) LoadPaymentEventsForBooking(bookingUID string) ([]booking.PaymentEvent, error) {
	if r.paymentEvents == nil {
		return nil, nil
	}
	return r.paymentEvents[bookingUID], nil
}

func (r *fakeRepository) ExpirePendingPaidBookings(now time.Time) (int64, error) {
	var count int64
	for i := range r.bookings {
		b := r.bookings[i]
		if b.Status == booking.BookingStatusPending && b.PaymentStatus == booking.PaymentStatusPending && !b.ExpiresAt.IsZero() && !b.ExpiresAt.After(now) {
			r.bookings[i].Status = booking.BookingStatusExpired
			count++
		}
	}
	return count, nil
}

func (r *fakeRepository) ListBookingsForPage(pageSlug string, start, end time.Time) ([]booking.Booking, error) {
	bookings := make([]booking.Booking, 0, len(r.bookings))
	for _, b := range r.bookings {
		if b.PageSlug == pageSlug && b.Start.Before(end) && b.End.After(start) {
			bookings = append(bookings, b)
		}
	}
	return bookings, nil
}

func (r *fakeRepository) LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error) {
	for _, config := range r.events {
		if config.PageSlug == pageSlug && config.Slug == eventSlug {
			return config, nil
		}
	}

	return booking.EventConfig{}, errEventNotFound{}
}
func (r *fakeRepository) SaveEventConfig(config booking.EventConfig) error {
	for i, existing := range r.events {
		if existing.PageSlug == config.PageSlug && existing.Slug == config.Slug {
			r.events[i] = config
			return nil
		}
	}

	r.events = append(r.events, config)
	return nil
}

func (r *fakeRepository) CreateEventConfig(config booking.EventConfig) error {
	for _, existing := range r.events {
		if existing.PageSlug == config.PageSlug && existing.Slug == config.Slug {
			return fmt.Errorf("event slug already exists")
		}
	}
	r.events = append(r.events, config)
	return nil
}

func (r *fakeRepository) SaveCalendarSource(source calendar.Source) (calendar.Source, error) {
	if strings.TrimSpace(source.HostUserUID) == "" {
		source.HostUserUID = "system"
	}
	source.Name = strings.TrimSpace(source.Name)
	if source.Name == "" {
		return calendar.Source{}, fmt.Errorf("calendar source name is required")
	}
	if source.UID == "" {
		source.UID = source.HostUserUID + ":" + source.Name
	}
	if r.savedForHost == nil {
		r.savedForHost = make(map[string][]calendar.Source)
	}
	r.savedForHost[source.HostUserUID] = append(r.savedForHost[source.HostUserUID], source)
	for i, existing := range r.calendarSources {
		if existing.HostUserUID == source.HostUserUID && existing.Name == source.Name {
			r.calendarSources[i] = source
			return source, nil
		}
	}
	r.calendarSources = append(r.calendarSources, source)
	return source, nil
}

func (r *fakeRepository) SaveCalendarSyncResult(source calendar.Source) error {
	for i, existing := range r.calendarSources {
		if existing.HostUserUID == source.HostUserUID && existing.Name == source.Name {
			r.calendarSources[i].LastSyncAt = source.LastSyncAt
			r.calendarSources[i].LastSyncResult = source.LastSyncResult
			r.calendarSources[i].ImportedBusy = source.ImportedBusy
			return nil
		}
	}
	return nil
}

func (r *fakeRepository) ListCalendarSourcesForHost(hostUserUID string) ([]calendar.Source, error) {
	sources := make([]calendar.Source, 0, len(r.calendarSources))
	for _, source := range r.calendarSources {
		if source.HostUserUID == hostUserUID {
			sources = append(sources, source)
		}
	}
	return sources, nil
}

func (r *fakeRepository) ReplaceCalendarBusyWindows(source calendar.Source, busy []calendar.BusyWindow) error {
	r.replacedBusy = append([]calendar.BusyWindow(nil), busy...)
	r.replacedSources = append(r.replacedSources, source.Name)
	for i, existing := range r.calendarSources {
		if existing.HostUserUID == source.HostUserUID && existing.Name == source.Name {
			r.calendarSources[i].LastSyncAt = time.Now().UTC()
			r.calendarSources[i].LastSyncResult = fmt.Sprintf("Imported %d busy windows.", len(busy))
			r.calendarSources[i].ImportedBusy = len(busy)
		}
	}
	for _, window := range busy {
		r.busy = append(r.busy, booking.TimeRange{Start: window.Start, End: window.End})
	}
	return nil
}

type fakeCalendarClient struct {
	data    []byte
	err     error
	fetched *[]string
}

func (c fakeCalendarClient) FetchCalendar(ctx context.Context, source calendar.Source) ([]byte, error) {
	if c.fetched != nil {
		*c.fetched = append(*c.fetched, source.Name)
	}
	if c.err != nil {
		return nil, c.err
	}
	return c.data, nil
}

func testICal(start time.Time) string {
	end := start.Add(30 * time.Minute)
	return "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:busy-1\nSUMMARY:Busy\nDTSTART:" + start.UTC().Format("20060102T150405Z") + "\nDTEND:" + end.UTC().Format("20060102T150405Z") + "\nEND:VEVENT\nEND:VCALENDAR\n"
}

func testRecurringICal(start time.Time) string {
	end := start.Add(30 * time.Minute)
	return "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:busy-recurring\nSUMMARY:Busy\nDTSTART:" + start.UTC().Format("20060102T150405Z") + "\nDTEND:" + end.UTC().Format("20060102T150405Z") + "\nRRULE:FREQ=DAILY;COUNT=3\nEND:VEVENT\nEND:VCALENDAR\n"
}

func futureBookingMonday(t *testing.T) time.Time {
	t.Helper()
	location, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}

	date := time.Now().In(location).AddDate(0, 0, 14)
	for date.Weekday() != time.Monday {
		date = date.AddDate(0, 0, 1)
	}
	return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, location)
}

type errEventNotFound struct{}

func (errEventNotFound) Error() string { return "event config not found" }

func validEventConfig() booking.EventConfig {
	return booking.EventConfig{
		PageSlug:       "sales",
		HostUserUID:    "host_a",
		OrganizerEmail: "host@example.com",
		Slug:           "intro-call",
		Name:           "Sales Intro",
		Timezone:       "Europe/Warsaw",
		Duration:       30 * time.Minute,
		SlotInterval:   30 * time.Minute,
		MaxFuture:      30 * 24 * time.Hour,
		Availability:   []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}},
	}
}

func paidEventConfig() booking.EventConfig {
	config := validEventConfig()
	config.Name = "Paid Sales Intro"
	config.Location = "Room 4 or https://meet.example.com/intro"
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 30 * time.Minute
	config.PaymentInstructions = "Send a bank transfer to ACME before the hold expires."
	return config
}

func workspaceBooking(uid string, start time.Time, paymentStatus string) booking.Booking {
	return booking.Booking{
		UID:           uid,
		PageSlug:      "sales",
		EventSlug:     "intro-call",
		CustomerName:  uid,
		Start:         start,
		End:           start.Add(30 * time.Minute),
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: paymentStatus,
	}
}

func scheduledUIDs(bookings []ScheduledBooking) []string {
	uids := make([]string, 0, len(bookings))
	for _, b := range bookings {
		uids = append(uids, b.UID)
	}
	return uids
}

func onboardingItem(items []OnboardingChecklistItem, label string) (OnboardingChecklistItem, bool) {
	for _, item := range items {
		if item.Label == label {
			return item, true
		}
	}
	return OnboardingChecklistItem{}, false
}

func validEventForm() url.Values {
	form := url.Values{}
	form.Set("name", "Demo Event")
	form.Set("timezone", "Europe/Warsaw")
	form.Set("duration_minutes", "30")
	form.Set("slot_interval_minutes", "30")
	form.Set("buffer_before_minutes", "0")
	form.Set("buffer_after_minutes", "0")
	form.Set("min_notice_minutes", "0")
	form.Set("max_future_minutes", "43200")
	form.Set("price_cents", "")
	form.Set("currency", "")
	form.Set("payment_ttl_minutes", "")
	form.Set("payment_instructions", "")
	form.Add("availability_weekday", "Monday")
	form.Add("availability_start", "09:00")
	form.Add("availability_end", "10:00")
	return form
}
