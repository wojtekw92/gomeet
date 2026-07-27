package booking

import (
	"testing"
	"time"
)

func TestCreateBookingSavesValidatedSlot(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	repo := &recordingBookingRepository{}
	createdAt := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	booking, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
		EventSlug:      " intro-call ",
		CustomerName:   " Ada Lovelace ",
		CustomerEmail:  " ada@example.com ",
		CustomerPhone:  " +48123123123 ",
		CustomerNotes:  " Please cover the project scope. ",
		GuestEmails:    []string{" grace@example.com ", "ada@example.com"},
		Repository:     repo,
		Now:            func() time.Time { return createdAt },
		NewUID:         func() (string, error) { return "booking_uid", nil },
		NewManageToken: func() (string, error) { return "manage_token", nil },
		NewGuestUID:    func() (string, error) { return "guest_uid", nil },
		NewGuestToken:  func() (string, error) { return "guest_token", nil },
	})
	if err != nil {
		t.Fatalf("CreateBooking returned error: %v", err)
	}

	want := Booking{
		UID:           "booking_uid",
		ManageToken:   "manage_token",
		EventSlug:     "intro-call",
		Status:        BookingStatusConfirmed,
		PaymentStatus: PaymentStatusNone,
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		CustomerPhone: "+48123123123",
		CustomerNotes: "Please cover the project scope.",
		Guests: []BookingGuest{{
			UID:          "guest_uid",
			Email:        "grace@example.com",
			Status:       BookingGuestStatusInvited,
			DeclineToken: "guest_token",
			CreatedAt:    createdAt,
		}},
		Start:     time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		End:       time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		CreatedAt: createdAt,
	}
	assertBookingEqual(t, booking, want)
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d bookings, want 1", len(repo.saved))
	}
	assertBookingEqual(t, repo.saved[0], want)
}

func TestCreateBookingCreatesPendingPaidBooking(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	repo := &recordingBookingRepository{}
	createdAt := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	saved, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
		Paid:              true,
		PaymentTTL:        15 * time.Minute,
		PaymentProviderID: "manual_123",
		CustomerName:      "Ada Lovelace",
		CustomerEmail:     "ada@example.com",
		Repository:        repo,
		Now:               func() time.Time { return createdAt },
		NewUID:            func() (string, error) { return "booking_uid", nil },
		NewManageToken:    func() (string, error) { return "manage_token", nil },
	})
	if err != nil {
		t.Fatalf("CreateBooking returned error: %v", err)
	}

	if saved.Status != BookingStatusPending || saved.PaymentStatus != PaymentStatusPending {
		t.Fatalf("status/payment_status = %q/%q, want pending/pending", saved.Status, saved.PaymentStatus)
	}
	if saved.PaymentProviderID != "manual_123" {
		t.Fatalf("payment provider id = %q, want manual_123", saved.PaymentProviderID)
	}
	if !saved.ExpiresAt.Equal(createdAt.Add(15 * time.Minute)) {
		t.Fatalf("expires_at = %v, want %v", saved.ExpiresAt, createdAt.Add(15*time.Minute))
	}
}

func TestCreateBookingDoesNotSaveUnavailableSlot(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	repo := &recordingBookingRepository{}

	_, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 15, 0, 0, loc),
		},
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Repository:    repo,
	})
	assertErrorContains(t, err, "slot is not available")
	if len(repo.saved) != 0 {
		t.Fatalf("saved %d bookings, want 0", len(repo.saved))
	}
}

func TestCreateBookingDoesNotLoadBusyWindowsForUnavailableSlot(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	repo := &recordingBookingRepository{}

	_, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 15, 0, 0, loc),
		},
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Repository:    repo,
	})
	assertErrorContains(t, err, "slot is not available")
	if repo.busyCalls != 0 {
		t.Fatalf("loaded busy windows %d times, want 0", repo.busyCalls)
	}
}

func TestCreateBookingUsesFreshBusyWindowsBeforeSaving(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	repo := &recordingBookingRepository{
		busy: []TimeRange{
			{
				Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
				End:   time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
			},
		},
	}

	_, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Repository:    repo,
	})
	assertErrorContains(t, err, "slot is not available")
	if len(repo.saved) != 0 {
		t.Fatalf("saved %d bookings, want 0", len(repo.saved))
	}
}

func TestCreateBookingRejectsMissingRepository(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}

	_, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
	})
	assertErrorContains(t, err, "repository is required")
}

func TestCreateBookingRejectsMissingCustomerFields(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{
		{Weekday: time.Monday, Start: "09:00", End: "10:00"},
	}
	repo := &recordingBookingRepository{}

	_, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
		CustomerEmail: "ada@example.com",
		Repository:    repo,
	})
	assertErrorContains(t, err, "customer name is required")

	_, err = CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
		CustomerName: "Ada Lovelace",
		Repository:   repo,
	})
	assertErrorContains(t, err, "customer email is required")
}

func TestCreateBookingRejectsInvalidCustomerInputBeforeSaving(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}}
	repo := &recordingBookingRepository{}

	_, err := CreateBooking(CreateBookingRequest{
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		},
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "not-an-email",
		Repository:    repo,
	})
	assertErrorContains(t, err, "customer email must be a valid email address")
	if len(repo.saved) != 0 {
		t.Fatalf("saved %d bookings, want 0", len(repo.saved))
	}
}

func TestRescheduleBookingValidatesNewSlotAndPreservesBookingFields(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}
	repo := &recordingBookingRepository{}
	guestCreatedAt := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	saved := Booking{
		UID:           "booking_uid",
		ManageToken:   "manage_token",
		HostUserUID:   "host_a",
		Status:        BookingStatusConfirmed,
		PaymentStatus: PaymentStatusPaid,
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		CustomerNotes: "Keep the notes",
		Guests:        []BookingGuest{{UID: "guest_uid", Email: "grace@example.com", Status: BookingGuestStatusInvited, DeclineToken: "decline_token", CreatedAt: guestCreatedAt}},
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		CreatedAt:     guestCreatedAt,
		PaidAt:        guestCreatedAt.Add(time.Minute),
	}

	rescheduled, err := RescheduleBooking(RescheduleBookingRequest{
		Booking: saved,
		Slot: BookingSlotRequest{
			Slots:   slots,
			StartAt: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
		},
		Repository: repo,
	})
	if err != nil {
		t.Fatalf("RescheduleBooking returned error: %v", err)
	}
	if !rescheduled.Start.Equal(time.Date(2026, time.January, 12, 10, 0, 0, 0, loc)) || !rescheduled.End.Equal(time.Date(2026, time.January, 12, 10, 30, 0, 0, loc)) {
		t.Fatalf("rescheduled time = %v-%v", rescheduled.Start, rescheduled.End)
	}
	if rescheduled.CustomerNotes != saved.CustomerNotes || len(rescheduled.Guests) != 1 || rescheduled.PaymentStatus != PaymentStatusPaid {
		t.Fatalf("rescheduled booking = %#v, want preserved notes, guests, and payment", rescheduled)
	}
	if repo.rescheduleUID != "booking_uid" || repo.rescheduleToken != "manage_token" {
		t.Fatalf("reschedule = %q/%q", repo.rescheduleUID, repo.rescheduleToken)
	}
}

func TestRescheduleBookingRejectsTakenSlot(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}
	repo := &recordingBookingRepository{busy: []TimeRange{{Start: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc), End: time.Date(2026, time.January, 12, 10, 30, 0, 0, loc)}}}
	saved := Booking{UID: "booking_uid", ManageToken: "manage_token", HostUserUID: "host_a", Status: BookingStatusConfirmed, Start: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc), End: time.Date(2026, time.January, 12, 9, 30, 0, 0, loc)}

	_, err := RescheduleBooking(RescheduleBookingRequest{Booking: saved, Slot: BookingSlotRequest{Slots: slots, StartAt: time.Date(2026, time.January, 12, 10, 0, 0, 0, loc)}, Repository: repo})
	assertErrorContains(t, err, "slot is not available")
	if repo.rescheduleUID != "" {
		t.Fatalf("rescheduled taken slot")
	}
}

func TestRescheduleBookingRejectsCancelledExpiredAndExpiredPending(t *testing.T) {
	loc := mustLoadLocation(t, "Europe/Warsaw")
	date := time.Date(2026, time.January, 12, 0, 0, 0, 0, loc)
	slots := defaultSlotRequest(loc, date)
	slots.Availability = []AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}}
	base := Booking{UID: "booking_uid", ManageToken: "manage_token", HostUserUID: "host_a", Status: BookingStatusConfirmed, Start: time.Date(2026, time.January, 12, 8, 0, 0, 0, loc), End: time.Date(2026, time.January, 12, 8, 30, 0, 0, loc)}

	for _, status := range []string{BookingStatusCancelled, BookingStatusExpired} {
		saved := base
		saved.Status = status
		_, err := RescheduleBooking(RescheduleBookingRequest{Booking: saved, Slot: BookingSlotRequest{Slots: slots, StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc)}, Repository: &recordingBookingRepository{}})
		assertErrorContains(t, err, "booking cannot be rescheduled")
	}

	saved := base
	saved.Status = BookingStatusPending
	saved.ExpiresAt = time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	_, err := RescheduleBooking(RescheduleBookingRequest{Booking: saved, Slot: BookingSlotRequest{Slots: slots, StartAt: time.Date(2026, time.January, 12, 9, 0, 0, 0, loc)}, Repository: &recordingBookingRepository{}, Now: func() time.Time { return saved.ExpiresAt }})
	assertErrorContains(t, err, "booking cannot be rescheduled")
}

type recordingBookingRepository struct {
	saved           []Booking
	busy            []TimeRange
	busyCalls       int
	rescheduleUID   string
	rescheduleToken string
}

func (repo *recordingBookingRepository) SaveBooking(booking Booking) error {
	repo.saved = append(repo.saved, booking)
	return nil
}

func (repo *recordingBookingRepository) BusyWindows(start, end time.Time) ([]TimeRange, error) {
	repo.busyCalls++
	return repo.busy, nil
}

func (repo *recordingBookingRepository) BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]TimeRange, error) {
	return repo.BusyWindows(start, end)
}

func (repo *recordingBookingRepository) RescheduleBooking(uid, manageToken string, start, end time.Time) (Booking, error) {
	repo.rescheduleUID = uid
	repo.rescheduleToken = manageToken
	rescheduled := Booking{UID: uid, ManageToken: manageToken, Status: BookingStatusConfirmed, PaymentStatus: PaymentStatusPaid, CustomerNotes: "Keep the notes", Guests: []BookingGuest{{UID: "guest_uid"}}, Start: start, End: end}
	return rescheduled, nil
}

func assertBookingEqual(t *testing.T, got, want Booking) {
	t.Helper()

	if got.UID != want.UID || got.ManageToken != want.ManageToken || got.OrganizerEmail != want.OrganizerEmail || got.Sequence != want.Sequence || got.EventSlug != want.EventSlug || got.Status != want.Status ||
		got.PaymentStatus != want.PaymentStatus || got.PaymentProviderID != want.PaymentProviderID ||
		got.CustomerName != want.CustomerName || got.CustomerEmail != want.CustomerEmail || got.CustomerPhone != want.CustomerPhone ||
		got.CustomerNotes != want.CustomerNotes ||
		!got.Start.Equal(want.Start) || !got.End.Equal(want.End) || !got.CreatedAt.Equal(want.CreatedAt) ||
		!got.PaidAt.Equal(want.PaidAt) || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Fatalf("booking = %#v, want %#v", got, want)
	}
	if len(got.Guests) != len(want.Guests) {
		t.Fatalf("booking guests = %#v, want %#v", got.Guests, want.Guests)
	}
	for i := range got.Guests {
		if got.Guests[i].UID != want.Guests[i].UID || got.Guests[i].Email != want.Guests[i].Email ||
			got.Guests[i].Status != want.Guests[i].Status || got.Guests[i].DeclineToken != want.Guests[i].DeclineToken ||
			!got.Guests[i].CreatedAt.Equal(want.Guests[i].CreatedAt) || !got.Guests[i].RespondedAt.Equal(want.Guests[i].RespondedAt) {
			t.Fatalf("booking guests = %#v, want %#v", got.Guests, want.Guests)
		}
	}
}
