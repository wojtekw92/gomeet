package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/email"
)

func TestBookingHandlerCreatesValidatedBooking(t *testing.T) {
	body := strings.NewReader(`{
		"start_at": "2026-01-12T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"customer_phone": "+48123123123",
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"min_notice_until": "2026-01-11T00:00:00+01:00",
		"max_future_until": "2026-02-11T00:00:00+01:00",
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	repo := &recordingBookingRepository{hostEmails: map[string]string{"system": "system@example.com"}}
	req := httptest.NewRequest(http.MethodPost, "/bookings", body)
	recorder := httptest.NewRecorder()

	NewBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}

	if !strings.Contains(recorder.Body.String(), `"customer_name":"Ada Lovelace"`) ||
		!strings.Contains(recorder.Body.String(), `"customer_email":"ada@example.com"`) ||
		!strings.Contains(recorder.Body.String(), `"customer_phone":"+48123123123"`) ||
		!strings.Contains(recorder.Body.String(), `"status":"confirmed"`) ||
		!strings.Contains(recorder.Body.String(), `"payment_status":"none"`) ||
		!strings.Contains(recorder.Body.String(), `/manage?token=`) ||
		strings.Contains(recorder.Body.String(), "manage_token") ||
		strings.Contains(recorder.Body.String(), "payment_provider_id") {
		t.Fatalf("body = %s, want booking details with manage_url and no secrets", recorder.Body.String())
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d bookings, want 1", len(repo.saved))
	}
	if repo.saved[0].OrganizerEmail != "system@example.com" {
		t.Fatalf("organizer email = %q, want system@example.com", repo.saved[0].OrganizerEmail)
	}
}

func TestBookingHandlerUsesPublicURLForManageURL(t *testing.T) {
	body := strings.NewReader(`{
		"start_at": "2026-01-12T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"min_notice_until": "2026-01-11T00:00:00+01:00",
		"max_future_until": "2026-02-11T00:00:00+01:00",
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	repo := &recordingBookingRepository{}
	recorder := httptest.NewRecorder()

	NewBookingHandlerWithPublicURL(repo, "https://meet.example.com/").ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/bookings", body))

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"manage_url":"https://meet.example.com/bookings/`) {
		t.Fatalf("body = %s, want absolute manage_url", recorder.Body.String())
	}
}

func TestBookingHandlerRejectsUnknownJSONFields(t *testing.T) {
	body := strings.NewReader(`{
		"start_at": "2026-01-12T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"unexpected": true,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/bookings", body)
	recorder := httptest.NewRecorder()

	NewBookingHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusBadRequest, "invalid_json", "unknown field")
	if len(repo.saved) != 0 {
		t.Fatalf("saved %d bookings, want 0", len(repo.saved))
	}
}

func TestBookingHandlerRejectsTrailingJSON(t *testing.T) {
	body := strings.NewReader(`{
		"start_at": "2026-01-12T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	} {}`)
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/bookings", body)
	recorder := httptest.NewRecorder()

	NewBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "unexpected extra JSON") {
		t.Fatalf("body = %q, want it to contain %q", recorder.Body.String(), "unexpected extra JSON")
	}
	if len(repo.saved) != 0 {
		t.Fatalf("saved %d bookings, want 0", len(repo.saved))
	}
}

func TestBookingHandlerRejectsOversizedJSONBody(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(strings.Repeat("x", maxJSONBodyBytes+1)))
	recorder := httptest.NewRecorder()

	NewBookingHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusRequestEntityTooLarge, "payload_too_large", "json body is too large")
	if len(repo.saved) != 0 {
		t.Fatalf("saved %d bookings, want 0", len(repo.saved))
	}
}

func TestBookingHandlerReturnsServerErrorForRepositoryFailure(t *testing.T) {
	body := strings.NewReader(`{
		"start_at": "2026-01-12T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	repo := &recordingBookingRepository{saveErr: errors.New("database unavailable")}
	req := httptest.NewRequest(http.MethodPost, "/bookings", body)
	recorder := httptest.NewRecorder()

	NewBookingHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusInternalServerError, "internal_error", "database unavailable")
}

func TestBookingHandlerReturnsConflictForOverlappingSave(t *testing.T) {
	body := strings.NewReader(`{
		"start_at": "2026-01-12T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	repo := &recordingBookingRepository{saveErr: errors.New("booking overlaps existing booking")}
	req := httptest.NewRequest(http.MethodPost, "/bookings", body)
	recorder := httptest.NewRecorder()

	NewBookingHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusConflict, "conflict", "booking overlaps existing booking")
}

func TestCancelBookingHandlerRequiresToken(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel", strings.NewReader(`{}`))
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusBadRequest, "invalid_request", "token is required")
}

func TestBookingHandlerMethodNotAllowedIncludesAllowHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/bookings", nil)
	recorder := httptest.NewRecorder()

	NewBookingHandler(&recordingBookingRepository{}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), http.MethodPost)
	}
}

func TestCancelBookingHandlerCancelsBooking(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel", strings.NewReader(`{"token":"manage_token"}`))
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNoContent, recorder.Body.String())
	}
	if repo.cancelUID != "uid_1" || repo.cancelToken != "manage_token" {
		t.Fatalf("cancel = %q/%q, want uid_1/manage_token", repo.cancelUID, repo.cancelToken)
	}
}

func TestCancelBookingHandlerAcceptsTokenFromManageURL(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel?token=manage_token", nil)
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNoContent, recorder.Body.String())
	}
	if repo.cancelUID != "uid_1" || repo.cancelToken != "manage_token" {
		t.Fatalf("cancel = %q/%q, want uid_1/manage_token", repo.cancelUID, repo.cancelToken)
	}
}

func TestCancelBookingHandlerReturnsNotFoundForBadToken(t *testing.T) {
	repo := &recordingBookingRepository{cancelErr: errors.New("booking not found")}
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel", strings.NewReader(`{"token":"bad_token"}`))
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
}

func TestCancelBookingHandlerDoesNotNotifyOnBadToken(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", Slug: "intro-call", Name: "Intro Call"},
		listed: []booking.Booking{{
			UID:           "uid_1",
			ManageToken:   "right_token",
			PageSlug:      "sales",
			EventSlug:     "intro-call",
			Status:        booking.BookingStatusConfirmed,
			PaymentStatus: booking.PaymentStatusNone,
			CustomerName:  "Ada Lovelace",
			CustomerEmail: "ada@example.com",
			Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
		}},
		cancelErr: errors.New("booking not found"),
	}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	recorder := httptest.NewRecorder()

	NewCancelBookingHandlerWithNotifier(repo, &notifier).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel", strings.NewReader(`{"token":"bad_token"}`)))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
	if len(repo.emailSent) != 0 || len(repo.emailFailed) != 0 {
		t.Fatalf("email deliveries sent = %#v, failed = %#v; want none", repo.emailSent, repo.emailFailed)
	}
}

func TestCancelBookingHandlerReturnsServerErrorForRepositoryFailure(t *testing.T) {
	repo := &recordingBookingRepository{cancelErr: errors.New("database unavailable")}
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel", strings.NewReader(`{"token":"manage_token"}`))
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusInternalServerError, recorder.Body.String())
	}
}

func TestPublicCancelPageAndFormFlow(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{{
		UID:           "uid_1",
		ManageToken:   "manage_token",
		CustomerName:  "Ada Lovelace",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusNone,
		Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}}}
	handler := NewCancelBookingHandler(repo)

	pageRecorder := httptest.NewRecorder()
	handler.ServeHTTP(pageRecorder, httptest.NewRequest(http.MethodGet, "/bookings/uid_1/cancel?token=manage_token", nil))
	if pageRecorder.Code != http.StatusOK {
		t.Fatalf("page status = %d, want %d, body %s", pageRecorder.Code, http.StatusOK, pageRecorder.Body.String())
	}
	if !strings.Contains(pageRecorder.Body.String(), "Need to make a change?") || !strings.Contains(pageRecorder.Body.String(), "Ada Lovelace") || !strings.Contains(pageRecorder.Body.String(), `action="/bookings/uid_1/cancel?token=manage_token"`) {
		t.Fatalf("page body missing cancel UI: %s", pageRecorder.Body.String())
	}

	postRecorder := httptest.NewRecorder()
	post := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel?token=manage_token", strings.NewReader(""))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	handler.ServeHTTP(postRecorder, post)
	if postRecorder.Code != http.StatusSeeOther {
		t.Fatalf("post status = %d, want %d, body %s", postRecorder.Code, http.StatusSeeOther, postRecorder.Body.String())
	}
	if postRecorder.Header().Get("Location") != "/bookings/uid_1/cancel?token=manage_token&cancelled=1" {
		t.Fatalf("Location = %q", postRecorder.Header().Get("Location"))
	}
	if repo.cancelUID != "uid_1" || repo.cancelToken != "manage_token" {
		t.Fatalf("cancel = %q/%q, want uid_1/manage_token", repo.cancelUID, repo.cancelToken)
	}

	doneRecorder := httptest.NewRecorder()
	handler.ServeHTTP(doneRecorder, httptest.NewRequest(http.MethodGet, postRecorder.Header().Get("Location"), nil))
	if doneRecorder.Code != http.StatusOK || !strings.Contains(doneRecorder.Body.String(), "Your booking is cancelled") {
		t.Fatalf("done = %d %s", doneRecorder.Code, doneRecorder.Body.String())
	}
}

func TestPublicManagePageOffersReschedule(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", Timezone: "Europe/Warsaw"},
		hostEmails:  map[string]string{"host_a": "host@example.com"},
		listed: []booking.Booking{{
			UID:           "uid_1",
			ManageToken:   "manage_token",
			PageSlug:      "sales",
			EventSlug:     "intro-call",
			CustomerName:  "Ada Lovelace",
			Status:        booking.BookingStatusConfirmed,
			PaymentStatus: booking.PaymentStatusNone,
			Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
		}},
	}
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/bookings/uid_1/manage?token=manage_token", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	for _, want := range []string{"Reschedule", `/bookings/uid_1/reschedule?token=manage_token`, "This booking is for Intro Call with Sales.", "All times are shown in Europe/Warsaw.", "Questions? Contact host@example.com."} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("body missing %q: %s", want, recorder.Body.String())
		}
	}
	if !strings.Contains(recorder.Body.String(), "Reschedule") || !strings.Contains(recorder.Body.String(), `/bookings/uid_1/reschedule?token=manage_token`) {
		t.Fatalf("body missing reschedule action: %s", recorder.Body.String())
	}
}

func TestPublicManagePageOffersPaymentReferenceForActivePendingPaidHold(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{{
		UID:               "uid_1",
		ManageToken:       "manage_token",
		PageSlug:          "sales",
		EventSlug:         "intro-call",
		CustomerName:      "Ada Lovelace",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_123",
		PaymentReference:  "old ref",
		ExpiresAt:         time.Now().UTC().Add(time.Hour),
		Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
	}}}
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/bookings/uid_1/manage?token=manage_token", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	for _, want := range []string{"Payment reference or note", `name="payment_reference"`, "/bookings/uid_1/payment-reference?token=manage_token", "old ref", "Save payment reference"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("manage page missing %q: %s", want, recorder.Body.String())
		}
	}
}

func TestPublicPaymentReferenceSubmitUpdatesBooking(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{{
		UID:               "uid_1",
		ManageToken:       "manage_token",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_123",
		ExpiresAt:         time.Now().UTC().Add(time.Hour),
	}}}
	form := url.Values{}
	form.Set("payment_reference", "  transfer ABC-123  ")
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/payment-reference?token=manage_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Location") != "/bookings/uid_1/manage?token=manage_token" {
		t.Fatalf("Location = %q", recorder.Header().Get("Location"))
	}
	if repo.paymentReferenceUID != "uid_1" || repo.paymentReferenceToken != "manage_token" || repo.paymentReference != "transfer ABC-123" {
		t.Fatalf("payment reference update = %q/%q/%q", repo.paymentReferenceUID, repo.paymentReferenceToken, repo.paymentReference)
	}
}

func TestPublicPaymentReferenceSubmitSendsHostNotification(t *testing.T) {
	expiresAt := time.Now().UTC().Add(time.Hour)
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", PaymentInstructions: "Use transfer title INV-123."},
		hostEmails:  map[string]string{"host_a": "host@example.com"},
		listed: []booking.Booking{{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			PageSlug:          "sales",
			HostUserUID:       "host_a",
			EventSlug:         "intro-call",
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			Status:            booking.BookingStatusPending,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "manual_123",
			ExpiresAt:         expiresAt,
			Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
		}},
	}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	form := url.Values{}
	form.Set("payment_reference", "transfer ABC-123")
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/payment-reference?token=manage_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewCancelBookingHandlerWithNotifier(repo, &notifier).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	assertEmailDelivery(t, repo.emailSent, email.DeliveryHostPaymentReference, "host@example.com")
	if len(sender.messages) != 1 || !strings.Contains(sender.messages[0].TextBody, "Payment reference: transfer ABC-123") {
		t.Fatalf("messages = %#v, want host payment reference", sender.messages)
	}
}

func TestCancelBookingHandlerSendsHostCancellationNotification(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", OrganizerEmail: "host@example.com", Slug: "intro-call", Name: "Intro Call"},
		hostEmails:  map[string]string{"host_a": "host@example.com"},
		listed: []booking.Booking{{
			UID:            "uid_1",
			ManageToken:    "manage_token",
			PageSlug:       "sales",
			HostUserUID:    "host_a",
			OrganizerEmail: "host@example.com",
			Sequence:       4,
			EventSlug:      "intro-call",
			Status:         booking.BookingStatusConfirmed,
			PaymentStatus:  booking.PaymentStatusNone,
			CustomerName:   "Ada Lovelace",
			CustomerEmail:  "ada@example.com",
			Start:          start,
			End:            start.Add(30 * time.Minute),
		}},
	}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	recorder := httptest.NewRecorder()

	NewCancelBookingHandlerWithNotifier(repo, &notifier).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/bookings/uid_1/cancel?token=manage_token", nil))

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	assertEmailDelivery(t, repo.emailSent, email.DeliveryBookingCancellation, "ada@example.com")
	assertEmailDelivery(t, repo.emailSent, email.DeliveryHostBookingCancelled, "host@example.com")
	ical := string(sender.messages[0].Attachments[0].Data)
	if !strings.Contains(ical, "SEQUENCE:5\r\n") {
		t.Fatalf("cancellation iCal missing incremented sequence: %s", ical)
	}
}

func TestPublicPaymentReferenceSubmitBlockedAfterExpiryAndCancel(t *testing.T) {
	for _, tc := range []struct {
		name string
		booking.Booking
		want string
	}{
		{name: "expired", Booking: booking.Booking{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", EventSlug: "intro-call", Status: booking.BookingStatusPending, PaymentStatus: booking.PaymentStatusPending, PaymentProviderID: "manual_123", ExpiresAt: time.Now().UTC().Add(-time.Minute)}, want: "Payment hold expired"},
		{name: "cancelled", Booking: booking.Booking{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", EventSlug: "intro-call", Status: booking.BookingStatusCancelled, PaymentStatus: booking.PaymentStatusPending, PaymentProviderID: "manual_123", ExpiresAt: time.Now().UTC().Add(time.Hour)}, want: "This booking can no longer accept payment references."},
		{name: "non-pending", Booking: booking.Booking{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", EventSlug: "intro-call", Status: booking.BookingStatusConfirmed, PaymentStatus: booking.PaymentStatusPaid, PaymentProviderID: "manual_123", ExpiresAt: time.Now().UTC().Add(time.Hour)}, want: "This booking can no longer accept payment references."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &recordingBookingRepository{listed: []booking.Booking{tc.Booking}}
			form := url.Values{}
			form.Set("payment_reference", "late ref")
			req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/payment-reference?token=manage_token", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			recorder := httptest.NewRecorder()

			NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
			for _, want := range []string{"<!doctype html>", tc.want} {
				if !strings.Contains(recorder.Body.String(), want) {
					t.Fatalf("body missing %q: %s", want, recorder.Body.String())
				}
			}
			if repo.paymentReferenceUID != "" {
				t.Fatalf("payment reference was updated: %#v", repo.listed)
			}
		})
	}
}

func TestPublicPaymentReferenceInvalidTokenShowsFriendlyNonLeakyPage(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{{UID: "uid_1", ManageToken: "right_token", Status: booking.BookingStatusPending, PaymentStatus: booking.PaymentStatusPending, PaymentProviderID: "manual_123", ExpiresAt: time.Now().UTC().Add(time.Hour)}}}
	form := url.Values{}
	form.Set("payment_reference", "transfer ABC-123")
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/payment-reference?token=wrong_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
	for _, want := range []string{"<!doctype html>", "We could not open this booking link", "Please use the latest full link"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("body missing %q: %s", want, recorder.Body.String())
		}
	}
	for _, notWant := range []string{"booking not found", "token", "right_token", "wrong_token"} {
		if strings.Contains(recorder.Body.String(), notWant) {
			t.Fatalf("body leaked %q: %s", notWant, recorder.Body.String())
		}
	}
	if repo.paymentReferenceUID != "" {
		t.Fatalf("payment reference was updated: %#v", repo.listed)
	}
}

func TestPublicManageMissingAndInvalidTokenShowsFriendlyNonLeakyPage(t *testing.T) {
	for _, target := range []string{"/bookings/uid_1/manage", "/bookings/uid_1/manage?token=wrong_token"} {
		repo := &recordingBookingRepository{listed: []booking.Booking{{UID: "uid_1", ManageToken: "right_token"}}}
		recorder := httptest.NewRecorder()

		NewCancelBookingHandler(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))

		if recorder.Code != http.StatusBadRequest && recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, body %s", target, recorder.Code, recorder.Body.String())
		}
		for _, want := range []string{"<!doctype html>", "We could not open this booking link"} {
			if !strings.Contains(recorder.Body.String(), want) {
				t.Fatalf("%s body missing %q: %s", target, want, recorder.Body.String())
			}
		}
		for _, notWant := range []string{"booking not found", "token", "right_token", "wrong_token"} {
			if strings.Contains(recorder.Body.String(), notWant) {
				t.Fatalf("%s body leaked %q: %s", target, notWant, recorder.Body.String())
			}
		}
	}
}

func TestPublicRescheduleFormFlow(t *testing.T) {
	oldStart := time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC)
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{
			PageSlug:     "sales",
			HostUserUID:  "host_a",
			Slug:         "intro-call",
			Name:         "Intro Call",
			Timezone:     "UTC",
			Duration:     30 * time.Minute,
			SlotInterval: 30 * time.Minute,
			MaxFuture:    10 * 365 * 24 * time.Hour,
			Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}},
		},
		hostEmails: map[string]string{"host_a": "host@example.com"},
		listed: []booking.Booking{{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			PageSlug:          "sales",
			HostUserUID:       "host_a",
			EventSlug:         "intro-call",
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			CustomerNotes:     "Keep notes",
			Guests:            []booking.BookingGuest{{UID: "guest_1", Email: "grace@example.com", Status: booking.BookingGuestStatusInvited, DeclineToken: "decline_1", CreatedAt: time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)}},
			Status:            booking.BookingStatusConfirmed,
			PaymentStatus:     booking.PaymentStatusPaid,
			PaymentProviderID: "manual_123",
			PaidAt:            time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC),
			Start:             oldStart,
			End:               oldStart.Add(30 * time.Minute),
		}},
	}
	handler := NewCancelBookingHandler(repo)

	pageRecorder := httptest.NewRecorder()
	handler.ServeHTTP(pageRecorder, httptest.NewRequest(http.MethodGet, "/bookings/uid_1/reschedule?token=manage_token&date=2030-01-07", nil))
	if pageRecorder.Code != http.StatusOK {
		t.Fatalf("page status = %d, want %d, body %s", pageRecorder.Code, http.StatusOK, pageRecorder.Body.String())
	}
	for _, want := range []string{"Choose a new time", "10:00", "This booking is for Intro Call with Sales.", "All times are shown in UTC.", "Your old time stays booked until the reschedule succeeds.", "Questions? Contact host@example.com."} {
		if !strings.Contains(pageRecorder.Body.String(), want) {
			t.Fatalf("page body missing %q: %s", want, pageRecorder.Body.String())
		}
	}
	if !strings.Contains(pageRecorder.Body.String(), "Choose a new time") || !strings.Contains(pageRecorder.Body.String(), "10:00") {
		t.Fatalf("page body missing slots: %s", pageRecorder.Body.String())
	}

	form := url.Values{}
	form.Set("start_at", "2030-01-07T10:00:00Z")
	post := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/reschedule?token=manage_token", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRecorder := httptest.NewRecorder()
	handler.ServeHTTP(postRecorder, post)
	if postRecorder.Code != http.StatusSeeOther {
		t.Fatalf("post status = %d, want %d, body %s", postRecorder.Code, http.StatusSeeOther, postRecorder.Body.String())
	}
	if repo.rescheduleUID != "uid_1" || repo.rescheduleToken != "manage_token" {
		t.Fatalf("reschedule = %q/%q", repo.rescheduleUID, repo.rescheduleToken)
	}
	rescheduled := repo.listed[0]
	if !rescheduled.Start.Equal(time.Date(2030, time.January, 7, 10, 0, 0, 0, time.UTC)) || rescheduled.CustomerNotes != "Keep notes" || len(rescheduled.Guests) != 1 || rescheduled.PaymentStatus != booking.PaymentStatusPaid {
		t.Fatalf("rescheduled = %#v, want preserved fields and new time", rescheduled)
	}

	doneRecorder := httptest.NewRecorder()
	handler.ServeHTTP(doneRecorder, httptest.NewRequest(http.MethodGet, postRecorder.Header().Get("Location"), nil))
	if doneRecorder.Code != http.StatusOK || !strings.Contains(doneRecorder.Body.String(), "Your booking is rescheduled") || !strings.Contains(doneRecorder.Body.String(), "2030-01-07 10:00") || !strings.Contains(doneRecorder.Body.String(), "A confirmation email will include your updated booking details") {
		t.Fatalf("done = %d %s", doneRecorder.Code, doneRecorder.Body.String())
	}
}

func TestPublicRescheduleSendsHostNotification(t *testing.T) {
	oldStart := time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC)
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", OrganizerEmail: "host@example.com", Slug: "intro-call", Name: "Intro Call", Location: "Room 4 or https://meet.example.com/intro", Timezone: "UTC", Duration: 30 * time.Minute, SlotInterval: 30 * time.Minute, MaxFuture: 10 * 365 * 24 * time.Hour, Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}},
		hostEmails:  map[string]string{"host_a": "host@example.com"},
		listed: []booking.Booking{{
			UID:            "uid_1",
			ManageToken:    "manage_token",
			PageSlug:       "sales",
			HostUserUID:    "host_a",
			OrganizerEmail: "host@example.com",
			EventSlug:      "intro-call",
			CustomerName:   "Ada Lovelace",
			CustomerEmail:  "ada@example.com",
			Status:         booking.BookingStatusConfirmed,
			PaymentStatus:  booking.PaymentStatusNone,
			Guests:         []booking.BookingGuest{{UID: "guest_1", Email: "grace@example.com", Status: booking.BookingGuestStatusInvited, DeclineToken: "decline_1"}},
			Start:          oldStart,
			End:            oldStart.Add(30 * time.Minute),
		}},
	}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	form := url.Values{}
	form.Set("start_at", "2030-01-07T10:00:00Z")
	post := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/reschedule?token=manage_token", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewCancelBookingHandlerWithNotifier(repo, &notifier).ServeHTTP(recorder, post)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	assertEmailDelivery(t, repo.emailSent, email.DeliveryBookingConfirmation, "ada@example.com")
	assertEmailDelivery(t, repo.emailSent, email.DeliveryBookingConfirmation, "grace@example.com")
	assertEmailDelivery(t, repo.emailSent, email.DeliveryHostBookingRescheduled, "host@example.com")
	for _, delivery := range repo.emailSent {
		if delivery.kind == email.DeliveryHostPaymentConfirmed {
			t.Fatalf("reschedule sent spurious host payment-confirmed delivery: %#v", repo.emailSent)
		}
	}
	if len(sender.messages) != 3 {
		t.Fatalf("messages = %#v, want customer, guest, and host reschedule notifications", sender.messages)
	}
	if !strings.Contains(sender.messages[0].TextBody, "Location: Room 4 or https://meet.example.com/intro") || len(sender.messages[0].Attachments) != 1 || !strings.Contains(string(sender.messages[0].Attachments[0].Data), "LOCATION:Room 4 or https://meet.example.com/intro") {
		t.Fatalf("customer reschedule email missing location: %#v", sender.messages[0])
	}
	guestICal := string(sender.messages[1].Attachments[0].Data)
	if !strings.Contains(guestICal, "METHOD:REQUEST\r\n") || !strings.Contains(guestICal, "SEQUENCE:1\r\n") {
		t.Fatalf("guest reschedule iCal missing REQUEST/sequence: %s", guestICal)
	}
	hostMessage := sender.messages[2]
	if hostMessage.Subject != "Booking rescheduled: Intro Call" || !strings.Contains(hostMessage.TextBody, "Location: Room 4 or https://meet.example.com/intro") {
		t.Fatalf("host reschedule email missing location: %#v", hostMessage)
	}
}

func TestPublicRescheduleDateOnlyQueryUsesEventTimezone(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}
	date := time.Now().In(location).AddDate(0, 0, 14)
	for date.Weekday() != time.Monday {
		date = date.AddDate(0, 0, 1)
	}
	oldStart := time.Date(date.Year(), date.Month(), date.Day(), 9, 0, 0, 0, location)
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", Timezone: location.String(), Duration: 30 * time.Minute, SlotInterval: 30 * time.Minute, MaxFuture: 365 * 24 * time.Hour, Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}},
		listed:      []booking.Booking{{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", HostUserUID: "host_a", EventSlug: "intro-call", Status: booking.BookingStatusConfirmed, CustomerName: "Ada", CustomerEmail: "ada@example.com", Start: oldStart, End: oldStart.Add(30 * time.Minute)}},
	}
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/bookings/uid_1/reschedule?token=manage_token&date="+date.Format("2006-01-02"), nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "10:00") {
		t.Fatalf("body missing New York Monday slots: %s", recorder.Body.String())
	}
}

func TestPublicRescheduleRejectsTakenSlot(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", Timezone: "UTC", Duration: 30 * time.Minute, SlotInterval: 30 * time.Minute, MaxFuture: 10 * 365 * 24 * time.Hour, Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}},
		listed:      []booking.Booking{{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", HostUserUID: "host_a", EventSlug: "intro-call", Status: booking.BookingStatusConfirmed, CustomerName: "Ada", CustomerEmail: "ada@example.com", Start: time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC), End: time.Date(2030, time.January, 7, 9, 30, 0, 0, time.UTC)}},
		busy:        []booking.TimeRange{{Start: time.Date(2030, time.January, 7, 10, 0, 0, 0, time.UTC), End: time.Date(2030, time.January, 7, 10, 30, 0, 0, time.UTC)}},
	}
	form := url.Values{}
	form.Set("start_at", "2030-01-07T10:00:00Z")
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/reschedule?token=manage_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "<!doctype html>") || !strings.Contains(recorder.Body.String(), "Choose a new time") || !strings.Contains(recorder.Body.String(), "That time was just taken or is no longer available") {
		t.Fatalf("body missing friendly reschedule error: %s", recorder.Body.String())
	}
	if repo.rescheduleUID != "" {
		t.Fatalf("rescheduled taken slot")
	}
}

func TestPublicRescheduleInvalidTimeRendersFriendlyPage(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", Timezone: "UTC", Duration: 30 * time.Minute, SlotInterval: 30 * time.Minute, MaxFuture: 10 * 365 * 24 * time.Hour, Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}},
		listed:      []booking.Booking{{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", HostUserUID: "host_a", EventSlug: "intro-call", Status: booking.BookingStatusConfirmed, CustomerName: "Ada", CustomerEmail: "ada@example.com", Start: time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC), End: time.Date(2030, time.January, 7, 9, 30, 0, 0, time.UTC)}},
	}
	form := url.Values{}
	form.Set("start_at", "not-a-time")
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/reschedule?token=manage_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	for _, want := range []string{"<!doctype html>", "Choose a new time", "Choose an available time and try again."} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("reschedule error page missing %q: %s", want, recorder.Body.String())
		}
	}
	if repo.rescheduleUID != "" {
		t.Fatalf("rescheduled invalid time")
	}
}

func TestPublicRescheduleRejectsCancelledAndExpired(t *testing.T) {
	for _, status := range []string{booking.BookingStatusCancelled, booking.BookingStatusExpired} {
		repo := &recordingBookingRepository{
			eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", Timezone: "UTC", Duration: 30 * time.Minute, SlotInterval: 30 * time.Minute, MaxFuture: 10 * 365 * 24 * time.Hour, Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}},
			listed:      []booking.Booking{{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", HostUserUID: "host_a", EventSlug: "intro-call", Status: status, CustomerName: "Ada", CustomerEmail: "ada@example.com", Start: time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC), End: time.Date(2030, time.January, 7, 9, 30, 0, 0, time.UTC)}},
		}
		form := url.Values{}
		form.Set("start_at", "2030-01-07T10:00:00Z")
		req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/reschedule?token=manage_token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		recorder := httptest.NewRecorder()

		NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status %s = %d, want %d, body %s", status, recorder.Code, http.StatusBadRequest, recorder.Body.String())
		}
		if !strings.Contains(recorder.Body.String(), "This booking can no longer be rescheduled") {
			t.Fatalf("body missing friendly unavailable reschedule error: %s", recorder.Body.String())
		}
	}
}

func TestPublicRescheduleExpiredPendingHoldShowsBookAnother(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", Timezone: "UTC", Duration: 30 * time.Minute, SlotInterval: 30 * time.Minute, MaxFuture: 10 * 365 * 24 * time.Hour, Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "11:00"}}},
		listed:      []booking.Booking{{UID: "uid_1", ManageToken: "manage_token", PageSlug: "sales", HostUserUID: "host_a", EventSlug: "intro-call", Status: booking.BookingStatusPending, PaymentStatus: booking.PaymentStatusPending, PaymentProviderID: "manual_123", ExpiresAt: time.Now().UTC().Add(-time.Minute), CustomerName: "Ada", CustomerEmail: "ada@example.com", Start: time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC), End: time.Date(2030, time.January, 7, 9, 30, 0, 0, time.UTC)}},
	}
	form := url.Values{}
	form.Set("start_at", "2030-01-07T10:00:00Z")
	req := httptest.NewRequest(http.MethodPost, "/bookings/uid_1/reschedule?token=manage_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	for _, want := range []string{"hold expired", "Book another time", "/pages/sales/events/intro-call"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("body missing %q: %s", want, recorder.Body.String())
		}
	}
	if repo.rescheduleUID != "" {
		t.Fatalf("rescheduled expired pending hold")
	}
}

func TestPublicBookingManagePathParsesRoutes(t *testing.T) {
	for _, tc := range []struct {
		path   string
		uid    string
		action string
		ok     bool
	}{
		{path: "/bookings/uid_1/manage", uid: "uid_1", action: "manage", ok: true},
		{path: "/bookings/uid_1/reschedule", uid: "uid_1", action: "reschedule", ok: true},
		{path: "/bookings/uid_1/payment-reference", uid: "uid_1", action: "payment-reference", ok: true},
		{path: "/bookings/uid_1/cancel", uid: "uid_1", action: "cancel", ok: true},
		{path: "/bookings/uid_1", ok: false},
		{path: "/bookings/uid_1/reschedule/extra", ok: false},
	} {
		uid, action, ok := publicBookingManagePath(tc.path)
		if uid != tc.uid || action != tc.action || ok != tc.ok {
			t.Fatalf("publicBookingManagePath(%q) = %q/%q/%v, want %q/%q/%v", tc.path, uid, action, ok, tc.uid, tc.action, tc.ok)
		}
	}
}

func TestCancelBookingHandlerMethodNotAllowedIncludesAllowHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/bookings/uid_1/cancel", nil)
	recorder := httptest.NewRecorder()

	NewCancelBookingHandler(&recordingBookingRepository{}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != http.MethodGet+", "+http.MethodPost {
		t.Fatalf("Allow = %q", recorder.Header().Get("Allow"))
	}
}

func TestGuestDeclineHandlerGetRendersConfirmationWithoutDeclining(t *testing.T) {
	repo := &recordingBookingRepository{saved: []booking.Booking{{
		UID: "booking_1",
		Guests: []booking.BookingGuest{{
			UID:          "guest_1",
			Status:       booking.BookingGuestStatusInvited,
			DeclineToken: "decline_token",
		}},
	}}}
	req := httptest.NewRequest(http.MethodGet, "/bookings/booking_1/guests/guest_1/decline?token=decline_token", nil)
	recorder := httptest.NewRecorder()

	NewGuestDeclineHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "Decline this invitation?") || !strings.Contains(recorder.Body.String(), `method="post"`) || !strings.Contains(recorder.Body.String(), `action="/bookings/booking_1/guests/guest_1/decline?token=decline_token"`) {
		t.Fatalf("body missing decline confirmation form: %s", recorder.Body.String())
	}
	if repo.declineBookingUID != "" || repo.declineGuestUID != "" || repo.declineToken != "" {
		t.Fatalf("decline = %q/%q/%q, want no mutation", repo.declineBookingUID, repo.declineGuestUID, repo.declineToken)
	}
}

func TestGuestDeclineHandlerPostDeclinesGuest(t *testing.T) {
	repo := &recordingBookingRepository{saved: []booking.Booking{{
		UID: "booking_1",
		Guests: []booking.BookingGuest{{
			UID:          "guest_1",
			Status:       booking.BookingGuestStatusInvited,
			DeclineToken: "decline_token",
		}},
	}}}
	req := httptest.NewRequest(http.MethodPost, "/bookings/booking_1/guests/guest_1/decline?token=decline_token", nil)
	recorder := httptest.NewRecorder()

	NewGuestDeclineHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "You have declined this invitation") {
		t.Fatalf("body = %s, want declined page", recorder.Body.String())
	}
	if repo.declineBookingUID != "booking_1" || repo.declineGuestUID != "guest_1" || repo.declineToken != "decline_token" {
		t.Fatalf("decline = %q/%q/%q, want booking_1/guest_1/decline_token", repo.declineBookingUID, repo.declineGuestUID, repo.declineToken)
	}
}

func TestGuestDeclineHandlerPostAlreadyDeclinedIsIdempotent(t *testing.T) {
	repo := &recordingBookingRepository{saved: []booking.Booking{{
		UID: "booking_1",
		Guests: []booking.BookingGuest{{
			UID:          "guest_1",
			Status:       booking.BookingGuestStatusDeclined,
			DeclineToken: "decline_token",
		}},
	}}}
	req := httptest.NewRequest(http.MethodPost, "/bookings/booking_1/guests/guest_1/decline?token=decline_token", nil)
	recorder := httptest.NewRecorder()

	NewGuestDeclineHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "You have declined this invitation") {
		t.Fatalf("body = %s, want declined page", recorder.Body.String())
	}
	if repo.declineBookingUID != "" || repo.declineGuestUID != "" || repo.declineToken != "" {
		t.Fatalf("decline = %q/%q/%q, want no mutation", repo.declineBookingUID, repo.declineGuestUID, repo.declineToken)
	}
}

func TestGuestDeclineHandlerRequiresToken(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodGet, "/bookings/booking_1/guests/guest_1/decline", nil)
	recorder := httptest.NewRecorder()

	NewGuestDeclineHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusBadRequest, "invalid_request", "token is required")
	if repo.declineBookingUID != "" || repo.declineGuestUID != "" || repo.declineToken != "" {
		t.Fatalf("decline = %q/%q/%q, want no mutation", repo.declineBookingUID, repo.declineGuestUID, repo.declineToken)
	}
}

func TestGuestDeclineHandlerReturnsNotFoundForBadTokenOnPost(t *testing.T) {
	repo := &recordingBookingRepository{saved: []booking.Booking{{
		UID: "booking_1",
		Guests: []booking.BookingGuest{{
			UID:          "guest_1",
			Status:       booking.BookingGuestStatusInvited,
			DeclineToken: "decline_token",
		}},
	}}}
	req := httptest.NewRequest(http.MethodPost, "/bookings/booking_1/guests/guest_1/decline?token=bad_token", nil)
	recorder := httptest.NewRecorder()

	NewGuestDeclineHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusNotFound, "not_found", "booking guest not found")
}

func TestManualPaymentConfirmHandlerConfirmsPaidBooking(t *testing.T) {
	paidAt := time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC)
	repo := &recordingBookingRepository{
		confirmed: booking.Booking{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			Status:            booking.BookingStatusConfirmed,
			PaymentStatus:     booking.PaymentStatusPaid,
			PaymentProviderID: "manual_123",
			PaidAt:            paidAt,
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
			CreatedAt:         time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		},
	}
	req := httptest.NewRequest(http.MethodPost, "/payments/manual/manual_123/confirm", nil)
	req = req.WithContext(auth.WithCurrentUser(req.Context(), auth.CurrentUser{UID: "admin_uid", Email: "admin@example.com"}))
	recorder := httptest.NewRecorder()

	NewManualPaymentConfirmHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if repo.confirmProviderID != "manual_123" || repo.confirmPaidAt.IsZero() || repo.confirmBy != "admin_uid" || repo.confirmByEmail != "admin@example.com" {
		t.Fatalf("confirm = %q/%v/%q/%q, want manual_123/non-zero authenticated actor", repo.confirmProviderID, repo.confirmPaidAt, repo.confirmBy, repo.confirmByEmail)
	}
	if !strings.Contains(recorder.Body.String(), `"payment_status":"paid"`) || !strings.Contains(recorder.Body.String(), `"paid_at":"2026-01-01T12:05:00Z"`) {
		t.Fatalf("body = %s, want paid booking", recorder.Body.String())
	}
}

func TestManualPaymentConfirmRouteRejectsUnauthenticatedRequest(t *testing.T) {
	repo := &recordingBookingRepository{}
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/payments/manual/manual_123/confirm", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
	if repo.confirmProviderID != "" {
		t.Fatalf("confirm provider ID = %q, want no confirmation", repo.confirmProviderID)
	}
}

func TestManualPaymentConfirmRouteAllowsAdminSession(t *testing.T) {
	repo := &recordingBookingRepository{
		confirmed: booking.Booking{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			Status:            booking.BookingStatusConfirmed,
			PaymentStatus:     booking.PaymentStatusPaid,
			PaymentProviderID: "manual_123",
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
			CreatedAt:         time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		},
	}
	req := httptest.NewRequest(http.MethodPost, "/payments/manual/manual_123/confirm", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if repo.confirmProviderID != "manual_123" || repo.confirmPaidAt.IsZero() {
		t.Fatalf("confirm = %q/%v, want manual_123/non-zero", repo.confirmProviderID, repo.confirmPaidAt)
	}
}

func TestManualPaymentConfirmHandlerSendsConfirmationEmail(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{
			PageSlug:       "sales",
			Slug:           "intro-call",
			Name:           "Intro Call",
			OrganizerEmail: "host@example.com",
		},
		confirmed: booking.Booking{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			Status:            booking.BookingStatusConfirmed,
			PaymentStatus:     booking.PaymentStatusPaid,
			PaymentProviderID: "manual_123",
			PaidAt:            time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC),
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
			CreatedAt:         time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		},
	}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	recorder := httptest.NewRecorder()

	NewManualPaymentConfirmHandlerWithNotifier(repo, &notifier).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/payments/manual/manual_123/confirm", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if len(repo.emailSent) != 1 || repo.emailSent[0].kind != email.DeliveryBookingConfirmation || repo.emailSent[0].recipient != "ada@example.com" {
		t.Fatalf("email sent = %#v, want booking confirmation", repo.emailSent)
	}
	if len(sender.messages) != 1 || !strings.Contains(sender.messages[0].TextBody, "Payment confirmed. Your booking is confirmed/paid.") {
		t.Fatalf("confirmation email = %#v, want payment received copy", sender.messages)
	}
}

func TestManualPaymentConfirmHandlerSendsHostPaymentConfirmedEmail(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{
			PageSlug:       "sales",
			Slug:           "intro-call",
			Name:           "Intro Call",
			HostUserUID:    "host_uid",
			OrganizerEmail: "host@example.com",
		},
		hostEmails: map[string]string{"host_uid": "host@example.com"},
		confirmed: booking.Booking{
			UID:               "uid_1",
			ManageToken:       "manage_token",
			PageSlug:          "sales",
			EventSlug:         "intro-call",
			Status:            booking.BookingStatusConfirmed,
			PaymentStatus:     booking.PaymentStatusPaid,
			PaymentProviderID: "manual_123",
			PaymentReference:  "transfer ABC-123",
			CustomerName:      "Ada Lovelace",
			CustomerEmail:     "ada@example.com",
			Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
			CreatedAt:         time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		},
	}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	recorder := httptest.NewRecorder()

	NewManualPaymentConfirmHandlerWithPublicURL(repo, &notifier, "https://meet.example.com").ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/payments/manual/manual_123/confirm", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	assertEmailDelivery(t, repo.emailSent, email.DeliveryBookingConfirmation, "ada@example.com")
	assertEmailDelivery(t, repo.emailSent, email.DeliveryHostPaymentConfirmed, "host@example.com")
	if len(sender.messages) != 2 || !strings.Contains(sender.messages[1].TextBody, "Workspace booking: https://meet.example.com/app/pages/sales/workspace/bookings/uid_1") {
		t.Fatalf("messages = %#v, want customer and host payment-confirmed messages", sender.messages)
	}
}

func TestManualPaymentConfirmHandlerUsesPublicURL(t *testing.T) {
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", Slug: "intro-call", Name: "Intro Call", OrganizerEmail: "host@example.com"},
		confirmed: booking.Booking{
			UID:           "uid_1",
			ManageToken:   "manage_token",
			PageSlug:      "sales",
			EventSlug:     "intro-call",
			Status:        booking.BookingStatusConfirmed,
			PaymentStatus: booking.PaymentStatusPaid,
			CustomerName:  "Ada Lovelace",
			CustomerEmail: "ada@example.com",
			Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
			CreatedAt:     time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		},
	}
	notifier := email.NewNotifier(email.NoopSender{}, repo)
	recorder := httptest.NewRecorder()

	NewManualPaymentConfirmHandlerWithPublicURL(repo, &notifier, "https://meet.example.com").ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/payments/manual/manual_123/confirm", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"manage_url":"https://meet.example.com/bookings/uid_1/manage?token=manage_token"`) {
		t.Fatalf("body = %s, want absolute manage_url", recorder.Body.String())
	}
}

func TestManualPaymentConfirmHandlerReturnsNotFound(t *testing.T) {
	repo := &recordingBookingRepository{confirmErr: errors.New("booking not found")}
	req := httptest.NewRequest(http.MethodPost, "/payments/manual/manual_missing/confirm", nil)
	recorder := httptest.NewRecorder()

	NewManualPaymentConfirmHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusNotFound, "not_found", "booking not found")
}

type recordingBookingRepository struct {
	saved                 []booking.Booking
	listed                []booking.Booking
	events                []booking.EventConfig
	listErr               error
	busy                  []booking.TimeRange
	busyErr               error
	saveErr               error
	eventConfig           booking.EventConfig
	eventErr              error
	cancelUID             string
	cancelToken           string
	cancelErr             error
	rescheduleUID         string
	rescheduleToken       string
	rescheduleErr         error
	paymentReferenceUID   string
	paymentReferenceToken string
	paymentReference      string
	paymentEvents         map[string][]booking.PaymentEvent
	forceUID              string
	forceBy               string
	forceByEmail          string
	forceErr              error
	declineBookingUID     string
	declineGuestUID       string
	declineToken          string
	declineErr            error
	confirmProviderID     string
	confirmPaidAt         time.Time
	confirmBy             string
	confirmByEmail        string
	confirmed             booking.Booking
	confirmErr            error
	hostEmails            map[string]string
	emailSent             []recordedEmailDelivery
	emailFailed           []recordedEmailDelivery
	calendarSources       []calendar.Source
	calendarBusy          []calendar.BusyWindow
	sessions              map[string]auth.CurrentUser
	pageAccess            bool
	pageAccessBySlug      map[string]bool
	adminCount            int
	adminCountSet         bool
	databaseErr           error
	migrationCurrent      int
	migrationExpected     int
	migrationErr          error
}

type recordedEmailDelivery struct {
	bookingUID string
	kind       string
	recipient  string
	errorText  string
}

func assertEmailDelivery(t *testing.T, deliveries []recordedEmailDelivery, kind, recipient string) {
	t.Helper()
	for _, delivery := range deliveries {
		if delivery.kind == kind && delivery.recipient == recipient {
			return
		}
	}
	t.Fatalf("email deliveries = %#v, want %s to %s", deliveries, kind, recipient)
}

func (repo *recordingBookingRepository) SaveEventConfig(config booking.EventConfig) error {
	repo.eventConfig = config
	return nil
}

func (repo *recordingBookingRepository) CreateEventConfig(config booking.EventConfig) error {
	return repo.SaveEventConfig(config)
}

func (repo *recordingBookingRepository) BusyWindows(start, end time.Time) ([]booking.TimeRange, error) {
	if repo.busyErr != nil {
		return nil, repo.busyErr
	}

	return repo.busy, nil
}

func (repo *recordingBookingRepository) BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]booking.TimeRange, error) {
	return repo.BusyWindows(start, end)
}

func (repo *recordingBookingRepository) SaveBooking(saved booking.Booking) error {
	if repo.saveErr != nil {
		return repo.saveErr
	}

	repo.saved = append(repo.saved, saved)
	return nil
}

func (repo *recordingBookingRepository) CancelBooking(uid, manageToken string) error {
	if repo.cancelErr != nil {
		return repo.cancelErr
	}

	repo.cancelUID = uid
	repo.cancelToken = manageToken
	for i := range repo.listed {
		if repo.listed[i].UID == uid && repo.listed[i].ManageToken == manageToken {
			repo.listed[i].Status = booking.BookingStatusCancelled
			repo.listed[i].Sequence++
		}
	}
	return nil
}

func (repo *recordingBookingRepository) RescheduleBooking(uid, manageToken string, start, end time.Time) (booking.Booking, error) {
	if repo.rescheduleErr != nil {
		return booking.Booking{}, repo.rescheduleErr
	}
	repo.rescheduleUID = uid
	repo.rescheduleToken = manageToken
	for i := range repo.saved {
		if repo.saved[i].UID == uid && repo.saved[i].ManageToken == manageToken {
			repo.saved[i].Start = start
			repo.saved[i].End = end
			repo.saved[i].Sequence++
			return repo.saved[i], nil
		}
	}
	for i := range repo.listed {
		if repo.listed[i].UID == uid && repo.listed[i].ManageToken == manageToken {
			repo.listed[i].Start = start
			repo.listed[i].End = end
			repo.listed[i].Sequence++
			return repo.listed[i], nil
		}
	}
	return booking.Booking{}, errors.New("booking not found")
}

func (repo *recordingBookingRepository) UpdatePaymentReference(uid, manageToken, reference string, now time.Time) (booking.Booking, error) {
	for i := range repo.listed {
		b := repo.listed[i]
		if b.UID == uid && b.ManageToken == manageToken && b.Status == booking.BookingStatusPending && b.PaymentStatus == booking.PaymentStatusPending && b.ExpiresAt.After(now) {
			repo.paymentReferenceUID = uid
			repo.paymentReferenceToken = manageToken
			repo.paymentReference = strings.TrimSpace(reference)
			repo.listed[i].PaymentReference = repo.paymentReference
			return repo.listed[i], nil
		}
	}
	return booking.Booking{}, errors.New("booking cannot accept payment reference")
}

func (repo *recordingBookingRepository) ListBookings(start, end time.Time) ([]booking.Booking, error) {
	if repo.listErr != nil {
		return nil, repo.listErr
	}

	return repo.listed, nil
}

func (repo *recordingBookingRepository) ListBookingsForPage(pageSlug string, start, end time.Time) ([]booking.Booking, error) {
	if repo.listErr != nil {
		return nil, repo.listErr
	}

	bookings := make([]booking.Booking, 0, len(repo.listed))
	for _, b := range repo.listed {
		if b.PageSlug == pageSlug {
			bookings = append(bookings, b)
		}
	}

	return bookings, nil
}

func (repo *recordingBookingRepository) LoadBookingByUIDAndManageToken(uid, manageToken string) (booking.Booking, error) {
	for _, saved := range repo.saved {
		if saved.UID == uid && saved.ManageToken == manageToken {
			return saved, nil
		}
	}
	for _, listed := range repo.listed {
		if listed.UID == uid && listed.ManageToken == manageToken {
			return listed, nil
		}
	}

	return booking.Booking{}, errors.New("booking not found")
}

func (repo *recordingBookingRepository) LoadBookingByUID(uid string) (booking.Booking, error) {
	for _, saved := range repo.saved {
		if saved.UID == uid {
			return saved, nil
		}
	}
	for _, listed := range repo.listed {
		if listed.UID == uid {
			return listed, nil
		}
	}

	return booking.Booking{}, errors.New("booking not found")
}

func (repo *recordingBookingRepository) LoadPaymentEventsForBooking(bookingUID string) ([]booking.PaymentEvent, error) {
	if repo.paymentEvents == nil {
		return nil, nil
	}
	return repo.paymentEvents[bookingUID], nil
}

func (repo *recordingBookingRepository) ForceCancelBooking(uid, actorUID, actorEmail string) error {
	if repo.forceErr != nil {
		return repo.forceErr
	}

	repo.forceUID = uid
	repo.forceBy = actorUID
	repo.forceByEmail = actorEmail
	for i := range repo.listed {
		if repo.listed[i].UID == uid {
			repo.listed[i].Status = booking.BookingStatusCancelled
			repo.listed[i].Sequence++
		}
	}
	return nil
}

func (repo *recordingBookingRepository) DeclineBookingGuest(bookingUID, guestUID, declineToken string, respondedAt time.Time) error {
	if repo.declineErr != nil {
		return repo.declineErr
	}

	repo.declineBookingUID = bookingUID
	repo.declineGuestUID = guestUID
	repo.declineToken = declineToken
	return nil
}

func (repo *recordingBookingRepository) ConfirmPaidBooking(providerID string, paidAt time.Time, actorUID, actorEmail string) (booking.Booking, error) {
	if repo.confirmErr != nil {
		return booking.Booking{}, repo.confirmErr
	}

	repo.confirmProviderID = providerID
	repo.confirmPaidAt = paidAt
	repo.confirmBy = actorUID
	repo.confirmByEmail = actorEmail
	return repo.confirmed, nil
}

func (repo *recordingBookingRepository) ExpirePendingPaidBookings(now time.Time) (int64, error) {
	var count int64
	for i := range repo.listed {
		b := repo.listed[i]
		if b.Status == booking.BookingStatusPending && b.PaymentStatus == booking.PaymentStatusPending && !b.ExpiresAt.IsZero() && !b.ExpiresAt.After(now) {
			repo.listed[i].Status = booking.BookingStatusExpired
			count++
		}
	}
	return count, nil
}

func (repo *recordingBookingRepository) RecordEmailDeliverySent(bookingUID, kind, recipient string, sentAt time.Time) error {
	repo.emailSent = append(repo.emailSent, recordedEmailDelivery{bookingUID: bookingUID, kind: kind, recipient: recipient})
	return nil
}

func (repo *recordingBookingRepository) RecordEmailDeliveryFailed(bookingUID, kind, recipient, errorText string, attemptedAt time.Time) error {
	repo.emailFailed = append(repo.emailFailed, recordedEmailDelivery{bookingUID: bookingUID, kind: kind, recipient: recipient, errorText: errorText})
	return nil
}

func (repo *recordingBookingRepository) LoadUserEmailByUID(uid string) (string, error) {
	if repo.hostEmails == nil {
		return "", errors.New("user not found")
	}
	emailAddress := strings.TrimSpace(repo.hostEmails[uid])
	if emailAddress == "" {
		return "", errors.New("user not found")
	}
	return emailAddress, nil
}

func (repo *recordingBookingRepository) SaveCalendarSource(source calendar.Source) (calendar.Source, error) {
	if source.UID == "" {
		source.UID = source.HostUserUID + ":" + source.Name
	}
	for i := range repo.calendarSources {
		if repo.calendarSources[i].HostUserUID == source.HostUserUID && repo.calendarSources[i].Name == source.Name {
			repo.calendarSources[i] = source
			return source, nil
		}
	}
	repo.calendarSources = append(repo.calendarSources, source)
	return source, nil
}

func (repo *recordingBookingRepository) SaveCalendarSyncResult(source calendar.Source) error {
	return nil
}

func (repo *recordingBookingRepository) ListCalendarSourcesForHost(hostUserUID string) ([]calendar.Source, error) {
	sources := make([]calendar.Source, 0, len(repo.calendarSources))
	for _, source := range repo.calendarSources {
		if source.HostUserUID == hostUserUID {
			sources = append(sources, source)
		}
	}
	return sources, nil
}

func (repo *recordingBookingRepository) ReplaceCalendarBusyWindows(source calendar.Source, busy []calendar.BusyWindow) error {
	repo.calendarBusy = busy
	return nil
}

func (repo *recordingBookingRepository) LoadEventConfigBySlug(slug string) (booking.EventConfig, error) {
	if repo.eventErr != nil {
		return booking.EventConfig{}, repo.eventErr
	}

	if repo.eventConfig.Slug != slug {
		return booking.EventConfig{}, errors.New("event config not found")
	}

	return repo.eventConfig, nil
}

func (repo *recordingBookingRepository) LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error) {
	if repo.eventErr != nil {
		return booking.EventConfig{}, repo.eventErr
	}

	if repo.eventConfig.PageSlug != pageSlug || repo.eventConfig.Slug != eventSlug {
		return booking.EventConfig{}, errors.New("event config not found")
	}

	return repo.eventConfig, nil
}

func (repo *recordingBookingRepository) ListEventConfigsByPageSlug(pageSlug string) ([]booking.EventConfig, error) {
	if repo.eventErr != nil {
		return nil, repo.eventErr
	}

	configs := make([]booking.EventConfig, 0, len(repo.events))
	for _, config := range repo.events {
		if config.PageSlug == pageSlug {
			configs = append(configs, config)
		}
	}
	if len(configs) == 0 && repo.eventConfig.PageSlug == pageSlug {
		configs = append(configs, repo.eventConfig)
	}

	return configs, nil
}

func (repo *recordingBookingRepository) AdminCount() (int, error) {
	if repo.adminCountSet {
		return repo.adminCount, nil
	}
	return 1, nil
}

func (repo *recordingBookingRepository) BootstrapAdmin(email, name, passwordHash string) (auth.CurrentUser, error) {
	return auth.CurrentUser{ID: 1, Email: email, Name: name, IsAdmin: true, PasswordHash: passwordHash}, nil
}

func (repo *recordingBookingRepository) LoadLoginUserByEmail(email string) (auth.CurrentUser, error) {
	hash, _ := auth.HashPassword("secret")
	return auth.CurrentUser{ID: 1, Email: email, Name: "Admin", IsAdmin: true, PasswordHash: hash}, nil
}

func (repo *recordingBookingRepository) CreateSession(tokenHash string, userID int64, expiresAt time.Time) error {
	if repo.sessions == nil {
		repo.sessions = map[string]auth.CurrentUser{}
	}
	repo.sessions[tokenHash] = auth.CurrentUser{ID: userID, Email: "admin@example.com", Name: "Admin", IsAdmin: true}
	return nil
}

func (repo *recordingBookingRepository) LoadSession(tokenHash string, now time.Time) (auth.CurrentUser, error) {
	if repo.sessions != nil {
		if user, ok := repo.sessions[tokenHash]; ok {
			return user, nil
		}
	}
	return auth.CurrentUser{}, errors.New("session not found")
}

func (repo *recordingBookingRepository) DeleteSession(tokenHash string) error {
	delete(repo.sessions, tokenHash)
	return nil
}

func (repo *recordingBookingRepository) UserCanAccessPage(userID int64, pageSlug string) (bool, error) {
	if repo.pageAccessBySlug != nil {
		return repo.pageAccessBySlug[pageSlug], nil
	}
	return repo.pageAccess, nil
}

func (repo *recordingBookingRepository) CheckDatabase() error {
	return repo.databaseErr
}

func (repo *recordingBookingRepository) MigrationState() (int, int, error) {
	current := repo.migrationCurrent
	if current == 0 {
		current = 20
	}
	expected := repo.migrationExpected
	if expected == 0 {
		expected = 20
	}
	return current, expected, repo.migrationErr
}

func addAdminSession(req *http.Request, repo *recordingBookingRepository) {
	token := "test-session"
	if repo.sessions == nil {
		repo.sessions = map[string]auth.CurrentUser{}
	}
	repo.sessions[auth.HashSessionToken(token)] = auth.CurrentUser{ID: 1, Email: "admin@example.com", Name: "Admin", IsAdmin: true}
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	req.Header.Set("Origin", "http://"+req.Host)
}
