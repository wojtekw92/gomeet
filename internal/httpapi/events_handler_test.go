package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/email"
)

func TestEventSlotsReturnsSlotsFromPersistedConfig(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	req := httptest.NewRequest(http.MethodGet, "/events/intro-call/slots?date=2030-01-07", nil)
	recorder := httptest.NewRecorder()

	NewEventHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	want := `{"slots":[{"start":"2030-01-07T09:00:00+01:00","end":"2030-01-07T09:30:00+01:00"},{"start":"2030-01-07T09:30:00+01:00","end":"2030-01-07T10:00:00+01:00"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestEventSlotsRequiresDate(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	req := httptest.NewRequest(http.MethodGet, "/events/intro-call/slots", nil)
	recorder := httptest.NewRecorder()

	NewEventHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusBadRequest, "invalid_request", "date is required; use ?date=YYYY-MM-DD")
}

func TestPageEventSlotsRequiresDate(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	req := httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/slots", nil)
	recorder := httptest.NewRecorder()

	NewPageEventHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusBadRequest, "invalid_request", "date is required; use ?date=YYYY-MM-DD")
}

func TestEventBookingUsesPersistedConfig(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"customer_phone": "+48123123123"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", body)
	recorder := httptest.NewRecorder()

	NewEventHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d bookings, want 1", len(repo.saved))
	}
	if got := repo.saved[0].Start.Format(time.RFC3339); got != "2030-01-07T09:00:00+01:00" {
		t.Fatalf("booking start = %s", got)
	}
	if repo.saved[0].EventSlug != "intro-call" {
		t.Fatalf("event slug = %q, want intro-call", repo.saved[0].EventSlug)
	}
	if repo.saved[0].OrganizerEmail != "host@example.com" || repo.saved[0].Sequence != 0 {
		t.Fatalf("organizer/sequence = %q/%d, want host@example.com/0", repo.saved[0].OrganizerEmail, repo.saved[0].Sequence)
	}
}

func TestEventBookingUsesPublicURLForManageURL(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", body)
	recorder := httptest.NewRecorder()

	NewEventHandlerWithPublicURL(repo, nil, nil, "https://meet.example.com/").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"manage_url":"https://meet.example.com/bookings/`) {
		t.Fatalf("body = %s, want absolute manage_url", recorder.Body.String())
	}
}

func TestEventBookingSucceedsWhenEmailSenderFails(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	notifier := email.NewNotifier(failingSender{}, repo)
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", body)
	recorder := httptest.NewRecorder()

	NewEventHandlerWithNotifier(repo, nil, &notifier).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d bookings, want 1", len(repo.saved))
	}
	if len(repo.emailFailed) != 1 || repo.emailFailed[0].kind != email.DeliveryBookingConfirmation {
		t.Fatalf("email failures = %#v, want confirmation failure", repo.emailFailed)
	}
}

func TestPageEventBookingSendsHostNotificationForFreeBooking(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := &recordingBookingRepository{eventConfig: config, hostEmails: map[string]string{"host_a": "host@example.com"}}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	recorder := httptest.NewRecorder()

	NewPageEventHandlerWithNotifier(repo, nil, &notifier).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	assertEmailDelivery(t, repo.emailSent, email.DeliveryBookingConfirmation, "ada@example.com")
	assertEmailDelivery(t, repo.emailSent, email.DeliveryHostBookingConfirmed, "host@example.com")
	if len(sender.messages) != 2 || sender.messages[1].Subject != "Booking confirmed: Intro Call" {
		t.Fatalf("messages = %#v, want customer and host confirmation", sender.messages)
	}
}

type failingSender struct{}

func (failingSender) Send(context.Context, email.Message) error {
	return errors.New("smtp unavailable")
}

func TestPageEventBookingStoresPageHostAndEvent(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := &recordingBookingRepository{eventConfig: config}
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body)
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d bookings, want 1", len(repo.saved))
	}
	if repo.saved[0].PageSlug != "sales" || repo.saved[0].HostUserUID != "host_a" || repo.saved[0].EventSlug != "intro-call" {
		t.Fatalf("saved booking = %#v, want sales/host_a/intro-call", repo.saved[0])
	}
}

func TestPageEventBookingForPaidEventReturnsCheckoutURL(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	repo := &recordingBookingRepository{eventConfig: config}
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body)
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d bookings, want 1", len(repo.saved))
	}
	saved := repo.saved[0]
	if saved.Status != booking.BookingStatusPending || saved.PaymentStatus != booking.PaymentStatusPending {
		t.Fatalf("status/payment_status = %q/%q, want pending/pending", saved.Status, saved.PaymentStatus)
	}
	if saved.PaymentProviderID == "" || saved.ExpiresAt.IsZero() {
		t.Fatalf("saved booking missing payment fields: %#v", saved)
	}
	if !strings.Contains(recorder.Body.String(), `"checkout_url":"/payments/manual/`) {
		t.Fatalf("body = %s, want checkout_url", recorder.Body.String())
	}
}

func TestPageEventBookingForPaidEventSendsPendingPaymentEmail(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	config.PaymentInstructions = "Send a bank transfer to ACME before the hold expires."
	repo := &recordingBookingRepository{eventConfig: config}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifierWithPublicURL(sender, repo, "https://meet.example.com")
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"guest_emails": ["grace@example.com"]
	}`)
	recorder := httptest.NewRecorder()

	NewPageEventHandlerWithPublicURL(repo, nil, &notifier, "https://meet.example.com").ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if len(sender.messages) != 2 {
		t.Fatalf("sent messages = %d, want customer and guest", len(sender.messages))
	}
	customerBody := sender.messages[0].TextBody
	for _, want := range []string{"Payment hold expires:", "Payment instructions: Send a bank transfer", "Manage booking and add a payment reference:", "transfer title, reference number, or note"} {
		if !strings.Contains(customerBody, want) {
			t.Fatalf("pending paid email missing %q: %q", want, customerBody)
		}
	}
	if len(repo.emailSent) != 2 || repo.emailSent[0].kind != email.DeliveryBookingPendingPaid || repo.emailSent[1].kind != email.DeliveryBookingPendingPaid {
		t.Fatalf("email deliveries = %#v, want pending paid", repo.emailSent)
	}
}

func TestPageEventBookingForPaidEventSendsHostPendingHoldNotification(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	config.PaymentInstructions = "Send a bank transfer to ACME before the hold expires."
	repo := &recordingBookingRepository{eventConfig: config, hostEmails: map[string]string{"host_a": "host@example.com"}}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifierWithPublicURL(sender, repo, "https://meet.example.com")
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	recorder := httptest.NewRecorder()

	NewPageEventHandlerWithPublicURL(repo, nil, &notifier, "https://meet.example.com").ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	assertEmailDelivery(t, repo.emailSent, email.DeliveryBookingPendingPaid, "ada@example.com")
	assertEmailDelivery(t, repo.emailSent, email.DeliveryHostPaidHold, "host@example.com")
	hostBody := sender.messages[len(sender.messages)-1].TextBody
	for _, want := range []string{"Payment deadline:", "Payment instructions: Send a bank transfer", "Workspace booking: https://meet.example.com/app/pages/sales/workspace/bookings/"} {
		if !strings.Contains(hostBody, want) {
			t.Fatalf("host paid hold email missing %q: %q", want, hostBody)
		}
	}
}

type messageRecordingSender struct {
	messages []email.Message
}

func (s *messageRecordingSender) Send(_ context.Context, msg email.Message) error {
	s.messages = append(s.messages, msg)
	return nil
}

func TestEventBookingRejectsClientAvailability(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	body := strings.NewReader(`{
		"start_at": "2030-01-07T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"availability": []
	}`)
	req := httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", body)
	recorder := httptest.NewRecorder()

	NewEventHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "unknown field") {
		t.Fatalf("body = %q, want unknown field", recorder.Body.String())
	}
}

func TestEventBookingRejectsInvalidCustomerAndGuestInput(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "long customer name",
			body: `{"start_at":"2030-01-07T09:00:00+01:00","customer_name":"` + strings.Repeat("a", 201) + `","customer_email":"ada@example.com"}`,
			want: "customer name must be at most 200 characters",
		},
		{
			name: "invalid customer email",
			body: `{"start_at":"2030-01-07T09:00:00+01:00","customer_name":"Ada Lovelace","customer_email":"not-an-email"}`,
			want: "customer email must be a valid email address",
		},
		{
			name: "long customer phone",
			body: `{"start_at":"2030-01-07T09:00:00+01:00","customer_name":"Ada Lovelace","customer_email":"ada@example.com","customer_phone":"` + strings.Repeat("1", 51) + `"}`,
			want: "customer phone must be at most 50 characters",
		},
		{
			name: "long customer notes",
			body: `{"start_at":"2030-01-07T09:00:00+01:00","customer_name":"Ada Lovelace","customer_email":"ada@example.com","customer_notes":"` + strings.Repeat("a", 2001) + `"}`,
			want: "customer notes must be at most 2000 characters",
		},
		{
			name: "too many guests",
			body: `{"start_at":"2030-01-07T09:00:00+01:00","customer_name":"Ada Lovelace","customer_email":"ada@example.com","guest_emails":["a@example.com","b@example.com","c@example.com","d@example.com","e@example.com","f@example.com","g@example.com","h@example.com","i@example.com","j@example.com","k@example.com"]}`,
			want: "guest emails must contain at most 10 addresses",
		},
		{
			name: "invalid guest email",
			body: `{"start_at":"2030-01-07T09:00:00+01:00","customer_name":"Ada Lovelace","customer_email":"ada@example.com","guest_emails":["not-an-email"]}`,
			want: "guest email 1 must be a valid email address",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(tt.body))

			NewEventHandler(repo).ServeHTTP(recorder, request)

			assertJSONError(t, recorder, http.StatusBadRequest, "invalid_request", tt.want)
			if len(repo.saved) != 0 {
				t.Fatalf("saved %d bookings, want 0", len(repo.saved))
			}
		})
	}
}

func TestEventSlotsReturnsNotFoundForMissingSlug(t *testing.T) {
	repo := &recordingBookingRepository{eventErr: errors.New("event config not found")}
	req := httptest.NewRequest(http.MethodGet, "/events/missing/slots?date=2030-01-07", nil)
	recorder := httptest.NewRecorder()

	NewEventHandler(repo).ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusNotFound, "not_found", "event config not found")
}

func TestEventHandlersMethodNotAllowedIncludesAllowHeader(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}

	slots := httptest.NewRecorder()
	NewEventHandler(repo).ServeHTTP(slots, httptest.NewRequest(http.MethodPost, "/events/intro-call/slots?date=2030-01-07", nil))
	if slots.Code != http.StatusMethodNotAllowed {
		t.Fatalf("slots status = %d, want %d", slots.Code, http.StatusMethodNotAllowed)
	}
	if slots.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("slots Allow = %q, want %q", slots.Header().Get("Allow"), http.MethodGet)
	}

	bookings := httptest.NewRecorder()
	NewEventHandler(repo).ServeHTTP(bookings, httptest.NewRequest(http.MethodGet, "/events/intro-call/bookings", nil))
	if bookings.Code != http.StatusMethodNotAllowed {
		t.Fatalf("bookings status = %d, want %d", bookings.Code, http.StatusMethodNotAllowed)
	}
	if bookings.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("bookings Allow = %q, want %q", bookings.Header().Get("Allow"), http.MethodPost)
	}
}

func publicEventConfig() booking.EventConfig {
	return booking.EventConfig{
		OrganizerEmail: "host@example.com",
		Slug:           "intro-call",
		Name:           "Intro Call",
		Timezone:       "Europe/Warsaw",
		Duration:       30 * time.Minute,
		SlotInterval:   30 * time.Minute,
		MaxFuture:      10 * 365 * 24 * time.Hour,
		Availability:   []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}},
	}
}
