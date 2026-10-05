package google

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"gomeet/internal/calendarwrite"
)

const tokenExpiryMargin = time.Minute

type Connection struct {
	HostUserUID          string
	GoogleEmail          string
	CalendarID           string
	RefreshToken         string
	AccessToken          string
	AccessTokenExpiresAt time.Time
	ConnectedAt          time.Time
	LastResultAt         time.Time
	LastError            string
}

type WriterRepository interface {
	calendarwrite.Repository
	ListGoogleConnections() ([]Connection, error)
	SaveGoogleAccessToken(hostUserUID, accessToken string, expiresAt time.Time) error
	SaveGoogleConnectionResult(hostUserUID, errorText string, at time.Time) error
}

// Writer keeps each connected host's Google Calendar in step with GoMeet.
type Writer struct {
	Repo      WriterRepository
	OAuth     OAuthConfig
	Calendar  CalendarClient
	PublicURL string
}

func (w Writer) Run(ctx context.Context, now time.Time) error {
	connections, err := w.Repo.ListGoogleConnections()
	if err != nil {
		return fmt.Errorf("list google calendar connections: %w", err)
	}

	var errs []error
	for _, connection := range connections {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if err := w.runConnection(ctx, connection, now); err != nil {
			errs = append(errs, fmt.Errorf("google calendar for %s: %w", connection.HostUserUID, err))
		}
	}
	return errors.Join(errs...)
}

func (w Writer) runConnection(ctx context.Context, connection Connection, now time.Time) error {
	pending, err := calendarwrite.Pending(w.Repo, calendarwrite.ProviderGoogle, connection.HostUserUID, now)
	if err != nil || len(pending) == 0 {
		return err
	}

	accessToken, err := w.accessToken(ctx, connection, now)
	if err != nil {
		message := "Could not refresh Google access: " + err.Error()
		if errors.Is(err, ErrRevoked) {
			message = "Google Calendar access was revoked or expired. Reconnect Google Calendar."
		}
		return errors.Join(err, w.Repo.SaveGoogleConnectionResult(connection.HostUserUID, message, now))
	}

	target := googleTarget{client: w.Calendar, accessToken: accessToken, calendarID: connection.CalendarID}
	err = calendarwrite.Apply(ctx, w.Repo, calendarwrite.ProviderGoogle, target, pending, w.PublicURL, now)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized {
		// Force a token refresh on the next run.
		_ = w.Repo.SaveGoogleAccessToken(connection.HostUserUID, "", time.Time{})
	}
	return errors.Join(err, w.Repo.SaveGoogleConnectionResult(connection.HostUserUID, calendarwrite.LastErrorText(err), now))
}

func (w Writer) accessToken(ctx context.Context, connection Connection, now time.Time) (string, error) {
	if connection.AccessToken != "" && connection.AccessTokenExpiresAt.After(now.Add(tokenExpiryMargin)) {
		return connection.AccessToken, nil
	}
	token, err := w.OAuth.Refresh(ctx, connection.RefreshToken, now)
	if err != nil {
		return "", err
	}
	if err := w.Repo.SaveGoogleAccessToken(connection.HostUserUID, token.AccessToken, token.Expiry); err != nil {
		return "", fmt.Errorf("save google access token: %w", err)
	}
	return token.AccessToken, nil
}

type googleTarget struct {
	client      CalendarClient
	accessToken string
	calendarID  string
}

func (t googleTarget) PutEvent(ctx context.Context, event calendarwrite.Event) error {
	return t.client.PutEvent(ctx, t.accessToken, t.calendarID, event)
}

func (t googleTarget) DeleteEvent(ctx context.Context, eventID string) error {
	return t.client.DeleteEvent(ctx, t.accessToken, t.calendarID, eventID)
}
