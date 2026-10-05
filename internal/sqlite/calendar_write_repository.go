package sqlite

import (
	"database/sql"
	"fmt"
	"time"

	"gomeet/internal/calendarwrite"
)

// ListBookingWrites returns the host's bookings that end after endsAfter and
// are not waiting for a retry, with the state last written to that provider.
func (r BookingRepository) ListBookingWrites(provider, hostUserUID string, endsAfter, now time.Time) ([]calendarwrite.BookingWrite, error) {
	rows, err := r.db.Query(
		`SELECT bookings.uid, users.uid, bookings.status, bookings.start_at, bookings.end_at,
			bookings.customer_name, bookings.customer_email, COALESCE(bookings.customer_phone, ''), bookings.customer_notes,
			pages.slug, COALESCE(event_types.name, bookings.event_slug), COALESCE(event_types.location, ''),
			COALESCE(calendar_writes.present, 0), COALESCE(calendar_writes.synced_start_at, ''),
			COALESCE(calendar_writes.synced_end_at, ''), COALESCE(calendar_writes.attempts, 0)
		FROM bookings
		JOIN users ON users.id = bookings.host_user_id
		JOIN pages ON pages.id = bookings.page_id
		LEFT JOIN event_types ON event_types.page_id = bookings.page_id AND event_types.slug = bookings.event_slug
		LEFT JOIN calendar_writes ON calendar_writes.booking_uid = bookings.uid AND calendar_writes.provider = ?
		WHERE users.uid = ? AND bookings.end_at > ?
			AND (calendar_writes.next_attempt_at IS NULL OR calendar_writes.next_attempt_at <= ?)
		ORDER BY bookings.start_at, bookings.id`,
		provider,
		hostUserUID,
		formatTime(endsAfter),
		formatTime(now),
	)
	if err != nil {
		return nil, fmt.Errorf("list %s booking writes: %w", provider, err)
	}
	defer rows.Close()

	writes := make([]calendarwrite.BookingWrite, 0)
	for rows.Next() {
		var write calendarwrite.BookingWrite
		var startText, endText, syncedStartText, syncedEndText string
		var present int
		if err := rows.Scan(
			&write.BookingUID, &write.HostUserUID, &write.Status, &startText, &endText,
			&write.CustomerName, &write.CustomerEmail, &write.CustomerPhone, &write.CustomerNotes,
			&write.WorkspaceSlug, &write.EventName, &write.Location,
			&present, &syncedStartText, &syncedEndText, &write.Synced.Attempts,
		); err != nil {
			return nil, fmt.Errorf("scan %s booking write: %w", provider, err)
		}
		if write.Start, err = parseTime(startText); err != nil {
			return nil, fmt.Errorf("parse booking start: %w", err)
		}
		if write.End, err = parseTime(endText); err != nil {
			return nil, fmt.Errorf("parse booking end: %w", err)
		}
		write.Synced.Present = present == 1
		write.Synced.Start, _ = parseOptionalTimeText(syncedStartText)
		write.Synced.End, _ = parseOptionalTimeText(syncedEndText)
		writes = append(writes, write)
	}
	return writes, rows.Err()
}

func (r BookingRepository) RecordWriteSuccess(provider string, success calendarwrite.WriteSuccess) error {
	present := 0
	if success.Present {
		present = 1
	}
	_, err := r.db.Exec(
		`INSERT INTO calendar_writes (booking_uid, provider, present, synced_start_at, synced_end_at, attempts, next_attempt_at, last_error, updated_at)
		VALUES (?, ?, ?, ?, ?, 0, NULL, '', ?)
		ON CONFLICT(booking_uid, provider) DO UPDATE SET
			present = excluded.present,
			synced_start_at = excluded.synced_start_at,
			synced_end_at = excluded.synced_end_at,
			attempts = 0,
			next_attempt_at = NULL,
			last_error = '',
			updated_at = excluded.updated_at`,
		success.BookingUID,
		provider,
		present,
		formatTime(success.Start),
		formatTime(success.End),
		formatTime(success.At),
	)
	if err != nil {
		return fmt.Errorf("record %s write success: %w", provider, err)
	}
	return nil
}

func (r BookingRepository) RecordWriteFailure(provider string, failure calendarwrite.WriteFailure) error {
	_, err := r.db.Exec(
		`INSERT INTO calendar_writes (booking_uid, provider, present, attempts, next_attempt_at, last_error, updated_at)
		VALUES (?, ?, 0, 1, ?, ?, ?)
		ON CONFLICT(booking_uid, provider) DO UPDATE SET
			attempts = calendar_writes.attempts + 1,
			next_attempt_at = excluded.next_attempt_at,
			last_error = excluded.last_error,
			updated_at = excluded.updated_at`,
		failure.BookingUID,
		provider,
		formatTime(failure.NextAttemptAt),
		failure.Error,
		formatTime(failure.At),
	)
	if err != nil {
		return fmt.Errorf("record %s write failure: %w", provider, err)
	}
	return nil
}

// deleteCalendarWritesForHost forgets what was written for a provider, so a
// later reconnect writes the host's upcoming bookings again.
func deleteCalendarWritesForHost(tx *sql.Tx, provider, hostUserUID string) error {
	_, err := tx.Exec(
		`DELETE FROM calendar_writes WHERE provider = ? AND booking_uid IN (
			SELECT bookings.uid FROM bookings JOIN users ON users.id = bookings.host_user_id WHERE users.uid = ?
		)`,
		provider,
		hostUserUID,
	)
	if err != nil {
		return fmt.Errorf("delete %s calendar writes: %w", provider, err)
	}
	return nil
}
