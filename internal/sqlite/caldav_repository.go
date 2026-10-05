package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/calendar"
	"gomeet/internal/calendarwrite"
)

const caldavConnectionColumns = `users.uid, caldav_connections.calendar_url, caldav_connections.calendar_name,
	caldav_connections.username, caldav_connections.password, caldav_connections.connected_at,
	COALESCE(caldav_connections.last_result_at, ''), caldav_connections.last_error`

func (r BookingRepository) SaveCalDAVConnection(connection calendar.CalDAVConnection) error {
	result, err := r.db.Exec(
		`INSERT INTO caldav_connections (host_user_id, calendar_url, calendar_name, username, password, connected_at, last_result_at, last_error)
		SELECT id, ?, ?, ?, ?, ?, NULL, '' FROM users WHERE uid = ?
		ON CONFLICT(host_user_id) DO UPDATE SET
			calendar_url = excluded.calendar_url,
			calendar_name = excluded.calendar_name,
			username = excluded.username,
			password = excluded.password,
			connected_at = excluded.connected_at,
			last_result_at = NULL,
			last_error = ''`,
		strings.TrimSpace(connection.CalendarURL),
		strings.TrimSpace(connection.CalendarName),
		connection.Username,
		connection.Password,
		formatTime(connection.ConnectedAt),
		connection.HostUserUID,
	)
	if err != nil {
		return fmt.Errorf("save caldav connection: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return fmt.Errorf("save caldav connection: user not found")
	}
	return nil
}

func (r BookingRepository) LoadCalDAVConnection(hostUserUID string) (calendar.CalDAVConnection, bool, error) {
	row := r.db.QueryRow(
		`SELECT `+caldavConnectionColumns+`
		FROM caldav_connections
		JOIN users ON users.id = caldav_connections.host_user_id
		WHERE users.uid = ?`,
		hostUserUID,
	)
	connection, err := scanCalDAVConnection(row)
	if errors.Is(err, sql.ErrNoRows) {
		return calendar.CalDAVConnection{}, false, nil
	}
	if err != nil {
		return calendar.CalDAVConnection{}, false, fmt.Errorf("load caldav connection: %w", err)
	}
	return connection, true, nil
}

func (r BookingRepository) ListCalDAVConnections() ([]calendar.CalDAVConnection, error) {
	rows, err := r.db.Query(
		`SELECT ` + caldavConnectionColumns + `
		FROM caldav_connections
		JOIN users ON users.id = caldav_connections.host_user_id
		ORDER BY caldav_connections.id`,
	)
	if err != nil {
		return nil, fmt.Errorf("list caldav connections: %w", err)
	}
	defer rows.Close()

	connections := make([]calendar.CalDAVConnection, 0)
	for rows.Next() {
		connection, err := scanCalDAVConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("scan caldav connection: %w", err)
		}
		connections = append(connections, connection)
	}
	return connections, rows.Err()
}

// DeleteCalDAVConnection forgets the credentials and write history for that
// host. Events already in the calendar stay there.
func (r BookingRepository) DeleteCalDAVConnection(hostUserUID string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("delete caldav connection: %w", err)
	}
	defer tx.Rollback()

	if err := deleteCalendarWritesForHost(tx, calendarwrite.ProviderCalDAV, hostUserUID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM caldav_connections WHERE host_user_id = (SELECT id FROM users WHERE uid = ?)`, hostUserUID); err != nil {
		return fmt.Errorf("delete caldav connection: %w", err)
	}
	return tx.Commit()
}

func (r BookingRepository) SaveCalDAVConnectionResult(hostUserUID, errorText string, at time.Time) error {
	_, err := r.db.Exec(
		`UPDATE caldav_connections SET last_result_at = ?, last_error = ?
		WHERE host_user_id = (SELECT id FROM users WHERE uid = ?)`,
		formatTime(at),
		errorText,
		hostUserUID,
	)
	if err != nil {
		return fmt.Errorf("save caldav result: %w", err)
	}
	return nil
}

func scanCalDAVConnection(row rowScanner) (calendar.CalDAVConnection, error) {
	var connection calendar.CalDAVConnection
	var connectedText, resultText string
	if err := row.Scan(
		&connection.HostUserUID, &connection.CalendarURL, &connection.CalendarName,
		&connection.Username, &connection.Password, &connectedText, &resultText, &connection.LastError,
	); err != nil {
		return calendar.CalDAVConnection{}, err
	}
	connection.ConnectedAt, _ = parseOptionalTimeText(connectedText)
	connection.LastResultAt, _ = parseOptionalTimeText(resultText)
	return connection, nil
}

// SetBookingInviteEmails turns calendar invites in the host's booking
// notification emails on or off.
func (r BookingRepository) SetBookingInviteEmails(userUID string, enabled bool) error {
	value := 0
	if enabled {
		value = 1
	}
	result, err := r.db.Exec(`UPDATE users SET booking_invite_emails = ?, updated_at = ? WHERE uid = ?`, value, formatTime(time.Now().UTC()), userUID)
	if err != nil {
		return fmt.Errorf("save booking invite preference: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return fmt.Errorf("save booking invite preference: user not found")
	}
	return nil
}

func (r BookingRepository) BookingInviteEmails(userUID string) (bool, error) {
	var enabled int
	err := r.db.QueryRow(`SELECT booking_invite_emails FROM users WHERE uid = ?`, userUID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load booking invite preference: %w", err)
	}
	return enabled == 1, nil
}

// BookingInviteEmailsForEmail is the same preference looked up by the address
// a host notification is sent to.
func (r BookingRepository) BookingInviteEmailsForEmail(email string) (bool, error) {
	var enabled int
	err := r.db.QueryRow(`SELECT booking_invite_emails FROM users WHERE lower(email) = lower(?) AND is_active = 1`, strings.TrimSpace(email)).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load booking invite preference: %w", err)
	}
	return enabled == 1, nil
}
