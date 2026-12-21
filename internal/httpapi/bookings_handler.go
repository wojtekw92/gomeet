package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/email"
	"gomeet/internal/links"
	"gomeet/internal/payment"
	"gomeet/internal/webui"
)

type bookingRepository interface {
	BusyWindows(start, end time.Time) ([]booking.TimeRange, error)
	BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]booking.TimeRange, error)
	SaveBooking(booking.Booking) error
	RescheduleBooking(uid, manageToken string, start, end time.Time) (booking.Booking, error)
	CancelBooking(uid, manageToken string) error
	UpdatePaymentReference(uid, manageToken, reference string, now time.Time) (booking.Booking, error)
	LoadBookingByUID(uid string) (booking.Booking, error)
	LoadBookingByUIDAndManageToken(uid, manageToken string) (booking.Booking, error)
	LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error)
	ExpirePendingPaidBookings(now time.Time) (int64, error)
}

type bookingRequest struct {
	slotRequest
	StartAt       string   `json:"start_at"`
	CustomerName  string   `json:"customer_name"`
	CustomerEmail string   `json:"customer_email"`
	CustomerPhone string   `json:"customer_phone"`
	CustomerNotes string   `json:"customer_notes"`
	GuestEmails   []string `json:"guest_emails"`
}

type bookingResponse struct {
	Booking bookingResponseItem `json:"booking"`
}

type bookingResponseItem struct {
	UID           string              `json:"uid"`
	Status        string              `json:"status"`
	PaymentStatus string              `json:"payment_status"`
	CheckoutURL   string              `json:"checkout_url,omitempty"`
	CustomerName  string              `json:"customer_name"`
	CustomerEmail string              `json:"customer_email"`
	CustomerPhone string              `json:"customer_phone"`
	CustomerNotes string              `json:"customer_notes"`
	Guests        []guestResponseItem `json:"guests,omitempty"`
	Start         string              `json:"start"`
	End           string              `json:"end"`
	CreatedAt     string              `json:"created_at"`
	PaidAt        string              `json:"paid_at,omitempty"`
	ExpiresAt     string              `json:"expires_at,omitempty"`
	ManageURL     string              `json:"manage_url"`
}

type guestResponseItem struct {
	UID    string `json:"uid"`
	Email  string `json:"email"`
	Status string `json:"status"`
}

type cancelBookingRequest struct {
	Token string `json:"token"`
}

type paymentRepository interface {
	ConfirmPaidBooking(providerID string, paidAt time.Time, actorUID, actorEmail string) (booking.Booking, error)
	ExpirePendingPaidBookings(now time.Time) (int64, error)
}

type guestDeclineRepository interface {
	LoadBookingByUID(uid string) (booking.Booking, error)
	DeclineBookingGuest(bookingUID, guestUID, declineToken string, respondedAt time.Time) error
}

type paymentNotifyRepository interface {
	paymentRepository
	LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error)
}

type cancellationNotifyRepository interface {
	LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error)
}

type hostEmailRepository interface {
	LoadUserEmailByUID(uid string) (string, error)
}

func NewBookingHandler(repo bookingRepository) http.Handler {
	return NewBookingHandlerWithPublicURL(repo, "")
}

func NewBookingHandlerWithPublicURL(repo bookingRepository, publicURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoStore(w)
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var request bookingRequest
		if err := decodeJSONBody(r, &request); err != nil {
			writeJSONBodyError(w, err)
			return
		}

		slotRequest, err := request.toBookingRequest()
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}

		startAt, err := time.Parse(time.RFC3339, request.StartAt)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}

		saved, err := booking.CreateBooking(booking.CreateBookingRequest{
			Slot: booking.BookingSlotRequest{
				Slots:   slotRequest,
				StartAt: startAt,
			},
			OrganizerEmail: organizerEmailForHost(repo, "system"),
			CustomerName:   request.CustomerName,
			CustomerEmail:  request.CustomerEmail,
			CustomerPhone:  request.CustomerPhone,
			CustomerNotes:  request.CustomerNotes,
			GuestEmails:    request.GuestEmails,
			Repository:     repo,
		})
		if err != nil {
			status := bookingErrorStatus(err)
			writeJSONError(w, status, errorCodeForStatus(status), err.Error())
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		if err := json.NewEncoder(w).Encode(newBookingResponseWithPublicURL(saved, publicURL)); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		}
	})
}

func NewGuestDeclineHandler(repo guestDeclineRepository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoStore(w)
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		bookingUID, guestUID, ok := guestDeclinePath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		token := strings.TrimSpace(r.URL.Query().Get("token"))
		if token == "" {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "token is required")
			return
		}

		guest, err := loadGuestForDecline(repo, bookingUID, guestUID, token)
		if err != nil {
			if strings.Contains(err.Error(), "booking guest not found") || strings.Contains(err.Error(), "booking not found") {
				writeJSONError(w, http.StatusNotFound, "not_found", "booking guest not found")
				return
			}
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if r.Method == http.MethodGet {
			handleGuestDeclineConfirmPage(w, bookingUID, guestUID, token)
			return
		}
		if guest.Status == booking.BookingGuestStatusDeclined {
			handleGuestDeclineDonePage(w)
			return
		}

		if err := repo.DeclineBookingGuest(bookingUID, guestUID, token, time.Now().UTC()); err != nil {
			if strings.Contains(err.Error(), "booking guest not found") {
				writeJSONError(w, http.StatusNotFound, "not_found", err.Error())
				return
			}
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}

		handleGuestDeclineDonePage(w)
	})
}

func loadGuestForDecline(repo guestDeclineRepository, bookingUID, guestUID, token string) (booking.BookingGuest, error) {
	loaded, err := repo.LoadBookingByUID(bookingUID)
	if err != nil {
		return booking.BookingGuest{}, err
	}

	for _, guest := range loaded.Guests {
		if guest.UID == guestUID && guest.DeclineToken == token {
			return guest, nil
		}
	}

	return booking.BookingGuest{}, errors.New("booking guest not found")
}

func handleGuestDeclineConfirmPage(w http.ResponseWriter, bookingUID, guestUID, token string) {
	action := "/bookings/" + url.PathEscape(bookingUID) + "/guests/" + url.PathEscape(guestUID) + "/decline?token=" + url.QueryEscape(token)
	body := `<p>The booking itself will not be cancelled. Only your guest invitation will be marked declined.</p><form method="post" action="` + html.EscapeString(action) + `"><button type="submit">Decline invitation</button></form>`
	handleGuestDeclinePage(w, "Decline this invitation?", body)
}

func handleGuestDeclineDonePage(w http.ResponseWriter) {
	handleGuestDeclinePage(w, "You have declined this invitation", "<p>The booking itself has not been cancelled.</p>")
}

func handleGuestDeclinePage(w http.ResponseWriter, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>` + html.EscapeString(title) + `</title><style>body{margin:0;background:#f6f3ee;color:#211d18;font:16px/1.5 system-ui,-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}.page{min-height:100vh;display:grid;place-items:center;padding:24px}.card{max-width:480px;background:#fff;border:1px solid #e4d9ca;border-radius:24px;padding:32px;box-shadow:0 24px 80px rgba(54,43,31,.12)}h1{margin:0 0 12px;font-size:clamp(28px,7vw,40px);line-height:1.1}p{margin:0 0 24px;color:#5d5146}button{border:0;border-radius:999px;background:#33251b;color:#fff;font:inherit;font-weight:700;padding:12px 18px;cursor:pointer}button:hover{background:#1f1711}</style></head><body><main class="page"><section class="card"><h1>` + html.EscapeString(title) + `</h1>` + body + `</section></main></body></html>`))
}

func NewCancelBookingHandler(repo bookingRepository) http.Handler {
	return NewCancelBookingHandlerWithNotifier(repo, nil)
}

func NewCancelBookingHandlerWithNotifier(repo bookingRepository, notifier *email.Notifier) http.Handler {
	return NewCancelBookingHandlerWithPublicURL(repo, notifier, "")
}

func NewCancelBookingHandlerWithPublicURL(repo bookingRepository, notifier *email.Notifier, publicURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoStore(w)
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		uid, action, ok := publicBookingManagePath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		token := strings.TrimSpace(r.URL.Query().Get("token"))
		if action == "manage" {
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			handlePublicManagePage(w, r, repo, uid, token)
			return
		}
		if action == "payment-reference" {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			handlePublicPaymentReference(w, r, repo, notifier, publicURL, uid, token)
			return
		}
		if action == "reschedule" {
			handlePublicReschedule(w, r, repo, notifier, publicURL, uid, token)
			return
		}
		if r.Method == http.MethodGet {
			handlePublicCancelPage(w, r, repo, uid, token)
			return
		}

		if token == "" {
			var request cancelBookingRequest
			if err := decodeJSONBody(r, &request); err != nil {
				writeJSONBodyError(w, err)
				return
			}
			token = strings.TrimSpace(request.Token)
		}
		if token == "" {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "token is required")
			return
		}

		_, loadErr := repo.LoadBookingByUIDAndManageToken(uid, token)
		if err := repo.CancelBooking(uid, token); err != nil {
			if strings.Contains(err.Error(), "booking not found") {
				writeJSONError(w, http.StatusNotFound, "not_found", err.Error())
				return
			}

			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if notifier != nil && loadErr == nil {
			if cancelled, err := repo.LoadBookingByUID(uid); err == nil {
				sendCancellationNotification(r.Context(), repo, notifier, cancelled, publicURL)
			}
		}
		if isFormPost(r) {
			location := "/bookings/" + url.PathEscape(uid) + "/cancel?token=" + url.QueryEscape(token) + "&cancelled=1"
			http.Redirect(w, r, location, http.StatusSeeOther)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	})
}

func handlePublicManagePage(w http.ResponseWriter, r *http.Request, repo bookingRepository, uid, token string) {
	if token == "" {
		renderPublicLinkError(w, r, http.StatusBadRequest)
		return
	}
	if _, err := repo.ExpirePendingPaidBookings(time.Now().UTC()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	saved, err := repo.LoadBookingByUIDAndManageToken(uid, token)
	if err != nil {
		if strings.Contains(err.Error(), "booking not found") {
			renderPublicLinkError(w, r, http.StatusNotFound)
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	page := webui.NewBookingCancelPage(saved, token, false)
	config, hostEmail := publicBookingContext(repo, saved)
	page.ApplyPublicContext(saved, config, "", hostEmail)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = webui.BookingCancelPageView(page).Render(r.Context(), w)
}

func handlePublicPaymentReference(w http.ResponseWriter, r *http.Request, repo bookingRepository, notifier *email.Notifier, publicURL, uid, token string) {
	if token == "" {
		renderPublicLinkError(w, r, http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		renderPublicError(w, r, webui.PublicErrorPage{Title: "We could not save that", Message: "Please check the form and try again."}, http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	if _, err := repo.ExpirePendingPaidBookings(now); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	saved, err := repo.LoadBookingByUIDAndManageToken(uid, token)
	if err != nil {
		if strings.Contains(err.Error(), "booking not found") {
			renderPublicLinkError(w, r, http.StatusNotFound)
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if paymentReferenceUnavailable(saved, now) {
		renderPublicPaymentReferenceUnavailable(w, r, saved)
		return
	}
	updated, err := repo.UpdatePaymentReference(uid, token, r.FormValue("payment_reference"), now)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			renderPublicLinkError(w, r, http.StatusNotFound)
			return
		}
		renderPublicPaymentReferenceUnavailable(w, r, saved)
		return
	}
	if notifier != nil {
		sendHostPaymentReferenceNotification(r, repo, notifier, updated, publicURL)
	}

	location := "/bookings/" + url.PathEscape(uid) + "/manage?token=" + url.QueryEscape(token)
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func handlePublicReschedule(w http.ResponseWriter, r *http.Request, repo bookingRepository, notifier *email.Notifier, publicURL, uid, token string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if token == "" {
		renderPublicLinkError(w, r, http.StatusBadRequest)
		return
	}

	saved, err := repo.LoadBookingByUIDAndManageToken(uid, token)
	if err != nil {
		if strings.Contains(err.Error(), "booking not found") {
			renderPublicLinkError(w, r, http.StatusNotFound)
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	config, err := repo.LoadEventConfigByPageSlug(saved.PageSlug, saved.EventSlug)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if publicPendingHoldExpired(saved, time.Now().UTC()) {
		renderPublicRescheduleError(w, r, repo, saved, token, config, saved.Start, "This payment hold expired, so this time is no longer reserved. Please book another time.", http.StatusBadRequest)
		return
	}

	if r.Method == http.MethodPost {
		startAt, err := parseRescheduleStart(r)
		if err != nil {
			renderPublicRescheduleError(w, r, repo, saved, token, config, saved.Start, "Choose an available time and try again.", http.StatusBadRequest)
			return
		}
		slotRequest, err := config.SlotRequest(startAt, time.Now().UTC())
		if err != nil {
			renderPublicRescheduleError(w, r, repo, saved, token, config, startAt, friendlyPublicBookingError(err), http.StatusBadRequest)
			return
		}
		rescheduled, err := booking.RescheduleBooking(booking.RescheduleBookingRequest{
			Booking: saved,
			Slot: booking.BookingSlotRequest{
				Slots:   slotRequest,
				StartAt: startAt,
			},
			Repository: repo,
		})
		if err != nil {
			status := bookingErrorStatus(err)
			renderPublicRescheduleError(w, r, repo, saved, token, config, startAt, friendlyPublicBookingError(err), status)
			return
		}
		if notifier != nil {
			sendRescheduleNotification(r.Context(), repo, notifier, rescheduled, publicURL)
		}
		location := "/bookings/" + url.PathEscape(uid) + "/reschedule?token=" + url.QueryEscape(token) + "&rescheduled=1"
		http.Redirect(w, r, location, http.StatusSeeOther)
		return
	}

	date, err := bookingDateFromQuery(r, saved.Start, config.Timezone)
	if err != nil {
		http.Error(w, "invalid date", http.StatusBadRequest)
		return
	}
	slots, slotsErr := rescheduleSlots(repo, config, saved, date)
	if r.URL.Query().Get("rescheduled") == "1" {
		date = saved.Start
	}
	page := webui.NewBookingReschedulePage(saved, token, config, date, slots, slotsErr, r.URL.Query().Get("rescheduled") == "1")
	_, hostEmail := publicBookingContext(repo, saved)
	page.ApplyPublicContext(saved, config, "", hostEmail)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = webui.BookingReschedulePageView(page).Render(r.Context(), w)
}

func renderPublicRescheduleError(w http.ResponseWriter, r *http.Request, repo bookingRepository, saved booking.Booking, token string, config booking.EventConfig, date time.Time, message string, status int) {
	if date.IsZero() {
		date = saved.Start
	}
	slots, slotsErr := rescheduleSlots(repo, config, saved, date)
	page := webui.NewBookingReschedulePage(saved, token, config, date, slots, slotsErr, false)
	_, hostEmail := publicBookingContext(repo, saved)
	page.ApplyPublicContext(saved, config, "", hostEmail)
	page.Error = message

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = webui.BookingReschedulePageView(page).Render(r.Context(), w)
}

func parseRescheduleStart(r *http.Request) (time.Time, error) {
	if err := r.ParseForm(); err != nil {
		return time.Time{}, errors.New("invalid form")
	}
	startAt, err := time.Parse(time.RFC3339, strings.TrimSpace(r.FormValue("start_at")))
	if err != nil {
		return time.Time{}, errors.New("invalid start_at")
	}
	return startAt, nil
}

func bookingDateFromQuery(r *http.Request, fallback time.Time, timezone string) (time.Time, error) {
	if dateText := strings.TrimSpace(r.URL.Query().Get("date")); dateText != "" {
		location, err := time.LoadLocation(timezone)
		if err != nil {
			return time.Time{}, err
		}
		return time.ParseInLocation("2006-01-02", dateText, location)
	}
	return fallback, nil
}

func rescheduleSlots(repo bookingRepository, config booking.EventConfig, saved booking.Booking, date time.Time) ([]booking.Slot, error) {
	slotRequest, err := config.SlotRequest(date, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	dayStart := slotRequest.Date.In(slotRequest.Timezone)
	busy, err := repo.BusyWindowsForHost(config.HostUserUID, dayStart, dayStart.AddDate(0, 0, 1))
	if err != nil {
		return nil, fmt.Errorf("load busy windows: %w", err)
	}
	for _, window := range busy {
		if window.Start.Equal(saved.Start) && window.End.Equal(saved.End) {
			continue
		}
		slotRequest.Busy = append(slotRequest.Busy, window)
	}
	return booking.GenerateSlots(slotRequest)
}

func handlePublicCancelPage(w http.ResponseWriter, r *http.Request, repo bookingRepository, uid, token string) {
	if token == "" {
		renderPublicLinkError(w, r, http.StatusBadRequest)
		return
	}

	if _, err := repo.ExpirePendingPaidBookings(time.Now().UTC()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	saved, err := repo.LoadBookingByUIDAndManageToken(uid, token)
	if err != nil {
		if strings.Contains(err.Error(), "booking not found") {
			renderPublicLinkError(w, r, http.StatusNotFound)
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	page := webui.NewBookingCancelPage(saved, token, r.URL.Query().Get("cancelled") == "1")
	config, hostEmail := publicBookingContext(repo, saved)
	page.ApplyPublicContext(saved, config, "", hostEmail)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = webui.BookingCancelPageView(page).Render(r.Context(), w)
}

type hostEmailLoader interface {
	LoadUserEmailByUID(uid string) (string, error)
}

func publicBookingContext(repo bookingRepository, saved booking.Booking) (booking.EventConfig, string) {
	config, err := repo.LoadEventConfigByPageSlug(saved.PageSlug, saved.EventSlug)
	if err != nil {
		return booking.EventConfig{}, ""
	}
	loader, ok := repo.(hostEmailLoader)
	if !ok {
		return config, ""
	}
	emailAddress, err := loader.LoadUserEmailByUID(config.HostUserUID)
	if err != nil {
		return config, ""
	}
	return config, strings.TrimSpace(emailAddress)
}

func renderPublicLinkError(w http.ResponseWriter, r *http.Request, status int) {
	renderPublicError(w, r, webui.PublicErrorPage{
		Title:   "We could not open this booking link",
		Message: "Please use the latest full link from your booking email, or contact the host if you need help.",
	}, status)
}

func renderPublicPaymentReferenceUnavailable(w http.ResponseWriter, r *http.Request, saved booking.Booking) {
	page := webui.PublicErrorPage{
		Title:          "Payment reference not saved",
		Message:        "This booking can no longer accept payment references.",
		BookAnotherURL: publicBookingEventURL(saved),
	}
	if publicPendingHoldExpired(saved, time.Now().UTC()) {
		page.Title = "Payment hold expired"
		page.Message = "This payment hold expired, so this time is no longer reserved. Please book another time."
	} else if saved.Status == booking.BookingStatusCancelled {
		page.Title = "Payment hold cancelled"
		page.Message = "This booking can no longer accept payment references. It was cancelled, so this payment hold can no longer be changed. Please book another time if you still need this meeting."
	}
	renderPublicError(w, r, page, http.StatusBadRequest)
}

func renderPublicError(w http.ResponseWriter, r *http.Request, page webui.PublicErrorPage, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = webui.PublicErrorPageView(page).Render(r.Context(), w)
}

func paymentReferenceUnavailable(saved booking.Booking, now time.Time) bool {
	if saved.Status != booking.BookingStatusPending || saved.PaymentStatus != booking.PaymentStatusPending || strings.TrimSpace(saved.PaymentProviderID) == "" {
		return true
	}
	return publicPendingHoldExpired(saved, now)
}

func publicPendingHoldExpired(saved booking.Booking, now time.Time) bool {
	if saved.PaymentStatus != booking.PaymentStatusPending {
		return false
	}
	if saved.Status == booking.BookingStatusExpired {
		return true
	}
	return saved.Status == booking.BookingStatusPending && !saved.ExpiresAt.IsZero() && !saved.ExpiresAt.After(now)
}

func publicBookingEventURL(saved booking.Booking) string {
	if strings.TrimSpace(saved.PageSlug) == "" || strings.TrimSpace(saved.EventSlug) == "" {
		return ""
	}
	return "/pages/" + url.PathEscape(saved.PageSlug) + "/events/" + url.PathEscape(saved.EventSlug)
}

func isFormPost(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
}

func sendCancellationNotification(ctx context.Context, repo cancellationNotifyRepository, notifier *email.Notifier, b booking.Booking, publicURL string) {
	config, err := repo.LoadEventConfigByPageSlug(b.PageSlug, b.EventSlug)
	if err != nil {
		return
	}
	notifier.SendBookingCancellation(ctx, config, b, links.BookingManageURL(publicURL, b.UID, b.ManageToken))
	sendHostNotification(ctx, repo, notifier, config, b, publicURL, notifier.SendHostBookingCancellation)
}

func NewManualPaymentConfirmHandler(repo paymentRepository) http.Handler {
	return NewManualPaymentConfirmHandlerWithNotifier(repo, nil)
}

func NewManualPaymentConfirmHandlerWithNotifier(repo paymentRepository, notifier *email.Notifier) http.Handler {
	return NewManualPaymentConfirmHandlerWithPublicURL(repo, notifier, "")
}

func NewManualPaymentConfirmHandlerWithPublicURL(repo paymentRepository, notifier *email.Notifier, publicURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		providerID, ok := manualPaymentProviderID(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		now := time.Now().UTC()
		if _, err := repo.ExpirePendingPaidBookings(now); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		actorUID, actorEmail := currentPaymentActor(r)
		confirmed, err := repo.ConfirmPaidBooking(providerID, now, actorUID, actorEmail)
		if err != nil {
			if strings.Contains(err.Error(), "booking not found") {
				writeJSONError(w, http.StatusNotFound, "not_found", err.Error())
				return
			}
			if strings.Contains(err.Error(), "payment hold expired") {
				writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}

			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if notifier != nil {
			if notifyRepo, ok := repo.(paymentNotifyRepository); ok {
				sendConfirmationNotification(r, notifyRepo, notifier, confirmed, publicURL)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(newBookingResponseWithPublicURL(confirmed, publicURL)); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		}
	})
}

func currentPaymentActor(r *http.Request) (string, string) {
	user, ok := auth.CurrentUserFromContext(r.Context())
	if !ok {
		return "", ""
	}
	return strings.TrimSpace(user.UID), strings.TrimSpace(user.Email)
}

func sendConfirmationNotification(r *http.Request, repo cancellationNotifyRepository, notifier *email.Notifier, b booking.Booking, publicURL string) {
	config, err := repo.LoadEventConfigByPageSlug(b.PageSlug, b.EventSlug)
	if err != nil {
		return
	}
	notifier.SendBookingConfirmation(r.Context(), config, b, links.BookingManageURL(publicURL, b.UID, b.ManageToken))
	sendHostNotification(r.Context(), repo, notifier, config, b, publicURL, notifier.SendHostPaymentConfirmed)
}

func sendHostPaymentReferenceNotification(r *http.Request, repo cancellationNotifyRepository, notifier *email.Notifier, b booking.Booking, publicURL string) {
	config, err := repo.LoadEventConfigByPageSlug(b.PageSlug, b.EventSlug)
	if err != nil {
		return
	}
	sendHostNotification(r.Context(), repo, notifier, config, b, publicURL, notifier.SendHostPaymentReference)
}

func sendRescheduleNotification(ctx context.Context, repo cancellationNotifyRepository, notifier *email.Notifier, b booking.Booking, publicURL string) {
	config, err := repo.LoadEventConfigByPageSlug(b.PageSlug, b.EventSlug)
	if err != nil {
		return
	}
	notifier.SendBookingConfirmation(ctx, config, b, links.BookingManageURL(publicURL, b.UID, b.ManageToken))
	sendHostNotification(ctx, repo, notifier, config, b, publicURL, notifier.SendHostBookingRescheduled)
}

func sendHostNotification(ctx context.Context, repo any, notifier *email.Notifier, config booking.EventConfig, b booking.Booking, publicURL string, send func(context.Context, booking.EventConfig, booking.Booking, string, string)) {
	hostRepo, ok := repo.(hostEmailRepository)
	if !ok {
		return
	}
	hostEmail, err := hostRepo.LoadUserEmailByUID(config.HostUserUID)
	if err != nil {
		return
	}
	send(ctx, config, b, hostEmail, links.WorkspaceBookingURL(publicURL, b.PageSlug, b.UID))
}

func organizerEmailForHost(repo any, hostUserUID string) string {
	hostRepo, ok := repo.(hostEmailRepository)
	if !ok {
		return ""
	}
	hostEmail, err := hostRepo.LoadUserEmailByUID(hostUserUID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(hostEmail)
}

func bookingErrorStatus(err error) int {
	message := err.Error()
	if strings.Contains(message, "booking overlaps existing booking") {
		return http.StatusConflict
	}
	if strings.HasPrefix(message, "load busy windows:") || strings.HasPrefix(message, "save booking:") {
		return http.StatusInternalServerError
	}

	return http.StatusBadRequest
}

func friendlyPublicBookingError(err error) string {
	message := err.Error()
	if strings.Contains(message, "booking overlaps existing booking") || strings.Contains(message, "slot is not available") {
		return "That time was just taken or is no longer available. Please choose another time."
	}
	if strings.Contains(message, "booking cannot be rescheduled") {
		return "This booking can no longer be rescheduled. Please book another time instead."
	}
	if strings.Contains(message, "min notice") || strings.Contains(message, "max future") || strings.Contains(message, "date") {
		return "That time cannot be booked. Please choose another available time."
	}
	return message
}

func newBookingResponse(saved booking.Booking) bookingResponse {
	return newBookingResponseWithPublicURL(saved, "")
}

func newBookingResponseWithPublicURL(saved booking.Booking, publicURL string) bookingResponse {
	return newBookingResponseWithCheckoutAndPublicURL(saved, "", publicURL)
}

func newBookingResponseWithCheckout(saved booking.Booking, checkoutURL string) bookingResponse {
	return newBookingResponseWithCheckoutAndPublicURL(saved, checkoutURL, "")
}

func newBookingResponseWithCheckoutAndPublicURL(saved booking.Booking, checkoutURL, publicURL string) bookingResponse {
	item := bookingResponseItem{
		UID:           saved.UID,
		Status:        saved.Status,
		PaymentStatus: saved.PaymentStatus,
		CheckoutURL:   checkoutURL,
		CustomerName:  saved.CustomerName,
		CustomerEmail: saved.CustomerEmail,
		CustomerPhone: saved.CustomerPhone,
		CustomerNotes: saved.CustomerNotes,
		Guests:        newGuestResponse(saved.Guests),
		Start:         saved.Start.Format(time.RFC3339),
		End:           saved.End.Format(time.RFC3339),
		CreatedAt:     saved.CreatedAt.Format(time.RFC3339),
		ManageURL:     links.BookingManageURL(publicURL, saved.UID, saved.ManageToken),
	}
	if !saved.PaidAt.IsZero() {
		item.PaidAt = saved.PaidAt.Format(time.RFC3339)
	}
	if !saved.ExpiresAt.IsZero() {
		item.ExpiresAt = saved.ExpiresAt.Format(time.RFC3339)
	}

	return bookingResponse{
		Booking: item,
	}
}

func newGuestResponse(guests []booking.BookingGuest) []guestResponseItem {
	if len(guests) == 0 {
		return nil
	}
	items := make([]guestResponseItem, 0, len(guests))
	for _, guest := range guests {
		items = append(items, guestResponseItem{UID: guest.UID, Email: guest.Email, Status: guest.Status})
	}
	return items
}

type checkoutProvider interface {
	CreateCheckout() (payment.Checkout, error)
}

func publicBookingManagePath(path string) (uid, action string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 3 || parts[0] != "bookings" || parts[1] == "" {
		return "", "", false
	}
	switch parts[2] {
	case "manage", "cancel", "reschedule", "payment-reference":
		return parts[1], parts[2], true
	default:
		return "", "", false
	}
}

func guestDeclinePath(path string) (bookingUID, guestUID string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 5 || parts[0] != "bookings" || parts[1] == "" || parts[2] != "guests" || parts[3] == "" || parts[4] != "decline" {
		return "", "", false
	}

	return parts[1], parts[3], true
}

func manualPaymentProviderID(path string) (string, bool) {
	const prefix = "/payments/manual/"
	const suffix = "/confirm"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", false
	}

	providerID := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	if providerID == "" || strings.Contains(providerID, "/") {
		return "", false
	}

	return providerID, true
}
