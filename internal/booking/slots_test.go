package booking

import (
	"strings"
	"testing"
	"time"
)

func TestGenerateSlotsFromAvailabilityRule(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.SlotInterval = 15 * time.Minute
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 9, 15, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 45, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsExcludesBusyWindows(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "11:00"},
	}
	req.Busy = []TimeRange{
		{
			Start: time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
		},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 11, 0, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsExcludesUnavailableExceptions(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "11:00"},
	}
	req.Exceptions = []AvailabilityException{
		{Date: date, Start: "09:30", End: "10:00", Type: ExceptionUnavailable},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 11, 0, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsIncludesAvailableExceptions(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 17, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "11:00"},
	}
	req.Exceptions = []AvailabilityException{
		{Date: date, Start: "14:00", End: "15:00", Type: ExceptionAvailable},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 17, 14, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 14, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 17, 14, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 15, 0, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsSupportsFullDayAvailableException(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 17, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.MinNoticeUntil = time.Date(2026, time.January, 17, 14, 0, 0, 0, loc)
	req.MaxFutureUntil = time.Date(2026, time.January, 17, 15, 0, 0, 0, loc)
	req.Exceptions = []AvailabilityException{
		{Date: date, Type: ExceptionAvailable},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 17, 14, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 14, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 17, 14, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 15, 0, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 17, 15, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 15, 30, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsAppliesBuffersAroundBusyWindows(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.SlotInterval = 15 * time.Minute
	req.BufferBefore = 15 * time.Minute
	req.BufferAfter = 15 * time.Minute
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "11:30"},
	}
	req.Busy = []TimeRange{
		{
			Start: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
		},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 9, 15, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 45, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 10, 45, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 11, 15, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 11, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 11, 30, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsHonorsNoticeAndFutureLimits(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.MinNoticeUntil = time.Date(2026, time.January, 12, 10, 0, 0, 0, loc)
	req.MaxFutureUntil = time.Date(2026, time.January, 12, 11, 0, 0, 0, loc)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "12:00"},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 11, 0, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 11, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 11, 30, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsAllowsUnsetFutureLimit(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.MaxFutureUntil = time.Time{}
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func TestGenerateSlotsRejectsFutureLimitBeforeNoticeLimit(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.MinNoticeUntil = time.Date(2026, time.January, 12, 10, 0, 0, 0, loc)
	req.MaxFutureUntil = time.Date(2026, time.January, 12, 9, 0, 0, 0, loc)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "11:00"},
	}

	_, err := GenerateSlots(req)
	assertErrorContains(t, err, "max future must be after min notice")
}

func TestGenerateSlotsSupportsFullDayUnavailableException(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "11:00"},
	}
	req.Exceptions = []AvailabilityException{
		{Date: date, Type: ExceptionUnavailable},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	assertSlotsEqual(t, slots, nil)
}

func TestGenerateSlotsRejectsUnknownExceptionType(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	req.Exceptions = []AvailabilityException{
		{Date: date, Start: "09:00", End: "10:00", Type: ExceptionType("busy")},
	}

	_, err := GenerateSlots(req)
	assertErrorContains(t, err, "unknown exception type")
}

func TestGenerateSlotsRejectsInvalidAvailabilityWeekday(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Weekday(99), Start: "09:00", End: "10:00"},
	}

	_, err := GenerateSlots(req)
	assertErrorContains(t, err, "unknown weekday")
}

func TestGenerateSlotsRejectsNegativeBuffers(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.BufferBefore = -15 * time.Minute
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}

	_, err := GenerateSlots(req)
	assertErrorContains(t, err, "buffer must not be negative")
}

func TestGenerateSlotsRejectsInvalidBusyWindow(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	req.Busy = []TimeRange{
		{
			Start: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
	}

	_, err := GenerateSlots(req)
	assertErrorContains(t, err, "busy window end must be after start")
}

func TestGenerateSlotsSortsAndDeduplicatesOverlappingWindows(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 17, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Saturday, Start: "10:00", End: "11:00"},
	}
	req.Exceptions = []AvailabilityException{
		{Date: date, Start: "09:30", End: "10:30", Type: ExceptionAvailable},
	}

	slots, err := GenerateSlots(req)
	if err != nil {
		t.Fatalf("GenerateSlots returned error: %v", err)
	}

	want := []Slot{
		{
			Start: time.Date(2026, time.January, 17, 9, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 10, 0, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 17, 10, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 10, 30, 0, 0, loc),
		},
		{
			Start: time.Date(2026, time.January, 17, 10, 30, 0, 0, loc),
			End:   time.Date(2026, time.January, 17, 11, 0, 0, 0, loc),
		},
	}

	assertSlotsEqual(t, slots, want)
}

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()

	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load location %q: %v", name, err)
	}

	return loc
}

func defaultSlotRequest(loc *time.Location, date time.Time) SlotRequest {
	return SlotRequest{
		Date:           date,
		Timezone:       loc,
		Duration:       30 * time.Minute,
		SlotInterval:   30 * time.Minute,
		MinNoticeUntil: time.Date(2026, time.January, 11, 0, 0, 0, 0, loc),
		MaxFutureUntil: time.Date(2026, time.February, 11, 0, 0, 0, 0, loc),
	}
}

func assertSlotsEqual(t *testing.T, got, want []Slot) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("got %d slots, want %d: %#v", len(got), len(want), got)
	}

	for i := range want {
		if !got[i].Start.Equal(want[i].Start) || !got[i].End.Equal(want[i].End) {
			t.Fatalf("slot %d = %#v, want %#v", i, got[i], want[i])
		}
	}
}

func assertErrorContains(t *testing.T, err error, want string) {
	t.Helper()

	if err == nil {
		t.Fatalf("got nil error, want error containing %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
}
