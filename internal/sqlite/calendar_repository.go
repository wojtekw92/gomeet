package sqlite

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/calendar"
)

func (r BookingRepository) BusyWindows(start, end time.Time) ([]booking.TimeRange, error) {
	return r.BusyWindowsForHost("system", start, end)
}

func (r BookingRepository) BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]booking.TimeRange, error) {
	if !end.After(start) {
		return nil, fmt.Errorf("busy window end must be after start")
	}
	hostUserUID = defaultString(strings.TrimSpace(hostUserUID), "system")

	rows, err := r.db.Query(
		`SELECT bookings.start_at, bookings.end_at
		FROM bookings
		JOIN users ON users.id = bookings.host_user_id
		WHERE users.uid = ? AND bookings.start_at < ? AND bookings.end_at > ?
			AND (bookings.status = ? OR (bookings.status = ? AND bookings.expires_at > ?))
		UNION ALL
		SELECT calendar_busy_windows.start_at, calendar_busy_windows.end_at
		FROM calendar_busy_windows
		JOIN calendar_sources ON calendar_sources.id = calendar_busy_windows.source_id
		JOIN users ON users.id = calendar_sources.host_user_id
		WHERE users.uid = ? AND calendar_sources.enabled = 1
			AND calendar_busy_windows.start_at < ? AND calendar_busy_windows.end_at > ?
		ORDER BY 1, 2`,
		hostUserUID,
		formatTime(end),
		formatTime(start),
		booking.BookingStatusConfirmed,
		booking.BookingStatusPending,
		formatTime(time.Now().UTC()),
		hostUserUID,
		formatTime(end),
		formatTime(start),
	)
	if err != nil {
		return nil, fmt.Errorf("query busy windows: %w", err)
	}
	defer rows.Close()

	busy := make([]booking.TimeRange, 0)
	for rows.Next() {
		var startText, endText string
		if err := rows.Scan(&startText, &endText); err != nil {
			return nil, fmt.Errorf("scan busy window: %w", err)
		}

		busyStart, err := parseTime(startText)
		if err != nil {
			return nil, fmt.Errorf("parse busy window start: %w", err)
		}

		busyEnd, err := parseTime(endText)
		if err != nil {
			return nil, fmt.Errorf("parse busy window end: %w", err)
		}

		busy = append(busy, booking.TimeRange{Start: busyStart, End: busyEnd})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate busy windows: %w", err)
	}

	return busy, nil
}

func (r BookingRepository) SaveCalendarSource(source calendar.Source) (calendar.Source, error) {
	hostUserUID := defaultString(strings.TrimSpace(source.HostUserUID), "system")
	name := strings.TrimSpace(source.Name)
	if name == "" {
		return calendar.Source{}, fmt.Errorf("calendar source name is required")
	}
	uid := strings.TrimSpace(source.UID)
	if uid == "" {
		uid = hostUserUID + ":" + name
	}

	tx, err := r.db.Begin()
	if err != nil {
		return calendar.Source{}, fmt.Errorf("begin save calendar source transaction: %w", err)
	}
	defer tx.Rollback()

	hostUserID, err := resolveUserID(tx, hostUserUID)
	if err != nil {
		return calendar.Source{}, err
	}
	_, err = tx.Exec(
		`INSERT INTO calendar_sources (uid, host_user_id, name, url, enabled)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(host_user_id, name) DO UPDATE SET
			uid = excluded.uid,
			url = excluded.url,
			enabled = excluded.enabled`,
		uid,
		hostUserID,
		name,
		strings.TrimSpace(source.URL),
		boolInt(source.Enabled),
	)
	if err != nil {
		return calendar.Source{}, fmt.Errorf("upsert calendar source: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return calendar.Source{}, fmt.Errorf("commit save calendar source transaction: %w", err)
	}

	source.UID = uid
	source.HostUserUID = hostUserUID
	source.Name = name
	source.URL = strings.TrimSpace(source.URL)
	return source, nil
}

func (r BookingRepository) ListCalendarSourcesForHost(hostUserUID string) ([]calendar.Source, error) {
	rows, err := r.db.Query(
		`SELECT calendar_sources.uid, users.uid, calendar_sources.name, calendar_sources.url, calendar_sources.enabled,
			calendar_sources.last_sync_at, calendar_sources.last_sync_result,
			calendar_sources.last_successful_sync_at, calendar_sources.last_successful_sync_result,
			calendar_sources.last_failed_sync_at, calendar_sources.last_failed_sync_result,
			calendar_sources.imported_busy_count
		FROM calendar_sources
		JOIN users ON users.id = calendar_sources.host_user_id
		WHERE users.uid = ?
		ORDER BY calendar_sources.name`,
		defaultString(strings.TrimSpace(hostUserUID), "system"),
	)
	if err != nil {
		return nil, fmt.Errorf("query calendar sources: %w", err)
	}
	defer rows.Close()

	sources := make([]calendar.Source, 0)
	for rows.Next() {
		var source calendar.Source
		var enabled int
		var lastSyncAt, lastSuccessfulSyncAt, lastFailedSyncAt sql.NullString
		if err := rows.Scan(
			&source.UID, &source.HostUserUID, &source.Name, &source.URL, &enabled,
			&lastSyncAt, &source.LastSyncResult,
			&lastSuccessfulSyncAt, &source.LastSuccessfulSyncResult,
			&lastFailedSyncAt, &source.LastFailedSyncResult,
			&source.ImportedBusy,
		); err != nil {
			return nil, fmt.Errorf("scan calendar source: %w", err)
		}
		source.Enabled = enabled != 0
		parsed, err := parseOptionalCalendarSyncTime(lastSyncAt)
		if err != nil {
			return nil, fmt.Errorf("parse calendar source last sync: %w", err)
		}
		source.LastSyncAt = parsed
		parsed, err = parseOptionalCalendarSyncTime(lastSuccessfulSyncAt)
		if err != nil {
			return nil, fmt.Errorf("parse calendar source last successful sync: %w", err)
		}
		source.LastSuccessfulSyncAt = parsed
		parsed, err = parseOptionalCalendarSyncTime(lastFailedSyncAt)
		if err != nil {
			return nil, fmt.Errorf("parse calendar source last failed sync: %w", err)
		}
		source.LastFailedSyncAt = parsed
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calendar sources: %w", err)
	}

	return sources, nil
}

func (r BookingRepository) ListEnabledCalendarSources() ([]calendar.Source, error) {
	rows, err := r.db.Query(
		`SELECT calendar_sources.uid, users.uid, calendar_sources.name, calendar_sources.url, calendar_sources.imported_busy_count
		FROM calendar_sources
		JOIN users ON users.id = calendar_sources.host_user_id
		WHERE calendar_sources.enabled = 1 AND trim(calendar_sources.url) <> '' AND users.is_active = 1
		ORDER BY users.uid, calendar_sources.name`,
	)
	if err != nil {
		return nil, fmt.Errorf("query enabled calendar sources: %w", err)
	}
	defer rows.Close()

	sources := make([]calendar.Source, 0)
	for rows.Next() {
		var source calendar.Source
		if err := rows.Scan(&source.UID, &source.HostUserUID, &source.Name, &source.URL, &source.ImportedBusy); err != nil {
			return nil, fmt.Errorf("scan enabled calendar source: %w", err)
		}
		source.Enabled = true
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate enabled calendar sources: %w", err)
	}
	return sources, nil
}

func (r BookingRepository) SaveCalendarSyncResult(source calendar.Source) error {
	hostUserUID := defaultString(strings.TrimSpace(source.HostUserUID), "system")
	name := strings.TrimSpace(source.Name)
	if name == "" {
		return fmt.Errorf("calendar source name is required")
	}

	hostUserID, err := resolveUserID(r.db, hostUserUID)
	if err != nil {
		return err
	}
	lastSyncAt := nullTime(source.LastSyncAt)
	result := strings.TrimSpace(source.LastSyncResult)
	lastSuccessfulSyncAt := sql.NullString{}
	lastSuccessfulSyncResult := ""
	lastFailedSyncAt := sql.NullString{}
	lastFailedSyncResult := ""
	if calendarSyncResultSucceeded(result) {
		lastSuccessfulSyncAt = lastSyncAt
		lastSuccessfulSyncResult = result
	} else if result != "" {
		lastFailedSyncAt = lastSyncAt
		lastFailedSyncResult = result
	}

	_, err = r.db.Exec(
		`UPDATE calendar_sources
		SET last_sync_at = ?, last_sync_result = ?, imported_busy_count = ?,
			last_successful_sync_at = COALESCE(?, last_successful_sync_at),
			last_successful_sync_result = CASE WHEN ? <> '' THEN ? ELSE last_successful_sync_result END,
			last_failed_sync_at = COALESCE(?, last_failed_sync_at),
			last_failed_sync_result = CASE WHEN ? <> '' THEN ? ELSE last_failed_sync_result END
		WHERE host_user_id = ? AND name = ?`,
		lastSyncAt,
		result,
		source.ImportedBusy,
		lastSuccessfulSyncAt,
		lastSuccessfulSyncResult,
		lastSuccessfulSyncResult,
		lastFailedSyncAt,
		lastFailedSyncResult,
		lastFailedSyncResult,
		hostUserID,
		name,
	)
	if err != nil {
		return fmt.Errorf("save calendar sync result: %w", err)
	}

	return nil
}

func (r BookingRepository) ReplaceCalendarBusyWindows(source calendar.Source, busy []calendar.BusyWindow) error {
	hostUserUID := defaultString(strings.TrimSpace(source.HostUserUID), "system")
	name := strings.TrimSpace(source.Name)
	if name == "" {
		return fmt.Errorf("calendar source name is required")
	}

	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("begin replace calendar busy transaction: %w", err)
	}
	defer tx.Rollback()

	hostUserID, err := resolveUserID(tx, hostUserUID)
	if err != nil {
		return err
	}
	var sourceID int64
	if err := tx.QueryRow(
		`SELECT id FROM calendar_sources WHERE host_user_id = ? AND name = ?`,
		hostUserID,
		name,
	).Scan(&sourceID); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("calendar source not found")
		}
		return fmt.Errorf("load calendar source: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM calendar_busy_windows WHERE source_id = ?`, sourceID); err != nil {
		return fmt.Errorf("delete calendar busy windows: %w", err)
	}
	for _, window := range busy {
		if !window.End.After(window.Start) {
			return fmt.Errorf("calendar busy window end must be after start")
		}
		_, err := tx.Exec(
			`INSERT INTO calendar_busy_windows (source_id, event_uid, summary, start_at, end_at)
			VALUES (?, ?, ?, ?, ?)`,
			sourceID,
			strings.TrimSpace(window.EventUID),
			strings.TrimSpace(window.Summary),
			formatTime(window.Start),
			formatTime(window.End),
		)
		if err != nil {
			return fmt.Errorf("insert calendar busy window: %w", err)
		}
	}
	syncedAt := formatTime(time.Now().UTC())
	result := fmt.Sprintf("Imported %d busy windows.", len(busy))
	_, err = tx.Exec(
		`UPDATE calendar_sources
		SET last_sync_at = ?, last_sync_result = ?, imported_busy_count = ?,
			last_successful_sync_at = ?, last_successful_sync_result = ?
		WHERE id = ?`,
		syncedAt,
		result,
		len(busy),
		syncedAt,
		result,
		sourceID,
	)
	if err != nil {
		return fmt.Errorf("update calendar sync result: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit replace calendar busy transaction: %w", err)
	}

	return nil
}

func parseOptionalCalendarSyncTime(value sql.NullString) (time.Time, error) {
	if !value.Valid || strings.TrimSpace(value.String) == "" {
		return time.Time{}, nil
	}
	return parseTime(value.String)
}

func calendarSyncResultSucceeded(result string) bool {
	return strings.HasPrefix(strings.TrimSpace(result), "Imported ")
}
