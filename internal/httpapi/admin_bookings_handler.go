package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/email"
)

type adminBookingRepository interface {
	ListBookings(start, end time.Time) ([]booking.Booking, error)
	ListBookingsForPage(pageSlug string, start, end time.Time) ([]booking.Booking, error)
	ForceCancelBooking(uid, actorUID, actorEmail string) error
	LoadBookingByUID(uid string) (booking.Booking, error)
	LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error)
	ExpirePendingPaidBookings(now time.Time) (int64, error)
}

type adminPageRepository interface {
	adminBookingRepository
	eventRepository
}

type adminBookingsResponse struct {
	Bookings []adminBookingItem `json:"bookings"`
}

type adminBookingItem struct {
	UID               string              `json:"uid"`
	PageSlug          string              `json:"page_slug"`
	HostUserUID       string              `json:"host_user_uid"`
	EventSlug         string              `json:"event_slug"`
	Status            string              `json:"status"`
	PaymentStatus     string              `json:"payment_status"`
	PaymentProviderID string              `json:"payment_provider_id"`
	CustomerName      string              `json:"customer_name"`
	CustomerEmail     string              `json:"customer_email"`
	CustomerPhone     string              `json:"customer_phone"`
	CustomerNotes     string              `json:"customer_notes"`
	Guests            []guestResponseItem `json:"guests,omitempty"`
	Start             string              `json:"start"`
	End               string              `json:"end"`
	CreatedAt         string              `json:"created_at"`
	PaidAt            string              `json:"paid_at,omitempty"`
	ExpiresAt         string              `json:"expires_at,omitempty"`
}

func NewAdminPageHandler(repo adminPageRepository) http.Handler {
	return NewAdminPageHandlerWithNotifier(repo, nil)
}

func NewAdminPageHandlerWithNotifier(repo adminPageRepository, notifier *email.Notifier) http.Handler {
	return NewAdminPageHandlerWithPublicURL(repo, notifier, "")
}

func NewAdminPageHandlerWithPublicURL(repo adminPageRepository, notifier *email.Notifier, publicURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageSlug, eventSlug, ok := adminPageEventPath(r.URL.Path)
		if ok {
			switch r.Method {
			case http.MethodGet:
				handleAdminGetPageEvent(w, repo, pageSlug, eventSlug)
			case http.MethodPut:
				handleAdminPutPageEvent(w, r, repo, pageSlug, eventSlug)
			default:
				w.Header().Set("Allow", http.MethodGet+", "+http.MethodPut)
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
			return
		}

		pageSlug, uid, ok := adminPageCancelBookingPath(r.URL.Path)
		if ok {
			handleAdminPageCancelBooking(w, r, repo, notifier, publicURL, pageSlug, uid)
			return
		}

		pageSlug, ok = adminPageBookingsPath(r.URL.Path)
		if ok {
			handleAdminPageBookings(w, r, repo, pageSlug)
			return
		}

		http.NotFound(w, r)
	})
}

func NewAdminBookingHandler(repo adminBookingRepository) http.Handler {
	return NewAdminBookingHandlerWithNotifier(repo, nil)
}

func NewAdminBookingHandlerWithNotifier(repo adminBookingRepository, notifier *email.Notifier) http.Handler {
	return NewAdminBookingHandlerWithPublicURL(repo, notifier, "")
}

func NewAdminBookingHandlerWithPublicURL(repo adminBookingRepository, notifier *email.Notifier, publicURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/bookings" {
			handleAdminBookings(w, r, repo)
			return
		}

		uid, ok := adminCancelBookingUID(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		handleAdminCancelBooking(w, r, repo, notifier, publicURL, uid)
	})
}

func handleAdminBookings(w http.ResponseWriter, r *http.Request, repo adminBookingRepository) {
	if _, err := repo.ExpirePendingPaidBookings(time.Now().UTC()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	handleAdminBookingsWithLoader(w, r, func(start, end time.Time) ([]booking.Booking, error) {
		return repo.ListBookings(start, end)
	})
}

func handleAdminPageBookings(w http.ResponseWriter, r *http.Request, repo adminBookingRepository, pageSlug string) {
	if _, err := repo.ExpirePendingPaidBookings(time.Now().UTC()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	handleAdminBookingsWithLoader(w, r, func(start, end time.Time) ([]booking.Booking, error) {
		return repo.ListBookingsForPage(pageSlug, start, end)
	})
}

func handleAdminBookingsWithLoader(w http.ResponseWriter, r *http.Request, loadBookings func(time.Time, time.Time) ([]booking.Booking, error)) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	start, err := time.Parse(time.RFC3339, r.URL.Query().Get("start"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	end, err := time.Parse(time.RFC3339, r.URL.Query().Get("end"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	bookings, err := loadBookings(start, end)
	if err != nil {
		if strings.Contains(err.Error(), "booking list end must be after start") {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(newAdminBookingsResponse(bookings)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func handleAdminCancelBooking(w http.ResponseWriter, r *http.Request, repo adminBookingRepository, notifier *email.Notifier, publicURL, uid string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	actorUID, actorEmail := currentPaymentActor(r)
	if err := repo.ForceCancelBooking(uid, actorUID, actorEmail); err != nil {
		if strings.Contains(err.Error(), "booking not found") {
			writeJSONError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if notifier != nil {
		if cancelled, err := repo.LoadBookingByUID(uid); err == nil {
			sendCancellationNotification(r.Context(), repo, notifier, cancelled, publicURL)
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

func handleAdminPageCancelBooking(w http.ResponseWriter, r *http.Request, repo adminBookingRepository, notifier *email.Notifier, publicURL, pageSlug, uid string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	loaded, err := repo.LoadBookingByUID(uid)
	if err != nil {
		if strings.Contains(err.Error(), "booking not found") {
			writeJSONError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if loaded.PageSlug != pageSlug {
		writeJSONError(w, http.StatusNotFound, "not_found", "booking not found")
		return
	}

	actorUID, actorEmail := currentPaymentActor(r)
	if err := repo.ForceCancelBooking(uid, actorUID, actorEmail); err != nil {
		if strings.Contains(err.Error(), "booking not found") {
			writeJSONError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if notifier != nil {
		if cancelled, err := repo.LoadBookingByUID(uid); err == nil {
			sendCancellationNotification(r.Context(), repo, notifier, cancelled, publicURL)
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

func adminCancelBookingUID(path string) (string, bool) {
	const prefix = "/admin/bookings/"
	const suffix = "/cancel"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", false
	}

	uid := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	if uid == "" || strings.Contains(uid, "/") {
		return "", false
	}

	return uid, true
}

func adminPageBookingsPath(path string) (string, bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != 4 || parts[0] != "admin" || parts[1] != "pages" || parts[2] == "" || parts[3] != "bookings" {
		return "", false
	}

	return parts[2], true
}

func adminPageCancelBookingPath(path string) (string, string, bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != 6 || parts[0] != "admin" || parts[1] != "pages" || parts[2] == "" || parts[3] != "bookings" || parts[4] == "" || parts[5] != "cancel" {
		return "", "", false
	}

	return parts[2], parts[4], true
}

func newAdminBookingsResponse(bookings []booking.Booking) adminBookingsResponse {
	items := make([]adminBookingItem, 0, len(bookings))
	for _, b := range bookings {
		item := adminBookingItem{
			UID:               b.UID,
			PageSlug:          b.PageSlug,
			HostUserUID:       b.HostUserUID,
			EventSlug:         b.EventSlug,
			Status:            b.Status,
			PaymentStatus:     b.PaymentStatus,
			PaymentProviderID: b.PaymentProviderID,
			CustomerName:      b.CustomerName,
			CustomerEmail:     b.CustomerEmail,
			CustomerPhone:     b.CustomerPhone,
			CustomerNotes:     b.CustomerNotes,
			Guests:            newGuestResponse(b.Guests),
			Start:             b.Start.Format(time.RFC3339),
			End:               b.End.Format(time.RFC3339),
			CreatedAt:         b.CreatedAt.Format(time.RFC3339),
		}
		if !b.PaidAt.IsZero() {
			item.PaidAt = b.PaidAt.Format(time.RFC3339)
		}
		if !b.ExpiresAt.IsZero() {
			item.ExpiresAt = b.ExpiresAt.Format(time.RFC3339)
		}
		items = append(items, item)
	}

	return adminBookingsResponse{Bookings: items}
}
