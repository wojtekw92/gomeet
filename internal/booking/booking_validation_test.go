package booking

import (
	"strings"
	"testing"
	"time"
)

func TestValidateBookingInputAcceptsValidInput(t *testing.T) {
	err := ValidateBookingInput(
		" Ada Lovelace ",
		" ada@example.com ",
		" +48123123123 ",
		" Please cover the project scope. ",
		[]string{" grace@example.com "},
	)
	if err != nil {
		t.Fatalf("ValidateBookingInput returned error: %v", err)
	}
}

func TestValidateBookingInputRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name          string
		customerName  string
		customerEmail string
		customerPhone string
		customerNotes string
		guestEmails   []string
		want          string
	}{
		{name: "long name", customerName: strings.Repeat("a", maxCustomerNameLength+1), customerEmail: "ada@example.com", want: "customer name must be at most 200 characters"},
		{name: "long email", customerName: "Ada", customerEmail: strings.Repeat("a", maxEmailLength) + "@example.com", want: "customer email must be at most 254 characters"},
		{name: "invalid email", customerName: "Ada", customerEmail: "not-an-email", want: "customer email must be a valid email address"},
		{name: "long phone", customerName: "Ada", customerEmail: "ada@example.com", customerPhone: strings.Repeat("1", maxCustomerPhoneLength+1), want: "customer phone must be at most 50 characters"},
		{name: "long notes", customerName: "Ada", customerEmail: "ada@example.com", customerNotes: strings.Repeat("a", maxCustomerNotesLength+1), want: "customer notes must be at most 2000 characters"},
		{name: "too many guests", customerName: "Ada", customerEmail: "ada@example.com", guestEmails: make([]string, maxGuestEmails+1), want: "guest emails must contain at most 10 addresses"},
		{name: "long guest email", customerName: "Ada", customerEmail: "ada@example.com", guestEmails: []string{strings.Repeat("a", maxEmailLength) + "@example.com"}, want: "guest email 1 must be at most 254 characters"},
		{name: "invalid guest email", customerName: "Ada", customerEmail: "ada@example.com", guestEmails: []string{"not-an-email"}, want: "guest email 1 must be a valid email address"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateBookingInput(tt.customerName, tt.customerEmail, tt.customerPhone, tt.customerNotes, tt.guestEmails)
			assertErrorContains(t, err, tt.want)
		})
	}
}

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
