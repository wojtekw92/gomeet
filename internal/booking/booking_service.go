package booking

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	BookingStatusPending   = "pending"
	BookingStatusConfirmed = "confirmed"
	BookingStatusCancelled = "cancelled"
	BookingStatusExpired   = "expired"
)

const (
	PaymentStatusNone     = "none"
	PaymentStatusPending  = "pending"
	PaymentStatusPaid     = "paid"
	PaymentStatusFailed   = "failed"
	PaymentStatusRefunded = "refunded"
)

const (
	PaymentEventReferenceSubmitted = "reference_submitted"
	PaymentEventConfirmAttempt     = "confirm_attempt"
	PaymentEventConfirmSuccess     = "confirm_success"
	PaymentEventConfirmFailure     = "confirm_failure"
	PaymentEventCancelPending      = "cancel_pending"
	PaymentEventExpired            = "expired"
)

const (
	BookingGuestStatusInvited  = "invited"
	BookingGuestStatusDeclined = "declined"
)

type BookingGuest struct {
	UID          string
	Email        string
	Status       string
	DeclineToken string
	CreatedAt    time.Time
	RespondedAt  time.Time
}

type Booking struct {
	UID               string
	ManageToken       string
	PageSlug          string
	HostUserUID       string
	OrganizerEmail    string
	Sequence          int
	EventSlug         string
	Status            string
	PaymentStatus     string
	CustomerName      string
	CustomerEmail     string
	CustomerPhone     string
	CustomerNotes     string
	Guests            []BookingGuest
	Start             time.Time
	End               time.Time
	CreatedAt         time.Time
	PaidAt            time.Time
	ExpiresAt         time.Time
	ConfirmedAt       time.Time
	PaymentProviderID string
	PaymentReference  string
	ConfirmedBy       string
}

type PaymentEvent struct {
	BookingUID        string
	PaymentProviderID string
	Type              string
	Message           string
	ActorUID          string
	ActorEmail        string
	CreatedAt         time.Time
}

type CreateBookingRequest struct {
	Slot              BookingSlotRequest
	PageSlug          string
	HostUserUID       string
	OrganizerEmail    string
	EventSlug         string
	Paid              bool
	PaymentTTL        time.Duration
	PaymentProviderID string
	CustomerName      string
	CustomerEmail     string
	CustomerPhone     string
	CustomerNotes     string
	GuestEmails       []string
	Repository        bookingRepository
	Now               func() time.Time
	NewUID            func() (string, error)
	NewManageToken    func() (string, error)
	NewGuestUID       func() (string, error)
	NewGuestToken     func() (string, error)
}

type RescheduleBookingRequest struct {
	Booking    Booking
	Slot       BookingSlotRequest
	Repository rescheduleRepository
	Now        func() time.Time
}

type bookingRepository interface {
	BusyWindows(start, end time.Time) ([]TimeRange, error)
	SaveBooking(Booking) error
}

type hostBusyWindowRepository interface {
	BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]TimeRange, error)
}

type rescheduleRepository interface {
	BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]TimeRange, error)
	RescheduleBooking(uid, manageToken string, start, end time.Time) (Booking, error)
}

func CreateBooking(req CreateBookingRequest) (Booking, error) {
	if req.Repository == nil {
		return Booking{}, fmt.Errorf("repository is required")
	}
	if err := ValidateBookingInput(req.CustomerName, req.CustomerEmail, req.CustomerPhone, req.CustomerNotes, req.GuestEmails); err != nil {
		return Booking{}, err
	}

	customerName := strings.TrimSpace(req.CustomerName)
	customerEmail := strings.TrimSpace(req.CustomerEmail)

	slot, err := ValidateBookingSlot(req.Slot)
	if err != nil {
		return Booking{}, err
	}

	pageSlug := defaultString(strings.TrimSpace(req.PageSlug), "default")
	hostUserUID := defaultString(strings.TrimSpace(req.HostUserUID), "system")
	eventSlug := strings.TrimSpace(req.EventSlug)
	paymentProviderID := strings.TrimSpace(req.PaymentProviderID)
	if req.Paid {
		if req.PaymentTTL <= 0 {
			return Booking{}, fmt.Errorf("paid booking payment ttl must be positive")
		}
		if paymentProviderID == "" {
			return Booking{}, fmt.Errorf("paid booking payment provider id is required")
		}
	}

	if req.Slot.Slots.Timezone != nil {
		dayStart := dayInLocation(req.Slot.Slots.Date, req.Slot.Slots.Timezone)
		busy, err := req.Repository.BusyWindows(dayStart, dayStart.AddDate(0, 0, 1))
		if hostRepo, ok := req.Repository.(hostBusyWindowRepository); ok {
			busy, err = hostRepo.BusyWindowsForHost(hostUserUID, dayStart, dayStart.AddDate(0, 0, 1))
		}
		if err != nil {
			return Booking{}, fmt.Errorf("load busy windows: %w", err)
		}

		req.Slot.Slots.Busy = append(req.Slot.Slots.Busy, busy...)
		slot, err = ValidateBookingSlot(req.Slot)
		if err != nil {
			return Booking{}, err
		}
	}

	newUID := req.NewUID
	if newUID == nil {
		newUID = randomToken
	}
	uid, err := newUID()
	if err != nil {
		return Booking{}, fmt.Errorf("generate booking uid: %w", err)
	}

	newManageToken := req.NewManageToken
	if newManageToken == nil {
		newManageToken = randomToken
	}
	manageToken, err := newManageToken()
	if err != nil {
		return Booking{}, fmt.Errorf("generate manage token: %w", err)
	}

	now := req.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	createdAt := now()
	guests, err := buildBookingGuests(req.GuestEmails, customerEmail, createdAt, req.NewGuestUID, req.NewGuestToken)
	if err != nil {
		return Booking{}, err
	}

	booking := Booking{
		UID:            uid,
		ManageToken:    manageToken,
		PageSlug:       pageSlug,
		HostUserUID:    hostUserUID,
		OrganizerEmail: strings.TrimSpace(req.OrganizerEmail),
		EventSlug:      eventSlug,
		Status:         BookingStatusConfirmed,
		PaymentStatus:  PaymentStatusNone,
		CustomerName:   customerName,
		CustomerEmail:  customerEmail,
		CustomerPhone:  strings.TrimSpace(req.CustomerPhone),
		CustomerNotes:  strings.TrimSpace(req.CustomerNotes),
		Guests:         guests,
		Start:          slot.Start,
		End:            slot.End,
		CreatedAt:      createdAt,
	}
	if req.Paid {
		booking.Status = BookingStatusPending
		booking.PaymentStatus = PaymentStatusPending
		booking.PaymentProviderID = paymentProviderID
		booking.ExpiresAt = createdAt.Add(req.PaymentTTL)
	}
	if err := req.Repository.SaveBooking(booking); err != nil {
		return Booking{}, fmt.Errorf("save booking: %w", err)
	}

	return booking, nil
}

func RescheduleBooking(req RescheduleBookingRequest) (Booking, error) {
	if req.Repository == nil {
		return Booking{}, fmt.Errorf("repository is required")
	}
	if req.Booking.Status != BookingStatusConfirmed && req.Booking.Status != BookingStatusPending {
		return Booking{}, fmt.Errorf("booking cannot be rescheduled")
	}
	now := req.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	if req.Booking.Status == BookingStatusPending && !req.Booking.ExpiresAt.IsZero() && !req.Booking.ExpiresAt.After(now()) {
		return Booking{}, fmt.Errorf("booking cannot be rescheduled")
	}

	slot, err := ValidateBookingSlot(req.Slot)
	if err != nil {
		return Booking{}, err
	}
	if req.Slot.Slots.Timezone != nil {
		dayStart := dayInLocation(req.Slot.Slots.Date, req.Slot.Slots.Timezone)
		busy, err := req.Repository.BusyWindowsForHost(req.Booking.HostUserUID, dayStart, dayStart.AddDate(0, 0, 1))
		if err != nil {
			return Booking{}, fmt.Errorf("load busy windows: %w", err)
		}
		req.Slot.Slots.Busy = append(req.Slot.Slots.Busy, busyWithoutBooking(busy, req.Booking.Start, req.Booking.End)...)
		slot, err = ValidateBookingSlot(req.Slot)
		if err != nil {
			return Booking{}, err
		}
	}

	rescheduled, err := req.Repository.RescheduleBooking(req.Booking.UID, req.Booking.ManageToken, slot.Start, slot.End)
	if err != nil {
		return Booking{}, fmt.Errorf("reschedule booking: %w", err)
	}
	return rescheduled, nil
}

func busyWithoutBooking(busy []TimeRange, start, end time.Time) []TimeRange {
	filtered := make([]TimeRange, 0, len(busy))
	for _, window := range busy {
		if window.Start.Equal(start) && window.End.Equal(end) {
			continue
		}
		filtered = append(filtered, window)
	}
	return filtered
}

func buildBookingGuests(emails []string, customerEmail string, createdAt time.Time, newUID, newToken func() (string, error)) ([]BookingGuest, error) {
	if newUID == nil {
		newUID = randomToken
	}
	if newToken == nil {
		newToken = randomToken
	}

	seen := map[string]bool{strings.ToLower(strings.TrimSpace(customerEmail)): true}
	guests := make([]BookingGuest, 0, len(emails))
	for _, rawEmail := range emails {
		email := strings.TrimSpace(rawEmail)
		if email == "" {
			continue
		}
		key := strings.ToLower(email)
		if seen[key] {
			continue
		}
		seen[key] = true

		uid, err := newUID()
		if err != nil {
			return nil, fmt.Errorf("generate booking guest uid: %w", err)
		}
		declineToken, err := newToken()
		if err != nil {
			return nil, fmt.Errorf("generate booking guest decline token: %w", err)
		}
		guests = append(guests, BookingGuest{
			UID:          uid,
			Email:        email,
			Status:       BookingGuestStatusInvited,
			DeclineToken: declineToken,
			CreatedAt:    createdAt,
		})
	}

	return guests, nil
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}

func randomToken() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}

	return hex.EncodeToString(bytes[:]), nil
}
