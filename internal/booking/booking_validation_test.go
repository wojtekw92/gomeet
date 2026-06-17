package booking

import (
	"testing"
	"time"
)

func TestValidateBookingSlotAcceptsGeneratedSlot(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}

	slot, err := ValidateBookingSlot(BookingSlotRequest{
		Slots:   req,
		StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
	})
	if err != nil {
		t.Fatalf("ValidateBookingSlot returned error: %v", err)
	}

	want := Slot{
		Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
	}
	if !slot.Start.Equal(want.Start) || !slot.End.Equal(want.End) {
		t.Fatalf("slot = %#v, want %#v", slot, want)
	}
}

func TestValidateBookingSlotRejectsStartThatWasNeverOffered(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}

	_, err := ValidateBookingSlot(BookingSlotRequest{
		Slots:   req,
		StartAt: time.Date(2026, time.January, 12, 9, 15, 0, 0, loc),
	})
	assertErrorContains(t, err, "slot is not available")
}

func TestValidateBookingSlotRejectsSlotBlockedByFreshBusyWindow(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	req.Busy = []TimeRange{
		{
			Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
			End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		},
	}

	_, err := ValidateBookingSlot(BookingSlotRequest{
		Slots:   req,
		StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
	})
	assertErrorContains(t, err, "slot is not available")
}

func TestValidateBookingSlotRejectsStartInDifferentTimezoneThatDoesNotMatchSlot(t *testing.T) {
	warsaw := mustLoadLocation(t, "Europe/Warsaw")
	utc := mustLoadLocation(t, "UTC")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, warsaw)
	req := defaultSlotRequest(warsaw, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}

	_, err := ValidateBookingSlot(BookingSlotRequest{
		Slots:   req,
		StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, utc),
	})
	assertErrorContains(t, err, "slot is not available")
}

func TestValidateBookingSlotReturnsGenerationErrors(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	req := defaultSlotRequest(loc, date)
	req.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "bad", End: "10:00"},
	}

	_, err := ValidateBookingSlot(BookingSlotRequest{
		Slots:   req,
		StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
	})
	assertErrorContains(t, err, "generate slots")
}
