package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/calendarwrite"
	"gomeet/internal/google"
)

const googleConnectionColumns = `users.uid, google_calendar_connections.google_email, google_calendar_connections.calendar_id,
	google_calendar_connections.refresh_token, google_calendar_connections.access_token,
	COALESCE(google_calendar_connections.access_token_expires_at, ''), google_calendar_connections.connected_at,
	COALESCE(google_calendar_connections.last_result_at, ''), google_calendar_connections.last_error`

func (r BookingRepository) SaveGoogleConnection(connection google.Connection) error {
	calendarID := defaultString(strings.TrimSpace(connection.CalendarID), "primary")
	_, err := r.db.Exec(
		`INSERT INTO google_calendar_connections (
			host_user_id, google_email, calendar_id, refresh_token, access_token, access_token_expires_at, connected_at, last_result_at, last_error
		)
		SELECT id, ?, ?, ?, ?, ?, ?, NULL, '' FROM users WHERE uid = ?
		ON CONFLICT(host_user_id) DO UPDATE SET
			google_email = excluded.google_email,
			calendar_id = excluded.calendar_id,
			refresh_token = excluded.refresh_token,
			access_token = excluded.access_token,
			access_token_expires_at = excluded.access_token_expires_at,
			connected_at = excluded.connected_at,
			last_result_at = NULL,
			last_error = ''`,
		connection.GoogleEmail,
		calendarID,
		connection.RefreshToken,
		connection.AccessToken,
		formatOptionalTime(connection.AccessTokenExpiresAt),
		formatTime(connection.ConnectedAt),
		connection.HostUserUID,
	)
	if err != nil {
		return fmt.Errorf("save google calendar connection: %w", err)
	}
	return nil
}

func (r BookingRepository) LoadGoogleConnection(hostUserUID string) (google.Connection, bool, error) {
	row := r.db.QueryRow(
		`SELECT `+googleConnectionColumns+`
		FROM google_calendar_connections
		JOIN users ON users.id = google_calendar_connections.host_user_id
		WHERE users.uid = ?`,
		hostUserUID,
	)
	connection, err := scanGoogleConnection(row)
	if errors.Is(err, sql.ErrNoRows) {
		return google.Connection{}, false, nil
	}
	if err != nil {
		return google.Connection{}, false, fmt.Errorf("load google calendar connection: %w", err)
	}
	return connection, true, nil
}

func (r BookingRepository) ListGoogleConnections() ([]google.Connection, error) {
	rows, err := r.db.Query(
		`SELECT ` + googleConnectionColumns + `
		FROM google_calendar_connections
		JOIN users ON users.id = google_calendar_connections.host_user_id
		ORDER BY google_calendar_connections.id`,
	)
	if err != nil {
		return nil, fmt.Errorf("list google calendar connections: %w", err)
	}
	defer rows.Close()

	connections := make([]google.Connection, 0)
	for rows.Next() {
		connection, err := scanGoogleConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("scan google calendar connection: %w", err)
		}
		connections = append(connections, connection)
	}
	return connections, rows.Err()
}

// DeleteGoogleConnection forgets the grant and the write history for that host.
// Events already in Google Calendar stay there.
func (r BookingRepository) DeleteGoogleConnection(hostUserUID string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("delete google calendar connection: %w", err)
	}
	defer tx.Rollback()

	if err := deleteCalendarWritesForHost(tx, calendarwrite.ProviderGoogle, hostUserUID); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`DELETE FROM google_calendar_connections WHERE host_user_id = (SELECT id FROM users WHERE uid = ?)`,
		hostUserUID,
	); err != nil {
		return fmt.Errorf("delete google calendar connection: %w", err)
	}
	return tx.Commit()
}

func (r BookingRepository) SaveGoogleAccessToken(hostUserUID, accessToken string, expiresAt time.Time) error {
	_, err := r.db.Exec(
		`UPDATE google_calendar_connections SET access_token = ?, access_token_expires_at = ?
		WHERE host_user_id = (SELECT id FROM users WHERE uid = ?)`,
		accessToken,
		formatOptionalTime(expiresAt),
		hostUserUID,
	)
	if err != nil {
		return fmt.Errorf("save google access token: %w", err)
	}
	return nil
}

func (r BookingRepository) SaveGoogleConnectionResult(hostUserUID, errorText string, at time.Time) error {
	_, err := r.db.Exec(
		`UPDATE google_calendar_connections SET last_result_at = ?, last_error = ?
		WHERE host_user_id = (SELECT id FROM users WHERE uid = ?)`,
		formatTime(at),
		errorText,
		hostUserUID,
	)
	if err != nil {
		return fmt.Errorf("save google calendar result: %w", err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanGoogleConnection(row rowScanner) (google.Connection, error) {
	var connection google.Connection
	var expiresText, connectedText, resultText string
	if err := row.Scan(
		&connection.HostUserUID, &connection.GoogleEmail, &connection.CalendarID,
		&connection.RefreshToken, &connection.AccessToken,
		&expiresText, &connectedText, &resultText, &connection.LastError,
	); err != nil {
		return google.Connection{}, err
	}
	connection.AccessTokenExpiresAt, _ = parseOptionalTimeText(expiresText)
	connection.ConnectedAt, _ = parseOptionalTimeText(connectedText)
	connection.LastResultAt, _ = parseOptionalTimeText(resultText)
	return connection, nil
}

func formatOptionalTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return formatTime(t)
}

func parseOptionalTimeText(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return parseTime(value)
}
