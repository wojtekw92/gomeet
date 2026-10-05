package google

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"gomeet/internal/calendarwrite"
)

const defaultCalendarBaseURL = "https://www.googleapis.com/calendar/v3"

type CalendarClient struct {
	HTTP    *http.Client
	BaseURL string
}

// APIError is a non-success response from the Calendar API.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("google calendar api status %d: %s", e.StatusCode, e.Message)
}

// PutEvent creates or replaces the event with the given ID. The ID is derived
// from the booking, so retries never create duplicates. Attendees are never
// added: Google would otherwise send its own invitations next to GoMeet's.
func (c CalendarClient) PutEvent(ctx context.Context, accessToken, calendarID string, event calendarwrite.Event) error {
	body, err := json.Marshal(eventBody(event))
	if err != nil {
		return fmt.Errorf("encode google event: %w", err)
	}

	err = c.do(ctx, http.MethodPut, c.eventsURL(calendarID)+"/"+url.PathEscape(event.ID), accessToken, body)
	if apiErr, ok := err.(*APIError); ok && apiErr.StatusCode == http.StatusNotFound {
		err = c.do(ctx, http.MethodPost, c.eventsURL(calendarID), accessToken, body)
	}
	if err != nil {
		return fmt.Errorf("write google event %s: %w", event.ID, err)
	}
	return nil
}

func (c CalendarClient) DeleteEvent(ctx context.Context, accessToken, calendarID, eventID string) error {
	err := c.do(ctx, http.MethodDelete, c.eventsURL(calendarID)+"/"+url.PathEscape(eventID), accessToken, nil)
	if apiErr, ok := err.(*APIError); ok && (apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusGone) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete google event %s: %w", eventID, err)
	}
	return nil
}

func (c CalendarClient) eventsURL(calendarID string) string {
	return defaultIfEmpty(c.BaseURL, defaultCalendarBaseURL) + "/calendars/" + url.PathEscape(calendarID) + "/events"
}

func (c CalendarClient) do(ctx context.Context, method, endpoint, accessToken string, body []byte) error {
	endpoint += "?sendUpdates=none"
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
		return nil
	}

	var errBody struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&errBody)
	message := errBody.Error.Message
	if message == "" {
		message = http.StatusText(resp.StatusCode)
	}
	return &APIError{StatusCode: resp.StatusCode, Message: message}
}

func eventBody(event calendarwrite.Event) map[string]any {
	return map[string]any{
		"id":           event.ID,
		"status":       "confirmed",
		"summary":      event.Summary,
		"description":  event.Description,
		"location":     event.Location,
		"start":        map[string]string{"dateTime": event.Start.UTC().Format(time.RFC3339)},
		"end":          map[string]string{"dateTime": event.End.UTC().Format(time.RFC3339)},
		"transparency": "opaque",
		"extendedProperties": map[string]any{
			"private": map[string]string{"gomeetBookingUid": event.BookingUID},
		},
	}
}
