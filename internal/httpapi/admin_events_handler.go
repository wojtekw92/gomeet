package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gomeet/internal/booking"
)

type adminEventRequest struct {
	Event adminEventConfig `json:"event"`
}

type adminEventResponse struct {
	Event adminEventConfig `json:"event"`
}

type adminEventConfig struct {
	PageSlug            string                `json:"page_slug,omitempty"`
	HostUserUID         string                `json:"host_user_uid,omitempty"`
	Slug                string                `json:"slug"`
	Name                string                `json:"name"`
	Description         string                `json:"description"`
	Location            string                `json:"location,omitempty"`
	InviteeQuestion     string                `json:"invitee_question,omitempty"`
	InviteeDefault      string                `json:"invitee_question_default,omitempty"`
	Timezone            string                `json:"timezone"`
	DurationMinutes     int                   `json:"duration_minutes"`
	SlotIntervalMinutes int                   `json:"slot_interval_minutes"`
	BufferBeforeMinutes int                   `json:"buffer_before_minutes"`
	BufferAfterMinutes  int                   `json:"buffer_after_minutes"`
	MinNoticeMinutes    int                   `json:"min_notice_minutes"`
	MaxFutureMinutes    int                   `json:"max_future_minutes"`
	Paid                bool                  `json:"paid,omitempty"`
	PriceCents          int                   `json:"price_cents,omitempty"`
	Currency            string                `json:"currency,omitempty"`
	PaymentTTLMinutes   int                   `json:"payment_ttl_minutes,omitempty"`
	PaymentInstructions string                `json:"payment_instructions,omitempty"`
	Availability        []availabilityRule    `json:"availability"`
	Exceptions          []adminEventException `json:"exceptions"`
}

type adminEventException struct {
	Date  string `json:"date"`
	Start string `json:"start"`
	End   string `json:"end"`
	Type  string `json:"type"`
}

func NewAdminEventHandler(repo eventRepository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slug, ok := adminEventPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		switch r.Method {
		case http.MethodGet:
			handleAdminGetEvent(w, repo, slug)
		case http.MethodPut:
			handleAdminPutEvent(w, r, repo, slug)
		default:
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodPut)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func handleAdminGetEvent(w http.ResponseWriter, repo eventRepository, slug string) {
	config, err := repo.LoadEventConfigBySlug(slug)
	if err != nil {
		status := eventConfigErrorStatus(err)
		writeJSONError(w, status, errorCodeForStatus(status), err.Error())
		return
	}

	writeAdminEventResponse(w, config)
}

func handleAdminGetPageEvent(w http.ResponseWriter, repo eventRepository, pageSlug, eventSlug string) {
	config, err := repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	if err != nil {
		status := eventConfigErrorStatus(err)
		writeJSONError(w, status, errorCodeForStatus(status), err.Error())
		return
	}

	writeAdminEventResponse(w, config)
}

func handleAdminPutEvent(w http.ResponseWriter, r *http.Request, repo eventRepository, slug string) {
	var request adminEventRequest
	if err := decodeJSONBody(r, &request); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	if request.Event.Slug == "" {
		request.Event.Slug = slug
	}
	if request.Event.Slug != slug {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "event slug conflicts with path")
		return
	}

	config, err := request.Event.toBookingEventConfig()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := repo.SaveEventConfig(config); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	writeAdminEventResponse(w, config)
}

func handleAdminPutPageEvent(w http.ResponseWriter, r *http.Request, repo eventRepository, pageSlug, eventSlug string) {
	var request adminEventRequest
	if err := decodeJSONBody(r, &request); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	if request.Event.Slug == "" {
		request.Event.Slug = eventSlug
	}
	if request.Event.Slug != eventSlug {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "event slug conflicts with path")
		return
	}
	request.Event.PageSlug = pageSlug

	config, err := request.Event.toBookingEventConfig()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := repo.SaveEventConfig(config); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	writeAdminEventResponse(w, config)
}

func writeAdminEventResponse(w http.ResponseWriter, config booking.EventConfig) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(adminEventResponse{Event: newAdminEventConfig(config)}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func adminEventPath(path string) (string, bool) {
	const prefix = "/admin/events/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}

	slug := strings.TrimPrefix(path, prefix)
	if slug == "" || strings.Contains(slug, "/") {
		return "", false
	}

	return slug, true
}

func adminPageEventPath(path string) (string, string, bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != 5 || parts[0] != "admin" || parts[1] != "pages" || parts[2] == "" || parts[3] != "events" || parts[4] == "" {
		return "", "", false
	}

	return parts[2], parts[4], true
}

func (c adminEventConfig) toBookingEventConfig() (booking.EventConfig, error) {
	availability := make([]booking.AvailabilityRule, 0, len(c.Availability))
	for _, rule := range c.Availability {
		weekday, err := parseWeekday(rule.Weekday)
		if err != nil {
			return booking.EventConfig{}, err
		}
		availability = append(availability, booking.AvailabilityRule{Weekday: weekday, Start: rule.Start, End: rule.End})
	}

	exceptions := make([]booking.AvailabilityException, 0, len(c.Exceptions))
	for _, exception := range c.Exceptions {
		date, err := time.Parse("2006-01-02", exception.Date)
		if err != nil {
			return booking.EventConfig{}, fmt.Errorf("parse exception date: %w", err)
		}
		exceptions = append(exceptions, booking.AvailabilityException{
			Date:  date,
			Start: exception.Start,
			End:   exception.End,
			Type:  booking.ExceptionType(exception.Type),
		})
	}

	return booking.EventConfig{
		PageSlug:               c.PageSlug,
		HostUserUID:            c.HostUserUID,
		Slug:                   c.Slug,
		Name:                   c.Name,
		Description:            c.Description,
		Location:               c.Location,
		InviteeQuestion:        c.InviteeQuestion,
		InviteeQuestionDefault: c.InviteeDefault,
		Timezone:               c.Timezone,
		Duration:               time.Duration(c.DurationMinutes) * time.Minute,
		SlotInterval:           time.Duration(c.SlotIntervalMinutes) * time.Minute,
		BufferBefore:           time.Duration(c.BufferBeforeMinutes) * time.Minute,
		BufferAfter:            time.Duration(c.BufferAfterMinutes) * time.Minute,
		MinNotice:              time.Duration(c.MinNoticeMinutes) * time.Minute,
		MaxFuture:              time.Duration(c.MaxFutureMinutes) * time.Minute,
		Paid:                   c.Paid,
		PriceCents:             c.PriceCents,
		Currency:               c.Currency,
		PaymentTTL:             time.Duration(c.PaymentTTLMinutes) * time.Minute,
		PaymentInstructions:    c.PaymentInstructions,
		Availability:           availability,
		Exceptions:             exceptions,
	}, nil
}

func newAdminEventConfig(config booking.EventConfig) adminEventConfig {
	availability := make([]availabilityRule, 0, len(config.Availability))
	for _, rule := range config.Availability {
		availability = append(availability, availabilityRule{
			Weekday: rule.Weekday.String(),
			Start:   rule.Start,
			End:     rule.End,
		})
	}

	exceptions := make([]adminEventException, 0, len(config.Exceptions))
	for _, exception := range config.Exceptions {
		exceptions = append(exceptions, adminEventException{
			Date:  exception.Date.Format("2006-01-02"),
			Start: exception.Start,
			End:   exception.End,
			Type:  string(exception.Type),
		})
	}

	return adminEventConfig{
		PageSlug:            config.PageSlug,
		HostUserUID:         config.HostUserUID,
		Slug:                config.Slug,
		Name:                config.Name,
		Description:         config.Description,
		Location:            config.Location,
		InviteeQuestion:     config.InviteeQuestion,
		InviteeDefault:      config.InviteeQuestionDefault,
		Timezone:            config.Timezone,
		DurationMinutes:     int(config.Duration / time.Minute),
		SlotIntervalMinutes: int(config.SlotInterval / time.Minute),
		BufferBeforeMinutes: int(config.BufferBefore / time.Minute),
		BufferAfterMinutes:  int(config.BufferAfter / time.Minute),
		MinNoticeMinutes:    int(config.MinNotice / time.Minute),
		MaxFutureMinutes:    int(config.MaxFuture / time.Minute),
		Paid:                config.Paid,
		PriceCents:          config.PriceCents,
		Currency:            config.Currency,
		PaymentTTLMinutes:   int(config.PaymentTTL / time.Minute),
		PaymentInstructions: config.PaymentInstructions,
		Availability:        availability,
		Exceptions:          exceptions,
	}
}
