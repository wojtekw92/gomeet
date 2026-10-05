package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomeet/internal/booking"
)

func pendingPaidBooking() booking.Booking {
	start := time.Date(2026, 10, 6, 7, 30, 0, 0, time.UTC)
	return booking.Booking{
		UID: "uid_paid", ManageToken: "token", Status: booking.BookingStatusPending, PaymentStatus: booking.PaymentStatusPending,
		CustomerName: "Bob", CustomerEmail: "bob@example.com", Start: start, End: start.Add(30 * time.Minute),
		ExpiresAt: time.Date(2026, 10, 5, 9, 55, 0, 0, time.UTC),
	}
}

func TestManagePageShowsPaymentInstructionsAndLocalDeadline(t *testing.T) {
	config := booking.EventConfig{Name: "Consultation", Timezone: "Europe/Warsaw", PaymentInstructions: "Bank transfer to PL00 0000"}
	page := NewBookingCancelPage(pendingPaidBooking(), "token", false)

	page.ApplyPublicContext(pendingPaidBooking(), config, "", "")

	if page.PaymentInstructions != "Bank transfer to PL00 0000" {
		t.Fatalf("payment instructions = %q", page.PaymentInstructions)
	}
	if page.PaymentExpiry != "2026-10-05 11:55" || page.Start != "2026-10-06 09:30" {
		t.Fatalf("expiry = %q start = %q, want both in Europe/Warsaw", page.PaymentExpiry, page.Start)
	}
}

func TestSuccessPageShowsLocalPaymentDeadline(t *testing.T) {
	config := booking.EventConfig{Name: "Consultation", Timezone: "Europe/Warsaw"}
	success := NewBookingSuccess(pendingPaidBooking(), config)

	success.ApplyPublicContext(pendingPaidBooking(), config, "", "")

	if success.PaymentExpiry != "2026-10-05 11:55" {
		t.Fatalf("expiry = %q, want Europe/Warsaw time", success.PaymentExpiry)
	}
}

func TestManagePageHidesPaymentInstructionsOnceConfirmed(t *testing.T) {
	saved := pendingPaidBooking()
	saved.Status = booking.BookingStatusConfirmed
	saved.PaymentStatus = booking.PaymentStatusPaid
	page := NewBookingCancelPage(saved, "token", false)

	page.ApplyPublicContext(saved, booking.EventConfig{PaymentInstructions: "Bank transfer"}, "", "")

	if page.PaymentInstructions != "" {
		t.Fatalf("payment instructions = %q, want hidden after payment", page.PaymentInstructions)
	}
}

func TestMissingEventLinkShowsFriendlyPage(t *testing.T) {
	repo := &fakeRepository{events: []booking.EventConfig{validEventConfig()}}
	handler := NewPublicBookingHandler(repo, nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/missing", nil))

	body := recorder.Body.String()
	if recorder.Code != http.StatusNotFound || !strings.Contains(body, "booking-page-header") || !strings.Contains(body, "This booking link is not available") {
		t.Fatalf("status = %d body %s", recorder.Code, body)
	}
	if strings.Contains(body, "event config") {
		t.Fatalf("internal error text leaked to invitee: %s", body)
	}
}
