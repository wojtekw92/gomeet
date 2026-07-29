package booking

import (
	"strings"
	"testing"
	"time"
)

func TestEventConfigBuildsSlotRequest(t *testing.T) {
	now := time.Date(2026, time.January, 10, 8, 0, 0, 0, time.UTC)
	config := validEventConfig()

	req, err := config.SlotRequest(time.Date(2026, time.January, 12, 12, 0, 0, 0, time.UTC), now)
	if err != nil {
		t.Fatalf("SlotRequest returned error: %v", err)
	}

	if req.Timezone.String() != "Europe/Warsaw" {
		t.Fatalf("timezone = %s, want Europe/Warsaw", req.Timezone)
	}
	if req.Date.Format("2006-01-02") != "2026-01-12" {
		t.Fatalf("date = %s, want 2026-01-12", req.Date.Format("2006-01-02"))
	}
	if !req.MinNoticeUntil.Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("min notice = %s, want %s", req.MinNoticeUntil, now.Add(24*time.Hour))
	}
	if !req.MaxFutureUntil.Equal(now.Add(30 * 24 * time.Hour)) {
		t.Fatalf("max future = %s, want %s", req.MaxFutureUntil, now.Add(30*24*time.Hour))
	}
}

func TestMaxBookingHorizonIs365Days(t *testing.T) {
	if MaxBookingHorizon != 365*24*time.Hour {
		t.Fatalf("MaxBookingHorizon = %v, want 365 days", MaxBookingHorizon)
	}
}

func TestGenerateSlotsFromEventConfig(t *testing.T) {
	now := time.Date(2026, time.January, 10, 8, 0, 0, 0, time.UTC)
	config := validEventConfig()

	req, err := config.SlotRequest(time.Date(2026, time.January, 12, 0, 0, 0, 0, time.UTC), now)
	if err != nil {
		t.Fatalf("SlotRequest returned error: %v", err)
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	if len(slots) != 2 {
		t.Fatalf("got %d slots, want 2: %#v", len(slots), slots)
	}
	if got := slots[0].Start.Format(time.RFC3339); got != "2026-01-12T09:00:00+01:00" {
		t.Fatalf("first slot start = %s", got)
	}
}

func TestEventConfigRejectsFutureLimitsOutsideBookingHorizon(t *testing.T) {
	tests := []struct {
		name      string
		maxFuture time.Duration
		want      string
	}{
		{name: "zero", maxFuture: 0, want: "event max future must be positive"},
		{name: "negative", maxFuture: -time.Minute, want: "event max future must be positive"},
		{name: "over horizon", maxFuture: MaxBookingHorizon + time.Minute, want: "event max future must not exceed 365 days"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := validEventConfig()
			config.MaxFuture = tt.maxFuture

			_, err := config.SlotRequest(time.Now(), time.Now())
			assertErrorContains(t, err, tt.want)
		})
	}
}

func TestEventConfigAllowsPositiveFractionalDayFutureLimit(t *testing.T) {
	now := time.Date(2026, time.January, 10, 8, 0, 0, 0, time.UTC)
	config := validEventConfig()
	config.MinNotice = 0
	config.MaxFuture = 90 * time.Minute

	req, err := config.SlotRequest(time.Date(2026, time.January, 12, 0, 0, 0, 0, time.UTC), now)
	if err != nil {
		t.Fatalf("SlotRequest returned error: %v", err)
	}
	if !req.MaxFutureUntil.Equal(now.Add(90 * time.Minute)) {
		t.Fatalf("MaxFutureUntil = %v, want %v", req.MaxFutureUntil, now.Add(90*time.Minute))
	}
}

func TestEventConfigAllowsMaximumBookingHorizon(t *testing.T) {
	config := validEventConfig()
	config.MaxFuture = MaxBookingHorizon

	if _, err := config.SlotRequest(time.Now(), time.Now()); err != nil {
		t.Fatalf("SlotRequest rejected maximum booking horizon: %v", err)
	}
}

func TestEventConfigStillRejectsNegativeMinNotice(t *testing.T) {
	config := validEventConfig()
	config.MinNotice = -time.Minute

	_, err := config.SlotRequest(time.Now(), time.Now())
	assertErrorContains(t, err, "event notice limits must not be negative")
}

func TestEventConfigRejectsFutureLimitBeforeNoticeLimit(t *testing.T) {
	config := validEventConfig()
	config.MinNotice = 48 * time.Hour
	config.MaxFuture = 24 * time.Hour

	_, err := config.SlotRequest(time.Now(), time.Now())
	assertErrorContains(t, err, "event max future must be after min notice")
}

func TestEventConfigAllowsPaidEvent(t *testing.T) {
	config := validEventConfig()
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute

	_, err := config.SlotRequest(time.Now(), time.Now())
	if err != nil {
		t.Fatalf("SlotRequest returned error: %v", err)
	}
}

func TestEventConfigRejectsInvalidPaidEvent(t *testing.T) {
	tests := []struct {
		name string
		edit func(*EventConfig)
		want string
	}{
		{
			name: "price",
			edit: func(config *EventConfig) { config.PriceCents = 0 },
			want: "paid event price must be positive",
		},
		{
			name: "currency",
			edit: func(config *EventConfig) { config.Currency = "" },
			want: "paid event currency is required",
		},
		{
			name: "ttl",
			edit: func(config *EventConfig) { config.PaymentTTL = 0 },
			want: "paid event payment ttl must be positive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := validEventConfig()
			config.Paid = true
			config.PriceCents = 5000
			config.Currency = "PLN"
			config.PaymentTTL = 15 * time.Minute
			tt.edit(&config)

			_, err := config.SlotRequest(time.Now(), time.Now())
			assertErrorContains(t, err, tt.want)
		})
	}
}

func TestEventConfigRequiresTimezone(t *testing.T) {
	config := validEventConfig()
	config.Timezone = ""

	_, err := config.SlotRequest(time.Now(), time.Now())
	if err == nil {
		t.Fatalf("got nil error, want timezone error")
	}
}

func TestEventConfigRejectsLocationOverLimit(t *testing.T) {
	config := validEventConfig()
	config.Location = strings.Repeat("x", 500)
	if _, err := config.SlotRequest(time.Now(), time.Now()); err != nil {
		t.Fatalf("SlotRequest rejected 500-character location: %v", err)
	}

	config.Location = strings.Repeat("x", 501)

	_, err := config.SlotRequest(time.Now(), time.Now())
	assertErrorContains(t, err, "event location must not exceed 500 characters")
}

func validEventConfig() EventConfig {
	return EventConfig{
		Slug:         "intro-call",
		Name:         "Intro Call",
		Timezone:     "Europe/Warsaw",
		Duration:     30 * time.Minute,
		SlotInterval: 30 * time.Minute,
		MinNotice:    24 * time.Hour,
		MaxFuture:    30 * 24 * time.Hour,
		Availability: []AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}},
	}
}
