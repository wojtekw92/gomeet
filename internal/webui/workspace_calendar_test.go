package webui

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"gomeet/internal/booking"
)

func TestBuildScheduledDaysUsesCalendarShapes(t *testing.T) {
	location := time.FixedZone("test", 2*60*60)
	date := time.Date(2026, time.July, 29, 0, 0, 0, 0, location)
	now := time.Date(2026, time.July, 25, 12, 0, 0, 0, location)
	meetings := []ScheduledBooking{
		{UID: "first", Date: "2026-07-29", Customer: "Ada"},
		{UID: "second", Date: "2026-07-29", Customer: "Grace"},
		{UID: "third", Date: "2026-08-03", Customer: "Katherine"},
	}

	upcoming := buildScheduledDays("upcoming", date, now, meetings)
	if len(upcoming) != 2 || len(upcoming[0].Meetings) != 2 || upcoming[1].Date != "2026-08-03" {
		t.Fatalf("upcoming days = %#v", upcoming)
	}

	week := buildScheduledDays("week", date, now, meetings)
	if len(week) != 7 || week[0].Weekday != "Mon" || week[2].Date != "2026-07-29" || len(week[2].Meetings) != 2 {
		t.Fatalf("week days = %#v", week)
	}

	month := buildScheduledDays("month", date, now, meetings)
	if len(month) != 42 || month[0].Weekday != "Mon" || month[0].Date != "2026-06-29" {
		t.Fatalf("month days = %#v", month)
	}
}

func TestWorkspaceScheduledTimezoneUsesUTCForMixedEventTimezones(t *testing.T) {
	configs := []booking.EventConfig{{Timezone: "Europe/Warsaw"}, {Timezone: "America/New_York"}}
	if got := workspaceScheduledTimezone(configs); got != "UTC" {
		t.Fatalf("workspaceScheduledTimezone = %q, want UTC", got)
	}
	if got := workspaceScheduledTimezone(configs[:1]); got != "Europe/Warsaw" {
		t.Fatalf("single workspaceScheduledTimezone = %q, want Europe/Warsaw", got)
	}
}

func TestAvailabilityDaysDoNotAddPhantomRanges(t *testing.T) {
	days := availabilityDays([]AvailabilityFormRow{{Weekday: "Monday", Start: "09:00", End: "17:00"}})
	if !days[0].Enabled || len(days[0].Rows) != 1 {
		t.Fatalf("Monday = %#v, want one enabled range", days[0])
	}
	if days[1].Enabled || len(days[1].Rows) != 1 || days[1].Rows[0].Start != "" || days[1].Rows[0].End != "" {
		t.Fatalf("Tuesday = %#v, want one empty fallback row", days[1])
	}
}

func TestEventEditorRendersVisualAvailabilityControls(t *testing.T) {
	page := NewEventFormPage("sales", validEventConfig(), "/app/pages/sales/workspace/events/intro-call")
	var body bytes.Buffer
	if err := EventConfigFormPage(page).Render(t.Context(), &body); err != nil {
		t.Fatalf("render event editor: %v", err)
	}

	html := body.String()
	for _, want := range []string{`id="event-details"`, `id="scheduling-rules"`, `id="weekly-availability"`, `id="invitee-options"`, `type="time"`, `step="60"`, `data-availability-toggle`, `data-availability-summary`, `data-availability-calendar`, `data-availability-inspector`, `data-calendar-day="Monday"`, `data-availability-rail`, `data-preset-target="duration_minutes"`, `class="advanced-scheduling"`, `name="max_future_days"`, `min="0.0006944444444444445"`, `max="365"`, `step="any"`, `data-preset-value="365">1 year`, "Changes affect new bookings immediately."} {
		if !strings.Contains(html, want) {
			t.Fatalf("event editor missing %q: %s", want, html)
		}
	}
	if strings.Contains(html, "No limit") {
		t.Fatalf("event editor still renders No limit preset: %s", html)
	}
}

func TestEventEditorDisplaysLegacyUnlimitedAsOneYearAndPreservesSubDayBookingWindows(t *testing.T) {
	legacy := NewEventForm(booking.EventConfig{Slug: "legacy", MaxFuture: 0})
	if legacy.MaxFutureMinutes != "525600" || legacy.MaxFutureDays != "365" {
		t.Fatalf("legacy form = %#v", legacy)
	}
	legacyPage := NewEventFormPage("sales", booking.EventConfig{Slug: "legacy", MaxFuture: 0}, "/save")
	if legacyPage.Form.MaxFutureDays != "365" {
		t.Fatalf("legacy page form = %#v", legacyPage.Form)
	}

	subDay := NewEventFormPage("sales", booking.EventConfig{Slug: "short", MaxFuture: 90 * time.Minute}, "/save")
	if subDay.Form.MaxFutureDays != "0.0625" {
		t.Fatalf("sub-day form = %#v", subDay.Form)
	}
}

func TestBookingSlotsExposeInstantsForInviteeTimezoneFormatting(t *testing.T) {
	selector := SlotSelector{
		DateLabel: "Mon, 12 Jan",
		Timezone:  "Europe/Warsaw",
		Slots: []SlotOption{{
			StartAt:  "2026-01-12T09:00:00+01:00",
			EndAt:    "2026-01-12T09:30:00+01:00",
			Label:    "09:00",
			EndLabel: "09:30",
		}},
	}
	var body bytes.Buffer
	if err := BookingSlotsPartial(selector).Render(t.Context(), &body); err != nil {
		t.Fatalf("render booking slots: %v", err)
	}

	html := body.String()
	for _, want := range []string{
		`data-booking-timezone`,
		`data-slot-start="2026-01-12T09:00:00+01:00"`,
		`data-slot-end="2026-01-12T09:30:00+01:00"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("booking slots missing %q: %s", want, html)
		}
	}
}

func TestCompletedOnboardingCollapsesByDefault(t *testing.T) {
	items := []OnboardingChecklistItem{{Done: true}, {Done: true}, {Done: true}}
	if !onboardingComplete(items) {
		t.Fatal("completed onboarding should be recognized")
	}
	if got := onboardingProgress(items); got != "3 of 3 complete" {
		t.Fatalf("onboarding progress = %q", got)
	}
	items[1].Done = false
	if onboardingComplete(items) {
		t.Fatal("incomplete onboarding should stay open")
	}
}
