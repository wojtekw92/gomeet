package email

import (
	"strings"
	"testing"
	"time"
)

func TestRenderBookingConfirmation(t *testing.T) {
	data := testBookingEmailData()

	msg, err := RenderBookingConfirmation(data)
	if err != nil {
		t.Fatalf("render confirmation: %v", err)
	}

	if msg.Subject != "Booking confirmed: Consultation" {
		t.Fatalf("unexpected subject: %q", msg.Subject)
	}
	if len(msg.To) != 1 || msg.To[0] != data.CustomerEmail {
		t.Fatalf("unexpected recipients: %#v", msg.To)
	}
	if !strings.Contains(msg.TextBody, "Your booking has been confirmed.") {
		t.Fatalf("confirmation body missing status: %q", msg.TextBody)
	}
	if !strings.Contains(msg.TextBody, "Location: Video call") {
		t.Fatalf("confirmation body missing location: %q", msg.TextBody)
	}
	if len(msg.Attachments) != 1 {
		t.Fatalf("expected one attachment, got %d", len(msg.Attachments))
	}
	attachment := msg.Attachments[0]
	if attachment.Filename != "booking.ics" {
		t.Fatalf("unexpected attachment filename: %q", attachment.Filename)
	}
	if !strings.Contains(attachment.ContentType, "method=REQUEST") {
		t.Fatalf("unexpected content type: %q", attachment.ContentType)
	}
	if !strings.Contains(string(attachment.Data), "METHOD:REQUEST") {
		t.Fatalf("ical missing request method: %s", string(attachment.Data))
	}
	if !strings.Contains(string(attachment.Data), "LOCATION:Video call") {
		t.Fatalf("ical missing location: %s", string(attachment.Data))
	}
}

func TestRenderPaidBookingConfirmationShowsPaymentReceived(t *testing.T) {
	data := testBookingEmailData()
	data.PaymentStatus = "paid"

	msg, err := RenderBookingConfirmation(data)
	if err != nil {
		t.Fatalf("render confirmation: %v", err)
	}

	if !strings.Contains(msg.TextBody, "Payment confirmed. Your booking is confirmed/paid.") {
		t.Fatalf("confirmation body missing payment received copy: %q", msg.TextBody)
	}
}

func TestRenderFreeBookingConfirmationDoesNotShowPaymentCopy(t *testing.T) {
	msg, err := RenderBookingConfirmation(testBookingEmailData())
	if err != nil {
		t.Fatalf("render confirmation: %v", err)
	}

	if strings.Contains(msg.TextBody, "Payment received") || strings.Contains(msg.TextBody, "payment is pending") {
		t.Fatalf("free confirmation body includes payment copy: %q", msg.TextBody)
	}
}

func TestRenderBookingPendingPayment(t *testing.T) {
	data := testBookingEmailData()
	data.PaymentExpiry = data.Start.Add(-2 * time.Hour)
	data.PaymentDetails = "Send a bank transfer to ACME before the hold expires."

	msg, err := RenderBookingPendingPayment(data)
	if err != nil {
		t.Fatalf("render pending payment: %v", err)
	}

	if msg.Subject != "Pending hold: payment needed for Consultation" {
		t.Fatalf("unexpected subject: %q", msg.Subject)
	}
	for _, want := range []string{
		"Your time is held while manual payment is pending.",
		"This is a manual, host-confirmed payment flow.",
		"Payment hold expires: ",
		"Payment instructions: Send a bank transfer to ACME before the hold expires.",
		"Manage booking and add a payment reference: https://example.com/manage/booking-123",
		"transfer title, reference number, or note for the host",
		"Once your reference is submitted, the booking waits for host confirmation.",
		"confirm payment manually before the booking is confirmed/paid",
	} {
		if !strings.Contains(msg.TextBody, want) {
			t.Fatalf("pending payment body missing %q: %q", want, msg.TextBody)
		}
	}
	if len(msg.Attachments) != 0 {
		t.Fatalf("pending payment should not include calendar attachment, got %d", len(msg.Attachments))
	}
}

func TestRenderBookingCancellation(t *testing.T) {
	msg, err := RenderBookingCancellation(testBookingEmailData())
	if err != nil {
		t.Fatalf("render cancellation: %v", err)
	}

	if msg.Subject != "Booking cancelled: Consultation" {
		t.Fatalf("unexpected subject: %q", msg.Subject)
	}
	if !strings.Contains(msg.TextBody, "Your booking has been cancelled.") {
		t.Fatalf("cancellation body missing status: %q", msg.TextBody)
	}
	if !strings.Contains(msg.TextBody, "Location: Video call") {
		t.Fatalf("cancellation body missing location: %q", msg.TextBody)
	}
	if !strings.Contains(string(msg.Attachments[0].Data), "STATUS:CANCELLED") {
		t.Fatalf("ical missing cancelled status: %s", string(msg.Attachments[0].Data))
	}
	if !strings.Contains(string(msg.Attachments[0].Data), "LOCATION:Video call") {
		t.Fatalf("cancellation ical missing location: %s", string(msg.Attachments[0].Data))
	}
}

func TestRenderHostBookingNotificationIncludesPaymentAndWorkspaceDetails(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	msg, err := RenderHostBookingNotification(HostBookingEmailData{
		BookingUID:          "uid_1",
		EventName:           "Consultation",
		HostEmail:           "host@example.com",
		CustomerName:        "Ada Lovelace",
		CustomerEmail:       "ada@example.com",
		Start:               start,
		End:                 start.Add(30 * time.Minute),
		Status:              "pending hold",
		PaymentDeadline:     start.Add(-time.Hour),
		PaymentReference:    "transfer ABC-123",
		PaymentInstructions: "Use transfer title INV-123.",
		Location:            "Room 4 or https://meet.example.com/intro",
		WorkspaceURL:        "https://meet.example.com/app/pages/sales/workspace/bookings/uid_1",
	})
	if err != nil {
		t.Fatalf("render host notification: %v", err)
	}

	if msg.Subject != "Booking pending hold: Consultation" || len(msg.To) != 1 || msg.To[0] != "host@example.com" {
		t.Fatalf("message = %#v, want host pending payment subject and recipient", msg)
	}
	for _, want := range []string{"Booking state: pending hold.", "Location: Room 4 or https://meet.example.com/intro", "Payment deadline:", "Payment reference: transfer ABC-123", "Payment instructions: Use transfer title INV-123.", "Workspace booking: https://meet.example.com/app/pages/sales/workspace/bookings/uid_1"} {
		if !strings.Contains(msg.TextBody, want) {
			t.Fatalf("host notification missing %q: %q", want, msg.TextBody)
		}
	}
}

func TestRenderBookingEmailValidation(t *testing.T) {
	data := testBookingEmailData()
	data.CustomerEmail = ""

	if _, err := RenderBookingConfirmation(data); err == nil {
		t.Fatalf("expected validation error")
	}
}

func TestRenderBookingInvitationRequiresOrganizerAndValidSequence(t *testing.T) {
	data := testBookingEmailData()
	data.OrganizerEmail = ""
	if _, err := RenderBookingConfirmation(data); err == nil || !strings.Contains(err.Error(), "organizer") {
		t.Fatalf("organizer validation error = %v", err)
	}

	data = testBookingEmailData()
	data.Sequence = -1
	if _, err := RenderBookingCancellation(data); err == nil || !strings.Contains(err.Error(), "sequence") {
		t.Fatalf("sequence validation error = %v", err)
	}
}

func testBookingEmailData() BookingEmailData {
	start := time.Date(2026, 6, 15, 9, 30, 0, 0, time.FixedZone("CEST", 2*60*60))
	return BookingEmailData{
		BookingUID:     "booking-123",
		OrganizerEmail: "host@example.com",
		EventName:      "Consultation",
		CustomerName:   "Ada",
		CustomerEmail:  "ada@example.com",
		Start:          start,
		End:            start.Add(30 * time.Minute),
		Location:       "Video call",
		ManageURL:      "https://example.com/manage/booking-123",
	}
}
