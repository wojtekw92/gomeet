package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/email"
	"gomeet/internal/links"
	"gomeet/internal/payment"
)

type eventRepository interface {
	bookingRepository
	SaveEventConfig(config booking.EventConfig) error
	LoadEventConfigBySlug(slug string) (booking.EventConfig, error)
	LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error)
}

type eventBookingRequest struct {
	StartAt       string   `json:"start_at"`
	CustomerName  string   `json:"customer_name"`
	CustomerEmail string   `json:"customer_email"`
	CustomerPhone string   `json:"customer_phone"`
	CustomerNotes string   `json:"customer_notes"`
	GuestEmails   []string `json:"guest_emails"`
}

func NewEventHandler(repo eventRepository, providers ...checkoutProvider) http.Handler {
	provider := manualProvider(providers)
	return NewEventHandlerWithNotifier(repo, provider, nil)
}

func NewEventHandlerWithNotifier(repo eventRepository, provider checkoutProvider, notifier *email.Notifier) http.Handler {
	return NewEventHandlerWithPublicURL(repo, provider, notifier, "")
}

func NewEventHandlerWithPublicURL(repo eventRepository, provider checkoutProvider, notifier *email.Notifier, publicURL string) http.Handler {
	provider = defaultProvider(provider)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slug, action, ok := eventPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		switch action {
		case "slots":
			handleEventSlots(w, r, repo, slug)
		case "bookings":
			handleEventBooking(w, r, repo, provider, notifier, publicURL, slug)
		default:
			http.NotFound(w, r)
		}
	})
}

func NewPageEventHandler(repo eventRepository, providers ...checkoutProvider) http.Handler {
	provider := manualProvider(providers)
	return NewPageEventHandlerWithNotifier(repo, provider, nil)
}

func NewPageEventHandlerWithNotifier(repo eventRepository, provider checkoutProvider, notifier *email.Notifier) http.Handler {
	return NewPageEventHandlerWithPublicURL(repo, provider, notifier, "")
}

func NewPageEventHandlerWithPublicURL(repo eventRepository, provider checkoutProvider, notifier *email.Notifier, publicURL string) http.Handler {
	provider = defaultProvider(provider)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageSlug, eventSlug, action, ok := pageEventPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		switch action {
		case "slots":
			handlePageEventSlots(w, r, repo, pageSlug, eventSlug)
		case "bookings":
			handlePageEventBooking(w, r, repo, provider, notifier, publicURL, pageSlug, eventSlug)
		default:
			http.NotFound(w, r)
		}
	})
}

func handleEventSlots(w http.ResponseWriter, r *http.Request, repo eventRepository, slug string) {
	handleEventSlotsWithConfig(w, r, repo, func() (booking.EventConfig, error) {
		return repo.LoadEventConfigBySlug(slug)
	})
}

func handlePageEventSlots(w http.ResponseWriter, r *http.Request, repo eventRepository, pageSlug, eventSlug string) {
	handleEventSlotsWithConfig(w, r, repo, func() (booking.EventConfig, error) {
		return repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	})
}

func handleEventSlotsWithConfig(w http.ResponseWriter, r *http.Request, repo eventRepository, loadConfig func() (booking.EventConfig, error)) {
	setNoStore(w)
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	config, err := loadConfig()
	if err != nil {
		status := eventConfigErrorStatus(err)
		writeJSONError(w, status, errorCodeForStatus(status), err.Error())
		return
	}

	dateText := r.URL.Query().Get("date")
	if dateText == "" {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "date is required; use ?date=YYYY-MM-DD")
		return
	}
	loc, err := time.LoadLocation(config.Timezone)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	date, err := time.ParseInLocation("2006-01-02", dateText, loc)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	slotRequest, err := config.SlotRequest(date, time.Now().UTC())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	dayStart := slotRequest.Date.In(slotRequest.Timezone)
	busy, err := repo.BusyWindowsForHost(config.HostUserUID, dayStart, dayStart.AddDate(0, 0, 1))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	slotRequest.Busy = append(slotRequest.Busy, busy...)

	slots, err := booking.GenerateSlots(slotRequest)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(newSlotResponse(slots)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func handleEventBooking(w http.ResponseWriter, r *http.Request, repo eventRepository, provider checkoutProvider, notifier *email.Notifier, publicURL, slug string) {
	handleEventBookingWithConfig(w, r, repo, provider, notifier, publicURL, func() (booking.EventConfig, error) {
		return repo.LoadEventConfigBySlug(slug)
	})
}

func handlePageEventBooking(w http.ResponseWriter, r *http.Request, repo eventRepository, provider checkoutProvider, notifier *email.Notifier, publicURL, pageSlug, eventSlug string) {
	handleEventBookingWithConfig(w, r, repo, provider, notifier, publicURL, func() (booking.EventConfig, error) {
		return repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	})
}

func handleEventBookingWithConfig(w http.ResponseWriter, r *http.Request, repo eventRepository, provider checkoutProvider, notifier *email.Notifier, publicURL string, loadConfig func() (booking.EventConfig, error)) {
	setNoStore(w)
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var request eventBookingRequest
	if err := decodeJSONBody(r, &request); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	if err := booking.ValidateBookingInput(request.CustomerName, request.CustomerEmail, request.CustomerPhone, request.CustomerNotes, request.GuestEmails); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	startAt, err := time.Parse(time.RFC3339, request.StartAt)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	config, err := loadConfig()
	if err != nil {
		status := eventConfigErrorStatus(err)
		writeJSONError(w, status, errorCodeForStatus(status), err.Error())
		return
	}

	slotRequest, err := config.SlotRequest(startAt, time.Now().UTC())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	var checkout payment.Checkout
	if config.Paid {
		checkout, err = provider.CreateCheckout()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
	}

	saved, err := booking.CreateBooking(booking.CreateBookingRequest{
		Slot: booking.BookingSlotRequest{
			Slots:   slotRequest,
			StartAt: startAt,
		},
		PageSlug:          config.PageSlug,
		HostUserUID:       config.HostUserUID,
		OrganizerEmail:    config.OrganizerEmail,
		EventSlug:         config.Slug,
		Paid:              config.Paid,
		PaymentTTL:        config.PaymentTTL,
		PaymentProviderID: checkout.ProviderID,
		CustomerName:      request.CustomerName,
		CustomerEmail:     request.CustomerEmail,
		CustomerPhone:     request.CustomerPhone,
		CustomerNotes:     request.CustomerNotes,
		GuestEmails:       request.GuestEmails,
		Repository:        repo,
	})
	if err != nil {
		status := eventErrorStatus(err)
		writeJSONError(w, status, errorCodeForStatus(status), err.Error())
		return
	}
	if notifier != nil {
		sendCreatedBookingNotification(r.Context(), repo, notifier, config, saved, publicURL)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(newBookingResponseWithCheckoutAndPublicURL(saved, checkout.CheckoutURL, publicURL)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func sendCreatedBookingNotification(ctx context.Context, repo eventRepository, notifier *email.Notifier, config booking.EventConfig, saved booking.Booking, publicURL string) {
	manageURL := links.BookingManageURL(publicURL, saved.UID, saved.ManageToken)
	if saved.Status == booking.BookingStatusPending && saved.PaymentStatus == booking.PaymentStatusPending {
		notifier.SendBookingPendingPayment(ctx, config, saved, manageURL)
		sendHostNotification(ctx, repo, notifier, config, saved, publicURL, notifier.SendHostPaidHold)
		return
	}
	if saved.Status == booking.BookingStatusConfirmed {
		notifier.SendBookingConfirmation(ctx, config, saved, manageURL)
		sendHostNotification(ctx, repo, notifier, config, saved, publicURL, notifier.SendHostBookingConfirmed)
	}
}

func manualProvider(providers []checkoutProvider) checkoutProvider {
	if len(providers) > 0 && providers[0] != nil {
		return providers[0]
	}

	return payment.NewManualProvider()
}

func defaultProvider(provider checkoutProvider) checkoutProvider {
	if provider != nil {
		return provider
	}
	return payment.NewManualProvider()
}

func eventPath(path string) (string, string, bool) {
	const prefix = "/events/"
	if !strings.HasPrefix(path, prefix) {
		return "", "", false
	}

	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}

	return parts[0], parts[1], true
}

func pageEventPath(path string) (string, string, string, bool) {
	const prefix = "/pages/"
	if !strings.HasPrefix(path, prefix) {
		return "", "", "", false
	}

	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) != 4 || parts[0] == "" || parts[1] != "events" || parts[2] == "" || parts[3] == "" {
		return "", "", "", false
	}

	return parts[0], parts[2], parts[3], true
}

func eventErrorStatus(err error) int {
	message := err.Error()
	if strings.Contains(message, "booking overlaps existing booking") {
		return http.StatusConflict
	}
	if strings.HasPrefix(message, "load busy windows:") || strings.HasPrefix(message, "save booking:") {
		return http.StatusInternalServerError
	}

	return http.StatusBadRequest
}

func eventConfigErrorStatus(err error) int {
	if strings.Contains(err.Error(), "event config not found") {
		return http.StatusNotFound
	}

	return http.StatusInternalServerError
}
