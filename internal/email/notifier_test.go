package email

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gomeet/internal/booking"
)

func TestNotifierUsesPublicURLForGuestDeclineLinks(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifierWithPublicURL(sender, nil, "https://meet.example.com")
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:           "booking 1",
		ManageToken:   "manage token",
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
		Guests: []booking.BookingGuest{{
			UID:          "guest 1",
			Email:        "grace@example.com",
			DeclineToken: "decline token",
			Status:       booking.BookingGuestStatusInvited,
		}},
	}

	notifier.SendBookingConfirmation(context.Background(), booking.EventConfig{Name: "Intro Call"}, b, "/bookings/booking%201/cancel?token=manage+token")

	if len(sender.messages) != 2 {
		t.Fatalf("sent messages = %d, want 2", len(sender.messages))
	}
	guestBody := sender.messages[1].TextBody
	want := "Decline this invitation: https://meet.example.com/bookings/booking%201/guests/guest%201/decline?token=decline+token"
	if !strings.Contains(guestBody, want) {
		t.Fatalf("guest body = %q, want decline URL %q", guestBody, want)
	}
}

func TestNotifierKeepsRelativeGuestDeclineLinksWithoutPublicURL(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, nil)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:           "booking_1",
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
		Guests: []booking.BookingGuest{{
			UID:          "guest_1",
			Email:        "grace@example.com",
			DeclineToken: "decline_token",
			Status:       booking.BookingGuestStatusInvited,
		}},
	}

	notifier.SendBookingConfirmation(context.Background(), booking.EventConfig{Name: "Intro Call"}, b, "/bookings/booking_1/cancel?token=manage_token")

	if len(sender.messages) != 2 {
		t.Fatalf("sent messages = %d, want 2", len(sender.messages))
	}
	if !strings.Contains(sender.messages[1].TextBody, "Decline this invitation: /bookings/booking_1/guests/guest_1/decline?token=decline_token") {
		t.Fatalf("guest body = %q, want relative decline URL", sender.messages[1].TextBody)
	}
}

func TestNotifierSendsPendingPaidEmailToCustomerAndGuests(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifierWithPublicURL(sender, nil, "https://meet.example.com")
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:           "booking_1",
		ManageToken:   "manage_token",
		Status:        booking.BookingStatusPending,
		PaymentStatus: booking.PaymentStatusPending,
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
		ExpiresAt:     start.Add(-time.Hour),
		Guests: []booking.BookingGuest{{
			UID:          "guest_1",
			Email:        "grace@example.com",
			DeclineToken: "decline_token",
			Status:       booking.BookingGuestStatusInvited,
		}},
	}
	config := booking.EventConfig{Name: "Paid Intro", PaymentInstructions: "Send a bank transfer to ACME before the hold expires."}

	notifier.SendBookingPendingPayment(context.Background(), config, b, "https://meet.example.com/bookings/booking_1/manage?token=manage_token")

	if len(sender.messages) != 2 {
		t.Fatalf("sent messages = %d, want 2", len(sender.messages))
	}
	customerBody := sender.messages[0].TextBody
	for _, want := range []string{"manual, host-confirmed payment flow", "Payment hold expires:", "Payment instructions: Send a bank transfer", "Manage booking and add a payment reference", "transfer title, reference number, or note", "waits for host confirmation"} {
		if !strings.Contains(customerBody, want) {
			t.Fatalf("customer pending paid body missing %q: %q", want, customerBody)
		}
	}
	guestBody := sender.messages[1].TextBody
	if !strings.Contains(guestBody, "Your time is held while manual payment is pending.") || !strings.Contains(guestBody, "Decline this invitation: https://meet.example.com/bookings/booking_1/guests/guest_1/decline?token=decline_token") {
		t.Fatalf("guest pending paid body missing hold or decline copy: %q", guestBody)
	}
}

func TestNotifierSendsHostBookingNotificationOnlyToHost(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, nil)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:           "booking_1",
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
	}

	notifier.SendHostBookingConfirmed(context.Background(), booking.EventConfig{Name: "Intro Call"}, b, "host@example.com", "/app/pages/sales/workspace/bookings/booking_1")

	if len(sender.messages) != 1 {
		t.Fatalf("sent messages = %d, want 1 host message", len(sender.messages))
	}
	if sender.messages[0].To[0] != "host@example.com" || strings.Contains(strings.Join(sender.messages[0].To, ","), "ada@example.com") {
		t.Fatalf("recipients = %#v, want host only", sender.messages[0].To)
	}
}

func TestNotifierSendsHostPaymentConfirmedNotification(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, nil)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:              "booking_1",
		CustomerName:     "Ada Lovelace",
		CustomerEmail:    "ada@example.com",
		Start:            start,
		End:              start.Add(30 * time.Minute),
		PaymentReference: "transfer ABC-123",
	}

	notifier.SendHostPaymentConfirmed(context.Background(), booking.EventConfig{Name: "Intro Call"}, b, "host@example.com", "/app/pages/sales/workspace/bookings/booking_1")

	if len(sender.messages) != 1 {
		t.Fatalf("sent messages = %d, want 1 host message", len(sender.messages))
	}
	msg := sender.messages[0]
	if msg.To[0] != "host@example.com" || msg.Subject != "Booking confirmed/paid: Intro Call" {
		t.Fatalf("message = %#v, want host payment-confirmed message", msg)
	}
	for _, want := range []string{"Booking state: confirmed/paid.", "Payment reference: transfer ABC-123", "Workspace booking: /app/pages/sales/workspace/bookings/booking_1"} {
		if !strings.Contains(msg.TextBody, want) {
			t.Fatalf("host payment-confirmed body missing %q: %q", want, msg.TextBody)
		}
	}
}

func TestNotifierQueuesFailedPaymentConfirmationEmail(t *testing.T) {
	repo := &recordingQueueRepository{}
	notifier := NewNotifier(failingEmailSender{}, repo)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:           "booking_1",
		ManageToken:   "manage_token",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusPaid,
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
	}

	notifier.SendBookingConfirmation(context.Background(), booking.EventConfig{Name: "Intro Call"}, b, "/bookings/booking_1/manage?token=manage_token")

	if repo.enqueuedID != 1 || repo.retryableID != 1 || repo.enqueuedKind != DeliveryBookingConfirmation || repo.enqueuedTo != "ada@example.com" {
		t.Fatalf("queued id/kind/to/retryable = %d/%q/%q/%d, want retryable booking confirmation", repo.enqueuedID, repo.enqueuedKind, repo.enqueuedTo, repo.retryableID)
	}
}

type recordingSender struct {
	messages []Message
}

func (s *recordingSender) Send(_ context.Context, msg Message) error {
	s.messages = append(s.messages, msg)
	return nil
}

func TestProcessorRetriesThenFailsWithinBounds(t *testing.T) {
	repo := &recordingQueueRepository{deliveries: []Delivery{{
		ID:          1,
		Status:      DeliveryStatusPending,
		Attempts:    2,
		MaxAttempts: DefaultMaxDeliveryAttempts,
		Message:     Message{To: []string{"ada@example.com"}, Subject: "Hello"},
	}}}
	processor := NewProcessor(failingEmailSender{}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(context.Background(), now, 10)
	if err != nil {
		t.Fatalf("Process returned error: %v", err)
	}

	if processed != 1 || repo.failedID != 1 || repo.retryableID != 0 {
		t.Fatalf("processed=%d failedID=%d retryableID=%d, want failed after max attempts", processed, repo.failedID, repo.retryableID)
	}
}

func TestProcessorMarksRetryableBeforeMaxAttempts(t *testing.T) {
	repo := &recordingQueueRepository{deliveries: []Delivery{{
		ID:          1,
		Status:      DeliveryStatusPending,
		Attempts:    0,
		MaxAttempts: DefaultMaxDeliveryAttempts,
		Message:     Message{To: []string{"ada@example.com"}, Subject: "Hello"},
	}}}
	processor := NewProcessor(failingEmailSender{}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(context.Background(), now, 10)
	if err != nil {
		t.Fatalf("Process returned error: %v", err)
	}

	if processed != 1 || repo.retryableID != 1 || !repo.nextAttemptAt.After(now) || repo.failedID != 0 {
		t.Fatalf("processed=%d retryableID=%d next=%s failedID=%d, want retryable", processed, repo.retryableID, repo.nextAttemptAt, repo.failedID)
	}
}

func TestProcessorMarksSuccessfulDeliverySent(t *testing.T) {
	repo := &recordingQueueRepository{deliveries: []Delivery{{
		ID:        1,
		Recipient: "ada@example.com",
		Status:    DeliveryStatusInProgress,
		Message:   Message{To: []string{"ada@example.com"}, Subject: "Hello"},
	}}}
	processor := NewProcessor(&recordingSender{}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(context.Background(), now, 10)
	if err != nil {
		t.Fatalf("Process returned error: %v", err)
	}

	if processed != 1 || repo.sentID != 1 || repo.retryableID != 0 || repo.failedID != 0 {
		t.Fatalf("processed=%d sentID=%d retryableID=%d failedID=%d, want sent", processed, repo.sentID, repo.retryableID, repo.failedID)
	}
}

func TestProcessorReturnsErrorWhenSendSucceedsButMarkSentFails(t *testing.T) {
	repo := &recordingQueueRepository{
		deliveries: []Delivery{{
			ID:        1,
			Recipient: "ada@example.com",
			Status:    DeliveryStatusInProgress,
			Message:   Message{To: []string{"ada@example.com"}, Subject: "Hello"},
		}},
		sentErr: errors.New("database unavailable"),
	}
	processor := NewProcessor(&recordingSender{}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(context.Background(), now, 10)

	if processed != 1 {
		t.Fatalf("processed = %d, want 1", processed)
	}
	if err == nil || !strings.Contains(err.Error(), "email delivery 1 to ada@example.com sent but mark sent failed") {
		t.Fatalf("Process error = %v, want mark sent context", err)
	}
	if repo.sentID != 1 || repo.retryableID != 0 || repo.failedID != 0 {
		t.Fatalf("sentID=%d retryableID=%d failedID=%d, want sent attempt only", repo.sentID, repo.retryableID, repo.failedID)
	}
}

func TestProcessorReturnsErrorWhenSendFailsButMarkRetryableFails(t *testing.T) {
	repo := &recordingQueueRepository{
		deliveries: []Delivery{{
			ID:          1,
			Recipient:   "ada@example.com",
			Status:      DeliveryStatusPending,
			Attempts:    0,
			MaxAttempts: DefaultMaxDeliveryAttempts,
			Message:     Message{To: []string{"ada@example.com"}, Subject: "Hello"},
		}},
		retryableErr: errors.New("database unavailable"),
	}
	processor := NewProcessor(failingEmailSender{}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(context.Background(), now, 10)

	if processed != 1 {
		t.Fatalf("processed = %d, want 1", processed)
	}
	if err == nil || !strings.Contains(err.Error(), "email delivery 1 to ada@example.com send failed (smtp unavailable), then mark retryable failed") {
		t.Fatalf("Process error = %v, want mark retryable context", err)
	}
	if repo.retryableID != 1 || repo.sentID != 0 || repo.failedID != 0 {
		t.Fatalf("retryableID=%d sentID=%d failedID=%d, want retryable attempt only", repo.retryableID, repo.sentID, repo.failedID)
	}
}

func TestProcessorReturnsErrorWhenSendFailsAtMaxAttemptsButMarkFailedFails(t *testing.T) {
	repo := &recordingQueueRepository{
		deliveries: []Delivery{{
			ID:          1,
			Recipient:   "ada@example.com",
			Status:      DeliveryStatusPending,
			Attempts:    2,
			MaxAttempts: DefaultMaxDeliveryAttempts,
			Message:     Message{To: []string{"ada@example.com"}, Subject: "Hello"},
		}},
		failedErr: errors.New("database unavailable"),
	}
	processor := NewProcessor(failingEmailSender{}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(context.Background(), now, 10)

	if processed != 1 {
		t.Fatalf("processed = %d, want 1", processed)
	}
	if err == nil || !strings.Contains(err.Error(), "email delivery 1 to ada@example.com send failed (smtp unavailable), then mark failed failed") {
		t.Fatalf("Process error = %v, want mark failed context", err)
	}
	if repo.failedID != 1 || repo.sentID != 0 || repo.retryableID != 0 {
		t.Fatalf("failedID=%d sentID=%d retryableID=%d, want failed attempt only", repo.failedID, repo.sentID, repo.retryableID)
	}
}

type failingEmailSender struct{}

func (failingEmailSender) Send(context.Context, Message) error {
	return errors.New("smtp unavailable")
}

type recordingQueueRepository struct {
	deliveries    []Delivery
	enqueuedID    int64
	enqueuedKind  string
	enqueuedTo    string
	retryableID   int64
	failedID      int64
	sentID        int64
	nextAttemptAt time.Time
	sentErr       error
	retryableErr  error
	failedErr     error
}

func (r *recordingQueueRepository) EnqueueEmailDelivery(bookingUID, kind, recipient string, msg Message, createdAt time.Time) (int64, error) {
	r.enqueuedID++
	r.enqueuedKind = kind
	r.enqueuedTo = recipient
	return r.enqueuedID, nil
}

func (r *recordingQueueRepository) RecordEmailDeliverySent(bookingUID, kind, recipient string, sentAt time.Time) error {
	return nil
}

func (r *recordingQueueRepository) RecordEmailDeliveryFailed(bookingUID, kind, recipient, errorText string, attemptedAt time.Time) error {
	return nil
}

func (r *recordingQueueRepository) MarkEmailDeliverySent(id int64, sentAt time.Time) error {
	r.sentID = id
	return r.sentErr
}

func (r *recordingQueueRepository) MarkEmailDeliveryRetryable(id int64, errorText string, nextAttemptAt, attemptedAt time.Time) error {
	r.retryableID = id
	r.nextAttemptAt = nextAttemptAt
	return r.retryableErr
}

func (r *recordingQueueRepository) MarkEmailDeliveryFailed(id int64, errorText string, attemptedAt time.Time) error {
	r.failedID = id
	return r.failedErr
}

func (r *recordingQueueRepository) ClaimPendingEmailDeliveries(now time.Time, limit int) ([]Delivery, error) {
	return r.deliveries, nil
}
