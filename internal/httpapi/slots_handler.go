package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"gomeet/internal/booking"
)

const maxJSONBodyBytes = 1 << 20

var errJSONBodyTooLarge = errors.New("json body is too large")

type slotRequest struct {
	Date                string             `json:"date"`
	Timezone            string             `json:"timezone"`
	DurationMinutes     int                `json:"duration_minutes"`
	SlotIntervalMinutes int                `json:"slot_interval_minutes"`
	BufferBeforeMinutes int                `json:"buffer_before_minutes"`
	BufferAfterMinutes  int                `json:"buffer_after_minutes"`
	MinNoticeUntil      string             `json:"min_notice_until"`
	MaxFutureUntil      string             `json:"max_future_until"`
	Availability        []availabilityRule `json:"availability"`
	Exceptions          []exceptionRequest `json:"exceptions"`
	Busy                []timeRangeRequest `json:"busy"`
}

type availabilityRule struct {
	Weekday string `json:"weekday"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

type timeRangeRequest struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type exceptionRequest struct {
	Date  string `json:"date"`
	Start string `json:"start"`
	End   string `json:"end"`
	Type  string `json:"type"`
}

type slotResponse struct {
	Slots []slotResponseItem `json:"slots"`
}

type slotResponseItem struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type busyWindowRepository interface {
	BusyWindows(start, end time.Time) ([]booking.TimeRange, error)
}

func NewSlotHandler(repositories ...busyWindowRepository) http.Handler {
	var repo busyWindowRepository
	if len(repositories) > 0 {
		repo = repositories[0]
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoStore(w)
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var request slotRequest
		if err := decodeJSONBody(r, &request); err != nil {
			writeJSONBodyError(w, err)
			return
		}

		slotRequest, err := request.toBookingRequest()
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}

		if repo != nil {
			dayStart := slotRequest.Date.In(slotRequest.Timezone)
			persistedBusy, err := repo.BusyWindows(dayStart, dayStart.AddDate(0, 0, 1))
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "internal_error", fmt.Errorf("load persisted busy windows: %w", err).Error())
				return
			}

			slotRequest.Busy = append(slotRequest.Busy, persistedBusy...)
		}

		slots, err := booking.GenerateSlots(slotRequest)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(newSlotResponse(slots)); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		}
	})
}

func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

func decodeJSONBody(r *http.Request, value any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxJSONBodyBytes {
		return errJSONBodyTooLarge
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}

	var extra struct{}
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return fmt.Errorf("unexpected extra JSON: %w", err)
		}

		return fmt.Errorf("unexpected extra JSON")
	}

	return nil
}

func jsonBodyErrorStatus(err error) int {
	if errors.Is(err, errJSONBodyTooLarge) {
		return http.StatusRequestEntityTooLarge
	}

	return http.StatusBadRequest
}

func (r slotRequest) toBookingRequest() (booking.SlotRequest, error) {
	loc, err := time.LoadLocation(r.Timezone)
	if err != nil {
		return booking.SlotRequest{}, fmt.Errorf("load timezone: %w", err)
	}

	date, err := time.ParseInLocation("2006-01-02", r.Date, loc)
	if err != nil {
		return booking.SlotRequest{}, fmt.Errorf("parse date: %w", err)
	}

	minNoticeUntil, err := parseOptionalTime(r.MinNoticeUntil)
	if err != nil {
		return booking.SlotRequest{}, fmt.Errorf("parse min_notice_until: %w", err)
	}

	maxFutureUntil, err := parseOptionalTime(r.MaxFutureUntil)
	if err != nil {
		return booking.SlotRequest{}, fmt.Errorf("parse max_future_until: %w", err)
	}

	availability := make([]booking.AvailabilityRule, 0, len(r.Availability))
	for _, rule := range r.Availability {
		weekday, err := parseWeekday(rule.Weekday)
		if err != nil {
			return booking.SlotRequest{}, err
		}

		availability = append(availability, booking.AvailabilityRule{
			Weekday: weekday,
			Start:   rule.Start,
			End:     rule.End,
		})
	}

	busy := make([]booking.TimeRange, 0, len(r.Busy))
	for _, timeRange := range r.Busy {
		start, err := time.Parse(time.RFC3339, timeRange.Start)
		if err != nil {
			return booking.SlotRequest{}, fmt.Errorf("parse busy start: %w", err)
		}

		end, err := time.Parse(time.RFC3339, timeRange.End)
		if err != nil {
			return booking.SlotRequest{}, fmt.Errorf("parse busy end: %w", err)
		}

		busy = append(busy, booking.TimeRange{Start: start, End: end})
	}

	exceptions := make([]booking.AvailabilityException, 0, len(r.Exceptions))
	for _, exception := range r.Exceptions {
		date, err := time.ParseInLocation("2006-01-02", exception.Date, loc)
		if err != nil {
			return booking.SlotRequest{}, fmt.Errorf("parse exception date: %w", err)
		}

		exceptions = append(exceptions, booking.AvailabilityException{
			Date:  date,
			Start: exception.Start,
			End:   exception.End,
			Type:  booking.ExceptionType(exception.Type),
		})
	}

	return booking.SlotRequest{
		Date:           date,
		Timezone:       loc,
		Duration:       time.Duration(r.DurationMinutes) * time.Minute,
		SlotInterval:   time.Duration(r.SlotIntervalMinutes) * time.Minute,
		BufferBefore:   time.Duration(r.BufferBeforeMinutes) * time.Minute,
		BufferAfter:    time.Duration(r.BufferAfterMinutes) * time.Minute,
		MinNoticeUntil: minNoticeUntil,
		MaxFutureUntil: maxFutureUntil,
		Availability:   availability,
		Exceptions:     exceptions,
		Busy:           busy,
	}, nil
}

func parseOptionalTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}

	return time.Parse(time.RFC3339, value)
}

func parseWeekday(value string) (time.Weekday, error) {
	weekdays := map[string]time.Weekday{
		"Sunday":    time.Sunday,
		"Monday":    time.Monday,
		"Tuesday":   time.Tuesday,
		"Wednesday": time.Wednesday,
		"Thursday":  time.Thursday,
		"Friday":    time.Friday,
		"Saturday":  time.Saturday,
	}

	weekday, ok := weekdays[value]
	if !ok {
		return time.Sunday, fmt.Errorf("unknown weekday %q", value)
	}

	return weekday, nil
}

func newSlotResponse(slots []booking.Slot) slotResponse {
	items := make([]slotResponseItem, 0, len(slots))
	for _, slot := range slots {
		items = append(items, slotResponseItem{
			Start: slot.Start.Format(time.RFC3339),
			End:   slot.End.Format(time.RFC3339),
		})
	}

	return slotResponse{Slots: items}
}
