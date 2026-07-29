package sqlite

import (
	"database/sql"
	"fmt"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/email"
)

const latestMigrationVersion = 25

func (r BookingRepository) CheckDatabase() error {
	if err := r.db.Ping(); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

func (r BookingRepository) MigrationState() (int, int, error) {
	version, err := r.MigrationVersion()
	if err != nil {
		return 0, latestMigrationVersion, err
	}
	if version > latestMigrationVersion {
		return version, latestMigrationVersion, fmt.Errorf("database schema version %d is newer than supported version %d", version, latestMigrationVersion)
	}
	if version < latestMigrationVersion {
		return version, latestMigrationVersion, fmt.Errorf("database schema version %d does not match expected version %d", version, latestMigrationVersion)
	}
	if err := r.checkExpectedMigrations(); err != nil {
		return version, latestMigrationVersion, err
	}
	return version, latestMigrationVersion, nil
}

func (r BookingRepository) MigrationVersion() (int, error) {
	var version int
	if err := r.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("load migration version: %w", err)
	}
	return version, nil
}

func (r BookingRepository) checkExpectedMigrations() error {
	rows, err := r.db.Query(`SELECT version FROM schema_migrations WHERE version BETWEEN 1 AND ? ORDER BY version`, latestMigrationVersion)
	if err != nil {
		return fmt.Errorf("load schema migration versions: %w", err)
	}
	defer rows.Close()

	want := 1
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return fmt.Errorf("scan schema migration version: %w", err)
		}
		if version != want {
			return fmt.Errorf("schema migration version %d missing", want)
		}
		want++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate schema migration versions: %w", err)
	}
	if want <= latestMigrationVersion {
		return fmt.Errorf("schema migration version %d missing", want)
	}

	return nil
}

func (r BookingRepository) CountEmailDeliveriesByStatus() (map[string]int, error) {
	counts := map[string]int{
		email.DeliveryStatusPending:    0,
		email.DeliveryStatusRetryable:  0,
		email.DeliveryStatusInProgress: 0,
		email.DeliveryStatusFailed:     0,
	}
	rows, err := r.db.Query(
		`SELECT status, COUNT(*) FROM email_deliveries WHERE status IN (?, ?, ?, ?) GROUP BY status`,
		email.DeliveryStatusPending,
		email.DeliveryStatusRetryable,
		email.DeliveryStatusInProgress,
		email.DeliveryStatusFailed,
	)
	if err != nil {
		return nil, fmt.Errorf("count email deliveries by status: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("scan email delivery status count: %w", err)
		}
		counts[status] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate email delivery status counts: %w", err)
	}

	return counts, nil
}

func (r BookingRepository) OldestEmailDeliveriesByStatus() (map[string]time.Time, error) {
	oldest := map[string]time.Time{}
	rows, err := r.db.Query(
		`SELECT status, MIN(created_at) FROM email_deliveries WHERE status IN (?, ?, ?) GROUP BY status`,
		email.DeliveryStatusPending,
		email.DeliveryStatusRetryable,
		email.DeliveryStatusInProgress,
	)
	if err != nil {
		return nil, fmt.Errorf("load oldest email deliveries by status: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var status string
		var createdAt string
		if err := rows.Scan(&status, &createdAt); err != nil {
			return nil, fmt.Errorf("scan oldest email delivery: %w", err)
		}
		parsed, err := parseTime(createdAt)
		if err != nil {
			return nil, fmt.Errorf("parse oldest email delivery created_at: %w", err)
		}
		oldest[status] = parsed
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate oldest email deliveries: %w", err)
	}

	return oldest, nil
}

func (r BookingRepository) CountStaleInProgressEmailDeliveries(before time.Time) (int, error) {
	if before.IsZero() {
		before = time.Now().UTC().Add(-15 * time.Minute)
	}
	var count int
	if err := r.db.QueryRow(
		`SELECT COUNT(*) FROM email_deliveries WHERE status = ? AND COALESCE(NULLIF(last_attempt_at, ''), created_at) < ?`,
		email.DeliveryStatusInProgress,
		formatTime(before),
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("count stale in-progress email deliveries: %w", err)
	}
	return count, nil
}

func (r BookingRepository) ListLastEmailDeliveryResults() ([]email.Delivery, error) {
	deliveries := make([]email.Delivery, 0)
	for _, status := range []string{email.DeliveryStatusSent, email.DeliveryStatusFailed} {
		rows, err := r.db.Query(
			`SELECT id, booking_uid, kind, recipient, status, error, attempts, max_attempts, created_at, last_attempt_at, next_attempt_at, sent_at, subject, text_body, html_body, to_json, attachments_json
			FROM email_deliveries
			WHERE status = ?
			ORDER BY COALESCE(NULLIF(sent_at, ''), NULLIF(last_attempt_at, ''), created_at) DESC, id DESC
			LIMIT 1`,
			status,
		)
		if err != nil {
			return nil, fmt.Errorf("load last email delivery %s: %w", status, err)
		}
		for rows.Next() {
			delivery, err := scanEmailDelivery(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			deliveries = append(deliveries, delivery)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate last email delivery %s: %w", status, err)
		}
		rows.Close()
	}

	return deliveries, nil
}

func (r BookingRepository) CountPendingPaidHolds(now time.Time) (int, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var count int
	if err := r.db.QueryRow(
		`SELECT COUNT(*) FROM bookings WHERE status = ? AND payment_status = ? AND expires_at > ?`,
		booking.BookingStatusPending,
		booking.PaymentStatusPending,
		formatTime(now),
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("count pending paid holds: %w", err)
	}
	return count, nil
}

func (r BookingRepository) ListRecentCalendarSyncFailures(limit int) ([]calendar.Source, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := r.db.Query(
		`SELECT calendar_sources.uid, users.uid, calendar_sources.name, calendar_sources.url, calendar_sources.enabled,
			calendar_sources.last_sync_at, calendar_sources.last_sync_result,
			calendar_sources.last_successful_sync_at, calendar_sources.last_successful_sync_result,
			calendar_sources.last_failed_sync_at, calendar_sources.last_failed_sync_result,
			calendar_sources.imported_busy_count
		FROM calendar_sources
		JOIN users ON users.id = calendar_sources.host_user_id
		WHERE calendar_sources.last_failed_sync_result <> ''
		ORDER BY calendar_sources.last_failed_sync_at DESC, calendar_sources.id DESC
		LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query recent calendar sync failures: %w", err)
	}
	defer rows.Close()

	sources := make([]calendar.Source, 0)
	for rows.Next() {
		source, err := scanCalendarStatusSource(rows)
		if err != nil {
			return nil, fmt.Errorf("scan calendar sync failure: %w", err)
		}
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calendar sync failures: %w", err)
	}

	return sources, nil
}

func (r BookingRepository) CountCalendarSyncFailures() (int, error) {
	var count int
	if err := r.db.QueryRow(
		`SELECT COUNT(*) FROM calendar_sources WHERE last_failed_sync_result <> ''`,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("count calendar sync failures: %w", err)
	}
	return count, nil
}

func (r BookingRepository) ListCalendarSyncWarnings(limit int, staleBefore time.Time) ([]calendar.Source, error) {
	if limit <= 0 {
		limit = 10
	}
	if staleBefore.IsZero() {
		staleBefore = time.Now().UTC().Add(-24 * time.Hour)
	}
	rows, err := r.db.Query(
		`SELECT calendar_sources.uid, users.uid, calendar_sources.name, calendar_sources.url, calendar_sources.enabled,
			calendar_sources.last_sync_at, calendar_sources.last_sync_result,
			calendar_sources.last_successful_sync_at, calendar_sources.last_successful_sync_result,
			calendar_sources.last_failed_sync_at, calendar_sources.last_failed_sync_result,
			calendar_sources.imported_busy_count
		FROM calendar_sources
		JOIN users ON users.id = calendar_sources.host_user_id
		WHERE calendar_sources.enabled = 1 AND (
			calendar_sources.last_successful_sync_at IS NULL OR calendar_sources.last_successful_sync_at = '' OR
			(calendar_sources.last_failed_sync_result <> '' AND calendar_sources.last_failed_sync_at > calendar_sources.last_successful_sync_at) OR
			calendar_sources.last_successful_sync_at < ?
		)
		ORDER BY calendar_sources.last_successful_sync_at IS NULL DESC, calendar_sources.last_successful_sync_at, calendar_sources.id DESC
		LIMIT ?`,
		formatTime(staleBefore),
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query calendar sync warnings: %w", err)
	}
	defer rows.Close()

	sources := make([]calendar.Source, 0)
	for rows.Next() {
		source, err := scanCalendarStatusSource(rows)
		if err != nil {
			return nil, fmt.Errorf("scan calendar sync warning: %w", err)
		}
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calendar sync warnings: %w", err)
	}

	return sources, nil
}

func scanCalendarStatusSource(rows interface {
	Scan(dest ...any) error
}) (calendar.Source, error) {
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
		return calendar.Source{}, err
	}
	source.Enabled = enabled != 0
	parsed, err := parseOptionalCalendarSyncTime(lastSyncAt)
	if err != nil {
		return calendar.Source{}, fmt.Errorf("parse calendar sync time: %w", err)
	}
	source.LastSyncAt = parsed
	parsed, err = parseOptionalCalendarSyncTime(lastSuccessfulSyncAt)
	if err != nil {
		return calendar.Source{}, fmt.Errorf("parse calendar successful sync time: %w", err)
	}
	source.LastSuccessfulSyncAt = parsed
	parsed, err = parseOptionalCalendarSyncTime(lastFailedSyncAt)
	if err != nil {
		return calendar.Source{}, fmt.Errorf("parse calendar failed sync time: %w", err)
	}
	source.LastFailedSyncAt = parsed
	return source, nil
}
