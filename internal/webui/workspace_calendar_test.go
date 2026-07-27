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
	for _, want := range []string{`id="event-details"`, `id="scheduling-rules"`, `id="weekly-availability"`, `id="invitee-options"`, `type="time"`, `step="60"`, `data-availability-toggle`, `data-availability-summary`, `data-availability-calendar`, `data-availability-inspector`, `data-calendar-day="Monday"`, `data-availability-rail`, `data-preset-target="duration_minutes"`, `class="advanced-scheduling"`, `name="max_future_days"`, `step="any"`, "Changes affect new bookings immediately."} {
		if !strings.Contains(html, want) {
			t.Fatalf("event editor missing %q: %s", want, html)
		}
	}
}

func TestEventEditorPreservesUnlimitedAndSubDayBookingWindows(t *testing.T) {
	unlimited := NewEventFormPage("sales", booking.EventConfig{Slug: "unlimited", MaxFuture: 0}, "/save")
	if unlimited.Form.MaxFutureDays != "0" {
		t.Fatalf("unlimited form = %#v", unlimited.Form)
	}

	subDay := NewEventFormPage("sales", booking.EventConfig{Slug: "short", MaxFuture: 90 * time.Minute}, "/save")
	if subDay.Form.MaxFutureDays != "0.0625" {
		t.Fatalf("sub-day form = %#v", subDay.Form)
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
