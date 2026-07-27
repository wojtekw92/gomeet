package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/email"
)

func TestAdminBookingsListsBookingsWithSession(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{{
		UID:               "uid_1",
		ManageToken:       "secret_token",
		EventSlug:         "intro-call",
		Status:            booking.BookingStatusConfirmed,
		PaymentStatus:     booking.PaymentStatusPaid,
		PaymentProviderID: "provider_123",
		PaidAt:            time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC),
		CustomerName:      "Ada Lovelace",
		CustomerEmail:     "ada@example.com",
		CustomerPhone:     "+48123123123",
		Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
		End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
		CreatedAt:         time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
	}}}
	req := httptest.NewRequest(http.MethodGet, "/admin/bookings?start=2026-01-12T08:00:00Z&end=2026-01-12T10:00:00Z", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	want := `{"bookings":[{"uid":"uid_1","page_slug":"","host_user_uid":"","event_slug":"intro-call","status":"confirmed","payment_status":"paid","payment_provider_id":"provider_123","customer_name":"Ada Lovelace","customer_email":"ada@example.com","customer_phone":"+48123123123","customer_notes":"","start":"2026-01-12T09:00:00Z","end":"2026-01-12T09:30:00Z","created_at":"2026-01-01T12:00:00Z","paid_at":"2026-01-01T12:05:00Z"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
	if strings.Contains(recorder.Body.String(), "manage_token") || strings.Contains(recorder.Body.String(), "manage_url") {
		t.Fatalf("body exposes management secret: %s", recorder.Body.String())
	}
}

func TestAdminPageBookingsListsOnlyPageBookings(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{
		{
			UID:           "uid_1",
			PageSlug:      "sales",
			HostUserUID:   "host_a",
			EventSlug:     "intro-call",
			Status:        booking.BookingStatusConfirmed,
			PaymentStatus: booking.PaymentStatusNone,
			CustomerName:  "Ada Lovelace",
			CustomerEmail: "ada@example.com",
			Start:         time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:           time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
			CreatedAt:     time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		},
		{
			UID:               "uid_2",
			PageSlug:          "support",
			HostUserUID:       "host_b",
			EventSlug:         "intro-call",
			Status:            booking.BookingStatusConfirmed,
			PaymentStatus:     booking.PaymentStatusPending,
			PaymentProviderID: "provider_456",
			ExpiresAt:         time.Date(2026, time.January, 1, 12, 10, 0, 0, time.UTC),
			CustomerName:      "Grace Hopper",
			CustomerEmail:     "grace@example.com",
			Start:             time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC),
			End:               time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC),
			CreatedAt:         time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		},
	}}
	req := httptest.NewRequest(http.MethodGet, "/admin/pages/support/bookings?start=2026-01-12T08:00:00Z&end=2026-01-12T10:00:00Z", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	want := `{"bookings":[{"uid":"uid_2","page_slug":"support","host_user_uid":"host_b","event_slug":"intro-call","status":"confirmed","payment_status":"pending","payment_provider_id":"provider_456","customer_name":"Grace Hopper","customer_email":"grace@example.com","customer_phone":"","customer_notes":"","start":"2026-01-12T09:00:00Z","end":"2026-01-12T09:30:00Z","created_at":"2026-01-01T12:00:00Z","expires_at":"2026-01-01T12:10:00Z"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestAdminBookingsRejectsUnauthorizedRequest(t *testing.T) {
	recorder := httptest.NewRecorder()

	NewRouter(&recordingBookingRepository{}, "secret").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/bookings?start=2026-01-12T08:00:00Z&end=2026-01-12T10:00:00Z", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAdminBookingsRequiresSession(t *testing.T) {
	recorder := httptest.NewRecorder()

	NewRouter(&recordingBookingRepository{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/bookings?start=2026-01-12T08:00:00Z&end=2026-01-12T10:00:00Z", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAdminBookingsWrongMethodIncludesAllowHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/admin/bookings", nil)
	repo := &recordingBookingRepository{}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), http.MethodGet)
	}
}

func TestAdminBookingsReturnsBadRequestForInvalidWindow(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/admin/bookings?start=2026-01-12T10:00:00Z&end=2026-01-12T09:00:00Z", nil)
	repo := &recordingBookingRepository{listErr: errors.New("booking list end must be after start")}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestAdminBookingsReturnsServerErrorForRepositoryFailure(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/admin/bookings?start=2026-01-12T08:00:00Z&end=2026-01-12T10:00:00Z", nil)
	repo := &recordingBookingRepository{listErr: errors.New("database unavailable")}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestAdminForceCancelBooking(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/admin/bookings/uid_1/cancel", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNoContent, recorder.Body.String())
	}
	if repo.forceUID != "uid_1" || repo.forceByEmail != "admin@example.com" {
		t.Fatalf("force = %q/%q, want uid_1/admin@example.com", repo.forceUID, repo.forceByEmail)
	}
}

func TestAdminForceCancelNotificationUsesIncrementedSequence(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", HostUserUID: "host_a", OrganizerEmail: "host@example.com", Slug: "intro-call", Name: "Intro Call"},
		hostEmails:  map[string]string{"host_a": "host@example.com"},
		listed: []booking.Booking{{
			UID:            "uid_1",
			PageSlug:       "sales",
			HostUserUID:    "host_a",
			OrganizerEmail: "host@example.com",
			Sequence:       8,
			EventSlug:      "intro-call",
			Status:         booking.BookingStatusConfirmed,
			CustomerEmail:  "ada@example.com",
			Start:          start,
			End:            start.Add(30 * time.Minute),
		}},
	}
	sender := &messageRecordingSender{}
	notifier := email.NewNotifier(sender, repo)
	recorder := httptest.NewRecorder()

	NewAdminBookingHandlerWithNotifier(repo, &notifier).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/admin/bookings/uid_1/cancel", nil))

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	ical := string(sender.messages[0].Attachments[0].Data)
	if !strings.Contains(ical, "SEQUENCE:9\r\n") {
		t.Fatalf("cancellation iCal missing incremented sequence: %s", ical)
	}
}

func TestAdminPageForceCancelRejectsOtherPageBooking(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{{UID: "uid_1", PageSlug: "support"}}}
	req := httptest.NewRequest(http.MethodPost, "/admin/pages/sales/bookings/uid_1/cancel", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusNotFound, "not_found", "booking not found")
	if repo.forceUID != "" {
		t.Fatalf("forceUID = %q, want empty", repo.forceUID)
	}
}

func TestAdminForceCancelWrongMethodIncludesAllowHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/admin/bookings/uid_1/cancel", nil)
	repo := &recordingBookingRepository{}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), http.MethodPost)
	}
}

func TestAdminForceCancelReturnsNotFoundForMissingBooking(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/admin/bookings/missing/cancel", nil)
	repo := &recordingBookingRepository{forceErr: errors.New("booking not found")}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusNotFound, "not_found", "booking not found")
}

func TestAdminForceCancelReturnsServerErrorForRepositoryFailure(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/admin/bookings/uid_1/cancel", nil)
	repo := &recordingBookingRepository{forceErr: errors.New("database unavailable")}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}
