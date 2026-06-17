package email

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/links"
)

const (
	DeliveryBookingConfirmation    = "booking_confirmation"
	DeliveryBookingCancellation    = "booking_cancellation"
	DeliveryBookingPendingPaid     = "booking_pending_paid"
	DeliveryHostBookingConfirmed   = "host_booking_confirmed"
	DeliveryHostPaidHold           = "host_paid_hold"
	DeliveryHostPaymentConfirmed   = "host_payment_confirmed"
	DeliveryHostPaymentReference   = "host_payment_reference"
	DeliveryHostBookingCancelled   = "host_booking_cancelled"
	DeliveryHostBookingRescheduled = "host_booking_rescheduled"
	DeliveryTest                   = "test"

	DeliveryStatusPending    = "pending"
	DeliveryStatusInProgress = "in_progress"
	DeliveryStatusSent       = "sent"
	DeliveryStatusFailed     = "failed"
	DeliveryStatusRetryable  = "retryable"

	DefaultMaxDeliveryAttempts  = 3
	DefaultDeliveryStaleTimeout = 15 * time.Minute
)

func DeliveryKinds() []string {
	return []string{
		DeliveryBookingConfirmation,
		DeliveryBookingCancellation,
		DeliveryBookingPendingPaid,
		DeliveryHostBookingConfirmed,
		DeliveryHostPaidHold,
		DeliveryHostPaymentConfirmed,
		DeliveryHostPaymentReference,
		DeliveryHostBookingCancelled,
		DeliveryHostBookingRescheduled,
		DeliveryTest,
	}
}

type DeliveryRepository interface {
	RecordEmailDeliverySent(bookingUID, kind, recipient string, sentAt time.Time) error
	RecordEmailDeliveryFailed(bookingUID, kind, recipient, errorText string, attemptedAt time.Time) error
}

type QueueRepository interface {
	EnqueueEmailDelivery(bookingUID, kind, recipient string, msg Message, createdAt time.Time) (int64, error)
	MarkEmailDeliverySent(id int64, sentAt time.Time) error
	MarkEmailDeliveryRetryable(id int64, errorText string, nextAttemptAt, attemptedAt time.Time) error
	MarkEmailDeliveryFailed(id int64, errorText string, attemptedAt time.Time) error
	ClaimPendingEmailDeliveries(now time.Time, limit int) ([]Delivery, error)
}

type Notifier struct {
	sender    Sender
	repo      DeliveryRepository
	publicURL string
}

func NewNotifier(sender Sender, repo DeliveryRepository) Notifier {
	return NewNotifierWithPublicURL(sender, repo, "")
}

func NewNotifierWithPublicURL(sender Sender, repo DeliveryRepository, publicURL string) Notifier {
	if sender == nil {
		sender = NoopSender{}
	}
	return Notifier{sender: sender, repo: repo, publicURL: strings.TrimSpace(publicURL)}
}

func (n Notifier) SendBookingConfirmation(ctx context.Context, config booking.EventConfig, b booking.Booking, manageURL string) {
	n.sendBooking(ctx, DeliveryBookingConfirmation, config, b, manageURL, RenderBookingConfirmation)
}

func (n Notifier) SendBookingPendingPayment(ctx context.Context, config booking.EventConfig, b booking.Booking, manageURL string) {
	n.sendBooking(ctx, DeliveryBookingPendingPaid, config, b, manageURL, RenderBookingPendingPayment)
}

func (n Notifier) SendBookingCancellation(ctx context.Context, config booking.EventConfig, b booking.Booking, manageURL string) {
	n.sendBooking(ctx, DeliveryBookingCancellation, config, b, manageURL, RenderBookingCancellation)
}

func (n Notifier) SendHostBookingConfirmed(ctx context.Context, config booking.EventConfig, b booking.Booking, hostEmail, workspaceURL string) {
	n.sendHostBooking(ctx, DeliveryHostBookingConfirmed, "confirmed", config, b, hostEmail, workspaceURL)
}

func (n Notifier) SendHostPaidHold(ctx context.Context, config booking.EventConfig, b booking.Booking, hostEmail, workspaceURL string) {
	n.sendHostBooking(ctx, DeliveryHostPaidHold, "pending hold", config, b, hostEmail, workspaceURL)
}

func (n Notifier) SendHostPaymentConfirmed(ctx context.Context, config booking.EventConfig, b booking.Booking, hostEmail, workspaceURL string) {
	n.sendHostBooking(ctx, DeliveryHostPaymentConfirmed, "confirmed/paid", config, b, hostEmail, workspaceURL)
}

func (n Notifier) SendHostPaymentReference(ctx context.Context, config booking.EventConfig, b booking.Booking, hostEmail, workspaceURL string) {
	n.sendHostBooking(ctx, DeliveryHostPaymentReference, "reference submitted, waiting for host confirmation", config, b, hostEmail, workspaceURL)
}

func (n Notifier) SendHostBookingCancellation(ctx context.Context, config booking.EventConfig, b booking.Booking, hostEmail, workspaceURL string) {
	n.sendHostBooking(ctx, DeliveryHostBookingCancelled, "cancelled", config, b, hostEmail, workspaceURL)
}

func (n Notifier) SendHostBookingRescheduled(ctx context.Context, config booking.EventConfig, b booking.Booking, hostEmail, workspaceURL string) {
	n.sendHostBooking(ctx, DeliveryHostBookingRescheduled, "rescheduled", config, b, hostEmail, workspaceURL)
}

func (n Notifier) SendTest(ctx context.Context, to string) error {
	to = strings.TrimSpace(to)
	if to == "" {
		return fmt.Errorf("recipient is required")
	}

	msg := Message{
		To:       []string{to},
		Subject:  "GoMeet test email",
		TextBody: "This is a GoMeet test email.\n",
	}
	return n.send(ctx, "", DeliveryTest, to, msg)
}

func (n Notifier) sendBooking(ctx context.Context, kind string, config booking.EventConfig, b booking.Booking, manageURL string, render func(BookingEmailData) (Message, error)) {
	attendees := bookingAttendees(b)
	customerData := BookingEmailData{
		BookingUID:     b.UID,
		EventName:      config.Name,
		CustomerName:   b.CustomerName,
		CustomerEmail:  b.CustomerEmail,
		RecipientEmail: b.CustomerEmail,
		AttendeeEmails: attendees,
		Start:          b.Start,
		End:            b.End,
		ManageURL:      manageURL,
		PaymentStatus:  b.PaymentStatus,
		PaymentExpiry:  b.ExpiresAt,
		PaymentDetails: config.PaymentInstructions,
	}
	msg, err := render(customerData)
	if err != nil {
		n.recordFailed(b.UID, kind, b.CustomerEmail, err.Error(), time.Now().UTC())
	} else {
		_ = n.send(ctx, b.UID, kind, b.CustomerEmail, msg)
	}

	for _, guest := range b.Guests {
		if guest.Status == booking.BookingGuestStatusDeclined {
			continue
		}
		recipient := strings.TrimSpace(guest.Email)
		if recipient == "" {
			continue
		}
		guestData := customerData
		guestData.RecipientEmail = recipient
		guestData.ManageURL = ""
		guestData.DeclineURL = links.GuestDeclineURL(n.publicURL, b.UID, guest.UID, guest.DeclineToken)
		msg, err := render(guestData)
		if err != nil {
			n.recordFailed(b.UID, kind, recipient, err.Error(), time.Now().UTC())
			continue
		}
		_ = n.send(ctx, b.UID, kind, recipient, msg)
	}
}

func (n Notifier) sendHostBooking(ctx context.Context, kind, status string, config booking.EventConfig, b booking.Booking, hostEmail, workspaceURL string) {
	hostEmail = strings.TrimSpace(hostEmail)
	if hostEmail == "" {
		return
	}
	data := HostBookingEmailData{
		BookingUID:          b.UID,
		EventName:           config.Name,
		HostEmail:           hostEmail,
		CustomerName:        b.CustomerName,
		CustomerEmail:       b.CustomerEmail,
		Start:               b.Start,
		End:                 b.End,
		Status:              status,
		PaymentDeadline:     b.ExpiresAt,
		PaymentReference:    b.PaymentReference,
		PaymentInstructions: config.PaymentInstructions,
		WorkspaceURL:        workspaceURL,
	}
	msg, err := RenderHostBookingNotification(data)
	if err != nil {
		n.recordFailed(b.UID, kind, hostEmail, err.Error(), time.Now().UTC())
		return
	}
	_ = n.send(ctx, b.UID, kind, hostEmail, msg)
}

func bookingAttendees(b booking.Booking) []string {
	attendees := []string{b.CustomerEmail}
	for _, guest := range b.Guests {
		if guest.Status != booking.BookingGuestStatusDeclined && strings.TrimSpace(guest.Email) != "" {
			attendees = append(attendees, strings.TrimSpace(guest.Email))
		}
	}
	return attendees
}

func (n Notifier) send(ctx context.Context, bookingUID, kind, recipient string, msg Message) error {
	now := time.Now().UTC()
	queueRepo, hasQueue := n.repo.(QueueRepository)
	if err := n.sender.Send(ctx, msg); err != nil {
		if hasQueue {
			if deliveryID, queueErr := queueRepo.EnqueueEmailDelivery(bookingUID, kind, recipient, msg, now); queueErr == nil {
				_ = queueRepo.MarkEmailDeliveryRetryable(deliveryID, err.Error(), now.Add(time.Minute), now)
			}
			return err
		}
		n.recordFailed(bookingUID, kind, recipient, err.Error(), now)
		return err
	}

	if n.repo != nil {
		_ = n.repo.RecordEmailDeliverySent(bookingUID, kind, recipient, now)
	}
	return nil
}

func (n Notifier) recordFailed(bookingUID, kind, recipient, errorText string, attemptedAt time.Time) {
	if n.repo != nil {
		_ = n.repo.RecordEmailDeliveryFailed(bookingUID, kind, recipient, errorText, attemptedAt)
	}
}
