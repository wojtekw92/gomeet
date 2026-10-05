package email

import (
	"context"
	"errors"
	"slices"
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
		UID:            "booking 1",
		ManageToken:    "manage token",
		OrganizerEmail: "host@example.com",
		CustomerName:   "Ada Lovelace",
		CustomerEmail:  "ada@example.com",
		Start:          start,
		End:            start.Add(30 * time.Minute),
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
		UID:            "booking_1",
		OrganizerEmail: "host@example.com",
		CustomerName:   "Ada Lovelace",
		CustomerEmail:  "ada@example.com",
		Start:          start,
		End:            start.Add(30 * time.Minute),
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

	notifier.SendHostBookingConfirmed(context.Background(), booking.EventConfig{Name: "Intro Call", Location: "Room 4"}, b, "host@example.com", "/app/pages/sales/workspace/bookings/booking_1")

	if len(sender.messages) != 1 {
		t.Fatalf("sent messages = %d, want 1 host message", len(sender.messages))
	}
	if sender.messages[0].To[0] != "host@example.com" || strings.Contains(strings.Join(sender.messages[0].To, ","), "ada@example.com") {
		t.Fatalf("recipients = %#v, want host only", sender.messages[0].To)
	}
	if !strings.Contains(sender.messages[0].TextBody, "Location: Room 4") {
		t.Fatalf("host body missing location: %q", sender.messages[0].TextBody)
	}
}

func TestNotifierPropagatesEventLocationToBookingEmailAndICal(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, nil)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{UID: "booking_1", OrganizerEmail: "host@example.com", CustomerEmail: "ada@example.com", Start: start, End: start.Add(30 * time.Minute)}

	notifier.SendBookingConfirmation(context.Background(), booking.EventConfig{Name: "Intro Call", Location: "Room 4 or https://meet.example.com/intro"}, b, "/bookings/booking_1/manage")

	if len(sender.messages) != 1 {
		t.Fatalf("sent messages = %d, want 1", len(sender.messages))
	}
	msg := sender.messages[0]
	if !strings.Contains(msg.TextBody, "Location: Room 4 or https://meet.example.com/intro") || len(msg.Attachments) != 1 || !strings.Contains(string(msg.Attachments[0].Data), "LOCATION:Room 4 or https://meet.example.com/intro") {
		t.Fatalf("message missing location propagation: %#v", msg)
	}
}

func TestNotifierUsesOrganizerSnapshotSequenceAndSharedDTStampForFanout(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, nil)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:            "booking_1",
		OrganizerEmail: "snapshot@example.com",
		Sequence:       7,
		CustomerEmail:  "ada@example.com",
		Start:          start,
		End:            start.Add(30 * time.Minute),
		Guests: []booking.BookingGuest{{
			UID:          "guest_1",
			Email:        "grace@example.com",
			DeclineToken: "decline_1",
			Status:       booking.BookingGuestStatusInvited,
		}},
	}

	notifier.SendBookingConfirmation(context.Background(), booking.EventConfig{Name: "Intro Call", OrganizerEmail: "current@example.com"}, b, "/manage")

	if len(sender.messages) != 2 {
		t.Fatalf("sent messages = %d, want 2", len(sender.messages))
	}
	first := string(sender.messages[0].Attachments[0].Data)
	second := string(sender.messages[1].Attachments[0].Data)
	if first != second {
		t.Fatalf("fanout iCal differs:\ncustomer:\n%s\nguest:\n%s", first, second)
	}
	for _, want := range []string{"UID:booking_1\r\n", "SEQUENCE:7\r\n", "ORGANIZER:mailto:snapshot@example.com\r\n"} {
		if !strings.Contains(unfoldICal(first), want) {
			t.Fatalf("iCal missing %q: %s", want, first)
		}
	}
	if strings.Count(first, "DTSTAMP:") != 1 {
		t.Fatalf("iCal DTSTAMP count = %d, want 1: %s", strings.Count(first, "DTSTAMP:"), first)
	}
}

func TestNotifierFallsBackToEventOrganizerForLegacyBooking(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, nil)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{UID: "booking_1", CustomerEmail: "ada@example.com", Start: start, End: start.Add(30 * time.Minute)}

	notifier.SendBookingConfirmation(context.Background(), booking.EventConfig{Name: "Intro Call", OrganizerEmail: "host@example.com"}, b, "/manage")

	ical := string(sender.messages[0].Attachments[0].Data)
	if !strings.Contains(ical, "ORGANIZER:mailto:host@example.com\r\n") {
		t.Fatalf("iCal missing fallback organizer: %s", ical)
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

func TestNotifierQueuesPaymentConfirmationWithoutSendingSynchronously(t *testing.T) {
	repo := &recordingQueueRepository{}
	sender := &recordingSender{}
	notifier := NewNotifier(sender, repo)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:            "booking_1",
		ManageToken:    "manage_token",
		OrganizerEmail: "host@example.com",
		Status:         booking.BookingStatusConfirmed,
		PaymentStatus:  booking.PaymentStatusPaid,
		CustomerName:   "Ada Lovelace",
		CustomerEmail:  "ada@example.com",
		Start:          start,
		End:            start.Add(30 * time.Minute),
	}

	notifier.SendBookingConfirmation(context.Background(), booking.EventConfig{Name: "Intro Call"}, b, "/bookings/booking_1/manage?token=manage_token")

	if len(sender.messages) != 0 {
		t.Fatalf("sent messages = %d, want queue-only notification", len(sender.messages))
	}
	if repo.enqueuedID != 1 || repo.enqueuedKind != DeliveryBookingConfirmation || repo.enqueuedTo != "ada@example.com" {
		t.Fatalf("queued id/kind/to = %d/%q/%q, want pending booking confirmation", repo.enqueuedID, repo.enqueuedKind, repo.enqueuedTo)
	}
	if repo.retryableID != 0 {
		t.Fatalf("retryable id = %d, want untouched pending delivery", repo.retryableID)
	}
}

func TestNotifierFallsBackToDirectSendWhenQueueFails(t *testing.T) {
	repo := &recordingQueueRepository{enqueueErr: errors.New("database unavailable")}
	sender := &recordingSender{}
	notifier := NewNotifier(sender, repo)

	err := notifier.SendTest(context.Background(), "Ada Lovelace <ada@example.com>")

	if err != nil {
		t.Fatalf("SendTest error = %v", err)
	}
	if len(sender.messages) != 1 {
		t.Fatalf("sent messages = %d, want direct fallback", len(sender.messages))
	}
}

func TestNotifierReportsQueueAndDirectSendFailure(t *testing.T) {
	repo := &recordingQueueRepository{enqueueErr: errors.New("database unavailable")}
	notifier := NewNotifier(failingEmailSender{}, repo)

	err := notifier.SendTest(context.Background(), "ada@example.com")

	if err == nil || !strings.Contains(err.Error(), "enqueue email delivery: database unavailable") || !strings.Contains(err.Error(), "direct send: smtp unavailable") {
		t.Fatalf("SendTest error = %v, want queue and direct send errors", err)
	}
}

func TestNotifierDoesNotTreatNoopFallbackAsDelivery(t *testing.T) {
	repo := &recordingQueueRepository{enqueueErr: errors.New("database unavailable")}
	notifier := NewNotifier(NoopSender{}, repo)

	err := notifier.SendTest(context.Background(), "ada@example.com")

	if err == nil || !strings.Contains(err.Error(), "enqueue email delivery: database unavailable") {
		t.Fatalf("SendTest error = %v, want enqueue failure", err)
	}
	if repo.sentID != 0 {
		t.Fatalf("sentID = %d, want no false delivery", repo.sentID)
	}
}

func TestNotifierSendsDirectlyWithoutQueueRepository(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, nil)

	if err := notifier.SendTest(context.Background(), "ada@example.com"); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	if len(sender.messages) != 1 {
		t.Fatalf("sent messages = %d, want direct fallback", len(sender.messages))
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

func TestProcessorReleasesClaimedDeliveriesWhenWorkerIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	repo := &recordingQueueRepository{deliveries: []Delivery{
		{
			ID:          1,
			Recipient:   "ada@example.com",
			Status:      DeliveryStatusInProgress,
			Attempts:    2,
			MaxAttempts: DefaultMaxDeliveryAttempts,
			Message:     Message{To: []string{"ada@example.com"}, Subject: "Hello"},
		},
		{
			ID:          2,
			Recipient:   "grace@example.com",
			Status:      DeliveryStatusInProgress,
			Attempts:    1,
			MaxAttempts: DefaultMaxDeliveryAttempts,
			Message:     Message{To: []string{"grace@example.com"}, Subject: "Hello"},
		},
	}}
	processor := NewProcessor(cancelWorkerSender{cancel: cancel}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(ctx, now, 10)

	if err != nil {
		t.Fatalf("Process returned error: %v", err)
	}
	if processed != 0 {
		t.Fatalf("processed = %d, want 0", processed)
	}
	if !slices.Equal(repo.releasedIDs, []int64{1, 2}) {
		t.Fatalf("released IDs = %v, want [1 2]", repo.releasedIDs)
	}
	if repo.retryableID != 0 || repo.failedID != 0 || repo.sentID != 0 {
		t.Fatalf("retryableID=%d failedID=%d sentID=%d, want no delivery result", repo.retryableID, repo.failedID, repo.sentID)
	}
}

func TestProcessorReleasesClaimWhenWorkerDeadlineExpires(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	repo := &recordingQueueRepository{deliveries: []Delivery{{
		ID:          1,
		Recipient:   "ada@example.com",
		Status:      DeliveryStatusInProgress,
		Attempts:    2,
		MaxAttempts: DefaultMaxDeliveryAttempts,
		Message:     Message{To: []string{"ada@example.com"}, Subject: "Hello"},
	}}}
	processor := NewProcessor(cancelAwareEmailSender{}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(ctx, now, 10)

	if err != nil {
		t.Fatalf("Process returned error: %v", err)
	}
	if processed != 0 || !slices.Equal(repo.releasedIDs, []int64{1}) {
		t.Fatalf("processed=%d released IDs=%v, want unprocessed released delivery", processed, repo.releasedIDs)
	}
	if repo.retryableID != 0 || repo.failedID != 0 {
		t.Fatalf("retryableID=%d failedID=%d, want no failed attempt", repo.retryableID, repo.failedID)
	}
}

func TestProcessorCountsIndependentSenderDeadlineAsAttempt(t *testing.T) {
	repo := &recordingQueueRepository{deliveries: []Delivery{{
		ID:          1,
		Recipient:   "ada@example.com",
		Status:      DeliveryStatusInProgress,
		Attempts:    2,
		MaxAttempts: DefaultMaxDeliveryAttempts,
		Message:     Message{To: []string{"ada@example.com"}, Subject: "Hello"},
	}}}
	processor := NewProcessor(errorEmailSender{err: context.DeadlineExceeded}, repo)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)

	processed, err := processor.Process(context.Background(), now, 10)

	if err != nil {
		t.Fatalf("Process returned error: %v", err)
	}
	if processed != 1 || repo.failedID != 1 {
		t.Fatalf("processed=%d failedID=%d, want deadline counted as final attempt", processed, repo.failedID)
	}
	if len(repo.releasedIDs) != 0 || repo.retryableID != 0 {
		t.Fatalf("released IDs=%v retryableID=%d, want failed delivery", repo.releasedIDs, repo.retryableID)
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

type cancelWorkerSender struct {
	cancel context.CancelFunc
}

func (s cancelWorkerSender) Send(ctx context.Context, _ Message) error {
	s.cancel()
	<-ctx.Done()
	return ctx.Err()
}

type cancelAwareEmailSender struct{}

func (cancelAwareEmailSender) Send(ctx context.Context, _ Message) error {
	<-ctx.Done()
	return ctx.Err()
}

type errorEmailSender struct {
	err error
}

func (s errorEmailSender) Send(context.Context, Message) error {
	return s.err
}

type recordingQueueRepository struct {
	deliveries    []Delivery
	enqueuedID    int64
	enqueuedKind  string
	enqueuedTo    string
	retryableID   int64
	failedID      int64
	sentID        int64
	releasedIDs   []int64
	nextAttemptAt time.Time
	sentErr       error
	retryableErr  error
	failedErr     error
	enqueueErr    error
}

func (r *recordingQueueRepository) EnqueueEmailDelivery(bookingUID, kind, recipient string, msg Message, createdAt time.Time) (int64, error) {
	if r.enqueueErr != nil {
		return 0, r.enqueueErr
	}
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

func (r *recordingQueueRepository) ReleaseEmailDelivery(id int64) error {
	r.releasedIDs = append(r.releasedIDs, id)
	return nil
}

func (r *recordingQueueRepository) ClaimPendingEmailDeliveries(now time.Time, limit int) ([]Delivery, error) {
	return r.deliveries, nil
}

type invitePreferenceRepository struct {
	enabled bool
}

func (r invitePreferenceRepository) RecordEmailDeliverySent(bookingUID, kind, recipient string, sentAt time.Time) error {
	return nil
}

func (r invitePreferenceRepository) RecordEmailDeliveryFailed(bookingUID, kind, recipient, errorText string, attemptedAt time.Time) error {
	return nil
}

func (r invitePreferenceRepository) BookingInviteEmailsForEmail(email string) (bool, error) {
	return r.enabled && email == "host@example.com", nil
}

func hostInviteBooking() booking.Booking {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	return booking.Booking{UID: "booking_1", OrganizerEmail: "host@example.com", Sequence: 2, CustomerName: "Ada", CustomerEmail: "ada@example.com", Start: start, End: start.Add(30 * time.Minute)}
}

func TestHostNotificationAttachesInviteWhenHostOptedIn(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, invitePreferenceRepository{enabled: true})

	notifier.SendHostBookingConfirmed(context.Background(), booking.EventConfig{Name: "Intro Call", Location: "Room 4"}, hostInviteBooking(), "host@example.com", "/app/pages/sales/workspace/bookings/booking_1")

	if len(sender.messages) != 1 || len(sender.messages[0].Attachments) != 1 {
		t.Fatalf("messages = %#v, want one host message with an invite", sender.messages)
	}
	attachment := sender.messages[0].Attachments[0]
	ics := string(attachment.Data)
	for _, want := range []string{"METHOD:REQUEST", "UID:booking_1", "SEQUENCE:2", "ORGANIZER:mailto:host@example.com", "mailto:ada@example.com", "LOCATION:Room 4"} {
		if !strings.Contains(ics, want) {
			t.Fatalf("invite missing %q:\n%s", want, ics)
		}
	}
	if !strings.Contains(attachment.ContentType, "method=REQUEST") {
		t.Fatalf("content type = %q", attachment.ContentType)
	}
}

func TestHostCancellationAttachesCancelInvite(t *testing.T) {
	sender := &recordingSender{}
	notifier := NewNotifier(sender, invitePreferenceRepository{enabled: true})

	notifier.SendHostBookingCancellation(context.Background(), booking.EventConfig{Name: "Intro Call"}, hostInviteBooking(), "host@example.com", "")

	if len(sender.messages) != 1 || len(sender.messages[0].Attachments) != 1 || !strings.Contains(string(sender.messages[0].Attachments[0].Data), "METHOD:CANCEL") {
		t.Fatalf("messages = %#v, want a CANCEL invite", sender.messages)
	}
}

func TestHostNotificationHasNoInviteByDefaultOrForPendingHolds(t *testing.T) {
	sender := &recordingSender{}
	NewNotifier(sender, invitePreferenceRepository{enabled: false}).SendHostBookingConfirmed(context.Background(), booking.EventConfig{Name: "Intro Call"}, hostInviteBooking(), "host@example.com", "")
	NewNotifier(sender, invitePreferenceRepository{enabled: true}).SendHostPaidHold(context.Background(), booking.EventConfig{Name: "Intro Call"}, hostInviteBooking(), "host@example.com", "")

	for _, msg := range sender.messages {
		if len(msg.Attachments) != 0 {
			t.Fatalf("unexpected invite attachment in %q", msg.Subject)
		}
	}
}
