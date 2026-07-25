package booking

import (
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxCustomerNameLength  = 200
	maxEmailLength         = 254
	maxCustomerPhoneLength = 50
	maxCustomerNotesLength = 2000
	maxGuestEmails         = 10
)

type BookingSlotRequest struct {
	Slots   SlotRequest
	StartAt time.Time
}

func ValidateBookingInput(name, email, phone, notes string, guestEmails []string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("customer name is required")
	}
	if utf8.RuneCountInString(name) > maxCustomerNameLength {
		return fmt.Errorf("customer name must be at most %d characters", maxCustomerNameLength)
	}

	email = strings.TrimSpace(email)
	if email == "" {
		return fmt.Errorf("customer email is required")
	}
	if err := validateBookingEmail(email, "customer email"); err != nil {
		return err
	}
	if utf8.RuneCountInString(strings.TrimSpace(phone)) > maxCustomerPhoneLength {
		return fmt.Errorf("customer phone must be at most %d characters", maxCustomerPhoneLength)
	}
	if utf8.RuneCountInString(strings.TrimSpace(notes)) > maxCustomerNotesLength {
		return fmt.Errorf("customer notes must be at most %d characters", maxCustomerNotesLength)
	}
	if len(guestEmails) > maxGuestEmails {
		return fmt.Errorf("guest emails must contain at most %d addresses", maxGuestEmails)
	}
	for i, guestEmail := range guestEmails {
		field := fmt.Sprintf("guest email %d", i+1)
		if err := validateBookingEmail(strings.TrimSpace(guestEmail), field); err != nil {
			return err
		}
	}

	return nil
}

func validateBookingEmail(email, field string) error {
	if len(email) > maxEmailLength {
		return fmt.Errorf("%s must be at most %d characters", field, maxEmailLength)
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return fmt.Errorf("%s must be a valid email address", field)
	}

	return nil
}

func ValidateBookingSlot(req BookingSlotRequest) (Slot, error) {
	slots, err := GenerateSlots(req.Slots)
	if err != nil {
		return Slot{}, fmt.Errorf("generate slots: %w", err)
	}

	for _, slot := range slots {
		if slot.Start.Equal(req.StartAt) {
			return slot, nil
		}
	}

	return Slot{}, fmt.Errorf("slot is not available")
}
