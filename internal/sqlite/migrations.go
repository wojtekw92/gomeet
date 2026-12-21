package sqlite

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/email"
)

func Migrate(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at TEXT NOT NULL
		)
	`)
	if err != nil {
		return fmt.Errorf("create schema migrations table: %w", err)
	}
	var currentVersion int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&currentVersion); err != nil {
		return fmt.Errorf("load schema version before migration: %w", err)
	}
	if currentVersion > latestMigrationVersion {
		return fmt.Errorf("migrate database: schema version %d is newer than supported version %d", currentVersion, latestMigrationVersion)
	}

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS bookings (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			manage_token TEXT NOT NULL UNIQUE,
			status TEXT NOT NULL,
			customer_name TEXT NOT NULL,
			customer_email TEXT NOT NULL,
			customer_phone TEXT,
			created_at TEXT NOT NULL,
			start_at TEXT NOT NULL,
			end_at TEXT NOT NULL,
			CHECK (status IN ('confirmed', 'cancelled')),
			CHECK (end_at > start_at)
		)
	`)
	if err != nil {
		return fmt.Errorf("create bookings table: %w", err)
	}

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS event_types (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			slug TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			timezone TEXT NOT NULL,
			duration_minutes INTEGER NOT NULL,
			slot_interval_minutes INTEGER NOT NULL,
			buffer_before_minutes INTEGER NOT NULL,
			buffer_after_minutes INTEGER NOT NULL,
			min_notice_minutes INTEGER NOT NULL,
			max_future_minutes INTEGER NOT NULL,
			CHECK (slug <> ''),
			CHECK (name <> ''),
			CHECK (timezone <> ''),
			CHECK (duration_minutes > 0),
			CHECK (slot_interval_minutes > 0),
			CHECK (buffer_before_minutes >= 0),
			CHECK (buffer_after_minutes >= 0),
			CHECK (min_notice_minutes >= 0),
			CHECK (max_future_minutes >= 0)
		);

		CREATE TABLE IF NOT EXISTS event_availability_rules (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			event_type_id INTEGER NOT NULL,
			weekday INTEGER NOT NULL,
			start_time TEXT NOT NULL,
			end_time TEXT NOT NULL,
			FOREIGN KEY (event_type_id) REFERENCES event_types(id) ON DELETE CASCADE,
			CHECK (weekday >= 0 AND weekday <= 6),
			CHECK (start_time <> ''),
			CHECK (end_time <> '')
		);

		CREATE TABLE IF NOT EXISTS event_availability_exceptions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			event_type_id INTEGER NOT NULL,
			date TEXT NOT NULL,
			start_time TEXT,
			end_time TEXT,
			type TEXT NOT NULL,
			FOREIGN KEY (event_type_id) REFERENCES event_types(id) ON DELETE CASCADE,
			CHECK (date <> ''),
			CHECK (type IN ('unavailable', 'available'))
		)
	`)
	if err != nil {
		return fmt.Errorf("create event config tables: %w", err)
	}

	if err := recordMigration(db, 1); err != nil {
		return err
	}
	if err := migrateVersion2(db); err != nil {
		return err
	}
	if err := migrateVersion3(db); err != nil {
		return err
	}
	if err := migrateVersion4(db); err != nil {
		return err
	}
	if err := migrateVersion5(db); err != nil {
		return err
	}
	if err := migrateVersion6(db); err != nil {
		return err
	}
	if err := migrateVersion7(db); err != nil {
		return err
	}
	if err := migrateVersion8(db); err != nil {
		return err
	}
	if err := migrateVersion9(db); err != nil {
		return err
	}
	if err := migrateVersion10(db); err != nil {
		return err
	}
	if err := migrateVersion11(db); err != nil {
		return err
	}
	if err := migrateVersion12(db); err != nil {
		return err
	}
	if err := migrateVersion13(db); err != nil {
		return err
	}
	if err := migrateVersion14(db); err != nil {
		return err
	}
	if err := migrateVersion15(db); err != nil {
		return err
	}
	if err := migrateVersion16(db); err != nil {
		return err
	}
	if err := migrateVersion17(db); err != nil {
		return err
	}
	if err := migrateVersion18(db); err != nil {
		return err
	}
	if err := migrateVersion19(db); err != nil {
		return err
	}
	if err := migrateVersion20(db); err != nil {
		return err
	}
	if err := migrateVersion21(db); err != nil {
		return err
	}
	if err := migrateVersion22(db); err != nil {
		return err
	}
	if err := migrateVersion23(db); err != nil {
		return err
	}
	if err := migrateVersion24(db); err != nil {
		return err
	}
	if err := migrateVersion25(db); err != nil {
		return err
	}
	if err := migrateVersion26(db); err != nil {
		return err
	}
	return migrateVersion27(db)
}

func migrateVersion27(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS oidc_identities (
 issuer TEXT NOT NULL, subject TEXT NOT NULL,
 user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 PRIMARY KEY(issuer,subject), UNIQUE(issuer,user_id)
 );
 CREATE TABLE IF NOT EXISTS oidc_flows (
 state_hash TEXT PRIMARY KEY, browser_hash TEXT NOT NULL,
 verifier TEXT NOT NULL, nonce TEXT NOT NULL, next TEXT NOT NULL,
 link_user_id INTEGER NOT NULL, expires_at INTEGER NOT NULL
 )`)
	if err != nil {
		return fmt.Errorf("create OIDC tables: %w", err)
	}
	return recordMigration(db, 27)
}

func migrateVersion26(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 26)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 26: %w", err)
	}
	if exists != 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin schema version 26: %w", err)
	}
	defer tx.Rollback()
	statements := []string{
		`CREATE TABLE IF NOT EXISTS google_calendar_connections (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			host_user_id INTEGER NOT NULL UNIQUE,
			google_email TEXT NOT NULL DEFAULT '',
			calendar_id TEXT NOT NULL DEFAULT 'primary',
			refresh_token TEXT NOT NULL,
			access_token TEXT NOT NULL DEFAULT '',
			access_token_expires_at TEXT,
			connected_at TEXT NOT NULL,
			last_result_at TEXT,
			last_error TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (host_user_id) REFERENCES users(id) ON DELETE CASCADE,
			CHECK (refresh_token <> ''),
			CHECK (calendar_id <> '')
		)`,
		`CREATE TABLE IF NOT EXISTS caldav_connections (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			host_user_id INTEGER NOT NULL UNIQUE,
			calendar_url TEXT NOT NULL,
			calendar_name TEXT NOT NULL DEFAULT '',
			username TEXT NOT NULL,
			password TEXT NOT NULL,
			connected_at TEXT NOT NULL,
			last_result_at TEXT,
			last_error TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (host_user_id) REFERENCES users(id) ON DELETE CASCADE,
			CHECK (calendar_url <> '')
		)`,
		`CREATE TABLE IF NOT EXISTS calendar_writes (
			booking_uid TEXT NOT NULL,
			provider TEXT NOT NULL,
			present INTEGER NOT NULL DEFAULT 0 CHECK (present IN (0, 1)),
			synced_start_at TEXT,
			synced_end_at TEXT,
			attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
			next_attempt_at TEXT,
			last_error TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL,
			PRIMARY KEY (booking_uid, provider),
			FOREIGN KEY (booking_uid) REFERENCES bookings(uid) ON DELETE CASCADE,
			CHECK (provider IN ('google', 'caldav'))
		)`,
		`ALTER TABLE users ADD COLUMN booking_invite_emails INTEGER NOT NULL DEFAULT 0 CHECK (booking_invite_emails IN (0, 1))`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate schema version 26: %w", err)
		}
	}
	if err := recordMigrationTx(tx, 26); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema version 26: %w", err)
	}
	return nil
}

func migrateVersion25(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 25)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 25: %w", err)
	}
	if exists != 0 {
		return nil
	}

	horizonMinutes := int(booking.MaxBookingHorizon / time.Minute)
	if _, err := db.Exec(`
		UPDATE event_types
		SET max_future_minutes = ?
		WHERE max_future_minutes = 0 OR max_future_minutes > ?
	`, horizonMinutes, horizonMinutes); err != nil {
		return fmt.Errorf("migrate schema version 25: %w", err)
	}
	if err := recordMigration(db, 25); err != nil {
		return err
	}

	return nil
}

func migrateVersion24(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 24)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 24: %w", err)
	}
	if exists != 0 {
		return nil
	}

	if _, err := db.Exec(`ALTER TABLE users ADD COLUMN is_active INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1))`); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate schema version 24: %w", err)
	}
	if err := recordMigration(db, 24); err != nil {
		return err
	}
	return nil
}

func migrateVersion23(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 23)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 23: %w", err)
	}
	if exists != 0 {
		return nil
	}

	statements := []string{
		`ALTER TABLE bookings ADD COLUMN organizer_email TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE bookings ADD COLUMN ical_sequence INTEGER NOT NULL DEFAULT 0 CHECK (ical_sequence >= 0)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate schema version 23: %w", err)
		}
	}
	if _, err := db.Exec(`
		UPDATE bookings
		SET organizer_email = COALESCE((SELECT users.email FROM users WHERE users.id = bookings.host_user_id), '')
		WHERE organizer_email = ''
	`); err != nil {
		return fmt.Errorf("backfill booking organizer email: %w", err)
	}
	if err := recordMigration(db, 23); err != nil {
		return err
	}

	return nil
}

func migrateVersion22(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 22)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 22: %w", err)
	}
	if exists != 0 {
		return nil
	}

	if _, err := db.Exec(`ALTER TABLE event_types ADD COLUMN location TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate schema version 22: %w", err)
	}
	if err := recordMigration(db, 22); err != nil {
		return err
	}

	return nil
}

func migrateVersion21(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 21)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 21: %w", err)
	}
	if exists != 0 {
		return nil
	}

	statements := []string{
		`ALTER TABLE calendar_sources ADD COLUMN last_successful_sync_at TEXT`,
		`ALTER TABLE calendar_sources ADD COLUMN last_successful_sync_result TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE calendar_sources ADD COLUMN last_failed_sync_at TEXT`,
		`ALTER TABLE calendar_sources ADD COLUMN last_failed_sync_result TEXT NOT NULL DEFAULT ''`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate schema version 21: %w", err)
		}
	}
	if _, err := db.Exec(`
		UPDATE calendar_sources
		SET last_successful_sync_at = last_sync_at,
			last_successful_sync_result = last_sync_result
		WHERE last_sync_at IS NOT NULL AND last_sync_at <> '' AND last_sync_result LIKE 'Imported %'
	`); err != nil {
		return fmt.Errorf("backfill successful calendar syncs: %w", err)
	}
	if _, err := db.Exec(`
		UPDATE calendar_sources
		SET last_failed_sync_at = last_sync_at,
			last_failed_sync_result = last_sync_result
		WHERE last_sync_at IS NOT NULL AND last_sync_at <> '' AND last_sync_result <> '' AND last_sync_result NOT LIKE 'Imported %'
	`); err != nil {
		return fmt.Errorf("backfill failed calendar syncs: %w", err)
	}
	if err := recordMigration(db, 21); err != nil {
		return err
	}

	return nil
}

func migrateVersion2(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 2)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 2: %w", err)
	}
	if exists != 0 {
		return nil
	}

	if _, err := db.Exec(`ALTER TABLE bookings ADD COLUMN event_slug TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("add bookings event_slug: %w", err)
		}
	}
	if err := recordMigration(db, 2); err != nil {
		return err
	}

	return nil
}

func migrateVersion3(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 3)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 3: %w", err)
	}
	if exists != 0 {
		return nil
	}

	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			email TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			CHECK (uid <> ''),
			CHECK (email <> ''),
			CHECK (name <> '')
		);

		CREATE TABLE IF NOT EXISTS pages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			slug TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			CHECK (slug <> ''),
			CHECK (name <> '')
		);

		CREATE TABLE IF NOT EXISTS page_members (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			page_id INTEGER NOT NULL,
			user_id INTEGER NOT NULL,
			role TEXT NOT NULL,
			UNIQUE(page_id, user_id),
			FOREIGN KEY (page_id) REFERENCES pages(id) ON DELETE CASCADE,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
			CHECK (role IN ('owner', 'admin', 'member'))
		);

		INSERT OR IGNORE INTO users (uid, email, name) VALUES ('system', 'system@gomeet.local', 'System');
		INSERT OR IGNORE INTO pages (slug, name) VALUES ('default', 'Default');
		INSERT OR IGNORE INTO page_members (page_id, user_id, role)
		SELECT pages.id, users.id, 'owner' FROM pages, users WHERE pages.slug = 'default' AND users.uid = 'system';
	`)
	if err != nil {
		return fmt.Errorf("migrate schema version 3: %w", err)
	}
	if err := recordMigration(db, 3); err != nil {
		return err
	}

	return nil
}

func migrateVersion4(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 4)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 4: %w", err)
	}
	if exists != 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin schema version 4: %w", err)
	}
	defer tx.Rollback()

	var defaultPageID, systemUserID int64
	if err := tx.QueryRow(`SELECT id FROM pages WHERE slug = 'default'`).Scan(&defaultPageID); err != nil {
		return fmt.Errorf("load default page: %w", err)
	}
	if err := tx.QueryRow(`SELECT id FROM users WHERE uid = 'system'`).Scan(&systemUserID); err != nil {
		return fmt.Errorf("load system user: %w", err)
	}

	_, err = tx.Exec(`
		CREATE TABLE event_types_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			page_id INTEGER NOT NULL,
			host_user_id INTEGER NOT NULL,
			slug TEXT NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			timezone TEXT NOT NULL,
			duration_minutes INTEGER NOT NULL,
			slot_interval_minutes INTEGER NOT NULL,
			buffer_before_minutes INTEGER NOT NULL,
			buffer_after_minutes INTEGER NOT NULL,
			min_notice_minutes INTEGER NOT NULL,
			max_future_minutes INTEGER NOT NULL,
			UNIQUE(page_id, slug),
			FOREIGN KEY (page_id) REFERENCES pages(id),
			FOREIGN KEY (host_user_id) REFERENCES users(id),
			CHECK (slug <> ''),
			CHECK (name <> ''),
			CHECK (timezone <> ''),
			CHECK (duration_minutes > 0),
			CHECK (slot_interval_minutes > 0),
			CHECK (buffer_before_minutes >= 0),
			CHECK (buffer_after_minutes >= 0),
			CHECK (min_notice_minutes >= 0),
			CHECK (max_future_minutes >= 0)
		);

		INSERT INTO event_types_new (
			id, page_id, host_user_id, slug, name, timezone, duration_minutes, slot_interval_minutes,
			buffer_before_minutes, buffer_after_minutes, min_notice_minutes, max_future_minutes, description
		)
		SELECT id, ?, ?, slug, name, timezone, duration_minutes, slot_interval_minutes,
			buffer_before_minutes, buffer_after_minutes, min_notice_minutes, max_future_minutes, ''
		FROM event_types;

		DROP TABLE event_types;
		ALTER TABLE event_types_new RENAME TO event_types;

		CREATE TABLE bookings_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			manage_token TEXT NOT NULL UNIQUE,
			page_id INTEGER NOT NULL,
			host_user_id INTEGER NOT NULL,
			event_slug TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			customer_name TEXT NOT NULL,
			customer_email TEXT NOT NULL,
			customer_phone TEXT,
			created_at TEXT NOT NULL,
			start_at TEXT NOT NULL,
			end_at TEXT NOT NULL,
			FOREIGN KEY (page_id) REFERENCES pages(id),
			FOREIGN KEY (host_user_id) REFERENCES users(id),
			CHECK (status IN ('confirmed', 'cancelled')),
			CHECK (end_at > start_at)
		);

		INSERT INTO bookings_new (
			id, uid, manage_token, page_id, host_user_id, event_slug, status, customer_name, customer_email,
			customer_phone, created_at, start_at, end_at
		)
		SELECT id, uid, manage_token, ?, ?, event_slug, status, customer_name, customer_email,
			customer_phone, created_at, start_at, end_at
		FROM bookings;

		DROP TABLE bookings;
		ALTER TABLE bookings_new RENAME TO bookings;
	`, defaultPageID, systemUserID, defaultPageID, systemUserID)
	if err != nil {
		return fmt.Errorf("migrate schema version 4: %w", err)
	}
	if err := recordMigrationTx(tx, 4); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema version 4: %w", err)
	}

	return nil
}

func migrateVersion5(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 5)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 5: %w", err)
	}
	if exists != 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin schema version 5: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		CREATE TABLE bookings_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			manage_token TEXT NOT NULL UNIQUE,
			page_id INTEGER NOT NULL,
			host_user_id INTEGER NOT NULL,
			event_slug TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			payment_status TEXT NOT NULL DEFAULT 'none',
			payment_provider_id TEXT NOT NULL DEFAULT '',
			paid_at TEXT,
			expires_at TEXT,
			customer_name TEXT NOT NULL,
			customer_email TEXT NOT NULL,
			customer_phone TEXT,
			created_at TEXT NOT NULL,
			start_at TEXT NOT NULL,
			end_at TEXT NOT NULL,
			FOREIGN KEY (page_id) REFERENCES pages(id),
			FOREIGN KEY (host_user_id) REFERENCES users(id),
			CHECK (status IN ('pending', 'confirmed', 'cancelled', 'expired')),
			CHECK (payment_status IN ('none', 'pending', 'paid', 'failed', 'refunded')),
			CHECK (end_at > start_at)
		);

		INSERT INTO bookings_new (
			id, uid, manage_token, page_id, host_user_id, event_slug, status, payment_status,
			payment_provider_id, paid_at, expires_at, customer_name, customer_email, customer_phone,
			created_at, start_at, end_at
		)
		SELECT id, uid, manage_token, page_id, host_user_id, event_slug, status, 'none', '', NULL, NULL,
			customer_name, customer_email, customer_phone, created_at, start_at, end_at
		FROM bookings;

		DROP TABLE bookings;
		ALTER TABLE bookings_new RENAME TO bookings;
	`)
	if err != nil {
		return fmt.Errorf("migrate schema version 5: %w", err)
	}
	if err := recordMigrationTx(tx, 5); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema version 5: %w", err)
	}

	return nil
}

func migrateVersion6(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 6)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 6: %w", err)
	}
	if exists != 0 {
		return nil
	}

	statements := []string{
		`ALTER TABLE event_types ADD COLUMN paid INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE event_types ADD COLUMN price_cents INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE event_types ADD COLUMN currency TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE event_types ADD COLUMN payment_ttl_minutes INTEGER NOT NULL DEFAULT 0`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			if !strings.Contains(err.Error(), "duplicate column name") {
				return fmt.Errorf("migrate schema version 6: %w", err)
			}
		}
	}
	if err := recordMigration(db, 6); err != nil {
		return err
	}

	return nil
}

func migrateVersion7(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 7)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 7: %w", err)
	}
	if exists != 0 {
		return nil
	}

	_, err := db.Exec(initialEmailDeliveriesTableSQL())
	if err != nil {
		return fmt.Errorf("migrate schema version 7: %w", err)
	}
	if err := recordMigration(db, 7); err != nil {
		return err
	}

	return nil
}

func migrateVersion8(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 8)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 8: %w", err)
	}
	if exists != 0 {
		return nil
	}

	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS calendar_sources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			host_user_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			url TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			UNIQUE(host_user_id, name),
			FOREIGN KEY (host_user_id) REFERENCES users(id) ON DELETE CASCADE,
			CHECK (uid <> ''),
			CHECK (name <> '')
		);

		CREATE TABLE IF NOT EXISTS calendar_busy_windows (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_id INTEGER NOT NULL,
			event_uid TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			start_at TEXT NOT NULL,
			end_at TEXT NOT NULL,
			FOREIGN KEY (source_id) REFERENCES calendar_sources(id) ON DELETE CASCADE,
			CHECK (end_at > start_at)
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate schema version 8: %w", err)
	}
	if err := recordMigration(db, 8); err != nil {
		return err
	}

	return nil
}

func migrateVersion9(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 9)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 9: %w", err)
	}
	if exists != 0 {
		return nil
	}

	now := formatTime(time.Now().UTC())
	statements := []string{
		`ALTER TABLE users ADD COLUMN password_hash TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN created_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN updated_at TEXT NOT NULL DEFAULT ''`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate schema version 9: %w", err)
		}
	}
	if _, err := db.Exec(`UPDATE users SET created_at = ?, updated_at = ? WHERE created_at = '' OR updated_at = ''`, now, now); err != nil {
		return fmt.Errorf("backfill user timestamps: %w", err)
	}
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			token_hash TEXT NOT NULL UNIQUE,
			user_id INTEGER NOT NULL,
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
			CHECK (token_hash <> ''),
			CHECK (expires_at > created_at)
		)
	`)
	if err != nil {
		return fmt.Errorf("create sessions table: %w", err)
	}
	if err := recordMigration(db, 9); err != nil {
		return err
	}

	return nil
}

func migrateVersion10(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 10)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 10: %w", err)
	}
	if exists != 0 {
		return nil
	}

	if _, err := db.Exec(`ALTER TABLE event_types ADD COLUMN description TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate schema version 10: %w", err)
	}
	if err := recordMigration(db, 10); err != nil {
		return err
	}

	return nil
}

func migrateVersion11(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 11)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 11: %w", err)
	}
	if exists != 0 {
		return nil
	}

	statements := []string{
		`ALTER TABLE bookings ADD COLUMN customer_notes TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE event_types ADD COLUMN invitee_question TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE event_types ADD COLUMN invitee_question_default TEXT NOT NULL DEFAULT ''`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate schema version 11: %w", err)
		}
	}
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS booking_guests (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			booking_id INTEGER NOT NULL,
			email TEXT NOT NULL,
			status TEXT NOT NULL,
			decline_token TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL,
			responded_at TEXT,
			FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
			UNIQUE (booking_id, email),
			CHECK (uid <> ''),
			CHECK (email <> ''),
			CHECK (status IN ('invited', 'declined'))
		)
	`)
	if err != nil {
		return fmt.Errorf("create booking guests table: %w", err)
	}
	if err := recordMigration(db, 11); err != nil {
		return err
	}

	return nil
}

func migrateVersion12(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 12)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 12: %w", err)
	}
	if exists != 0 {
		return nil
	}

	_, err := db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_bookings_host_start_end_status_expires
		ON bookings(host_user_id, start_at, end_at, status, expires_at);

		CREATE INDEX IF NOT EXISTS idx_sessions_token_expires
		ON sessions(token_hash, expires_at);

		CREATE INDEX IF NOT EXISTS idx_calendar_sources_host_enabled
		ON calendar_sources(host_user_id, enabled);

		CREATE INDEX IF NOT EXISTS idx_calendar_busy_windows_source_start_end
		ON calendar_busy_windows(source_id, start_at, end_at);

		CREATE INDEX IF NOT EXISTS idx_booking_guests_booking_id_id
		ON booking_guests(booking_id, id);

		CREATE INDEX IF NOT EXISTS idx_booking_guests_decline_lookup
		ON booking_guests(uid, decline_token, booking_id);
	`)
	if err != nil {
		return fmt.Errorf("migrate schema version 12: %w", err)
	}
	if err := recordMigration(db, 12); err != nil {
		return err
	}

	return nil
}

func migrateVersion13(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 13)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 13: %w", err)
	}
	if exists != 0 {
		return nil
	}

	if _, err := db.Exec(`ALTER TABLE event_types ADD COLUMN payment_instructions TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate schema version 13: %w", err)
	}
	if err := recordMigration(db, 13); err != nil {
		return err
	}

	return nil
}

func migrateVersion14(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 14)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 14: %w", err)
	}
	if exists != 0 {
		return nil
	}

	statements := []string{
		`ALTER TABLE calendar_sources ADD COLUMN last_sync_at TEXT`,
		`ALTER TABLE calendar_sources ADD COLUMN last_sync_result TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE calendar_sources ADD COLUMN imported_busy_count INTEGER NOT NULL DEFAULT 0`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate schema version 14: %w", err)
		}
	}
	if err := recordMigration(db, 14); err != nil {
		return err
	}

	return nil
}

func migrateVersion15(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 15)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 15: %w", err)
	}
	if exists != 0 {
		return nil
	}

	if _, err := db.Exec(`ALTER TABLE bookings ADD COLUMN payment_reference TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return fmt.Errorf("migrate schema version 15: %w", err)
	}
	if err := recordMigration(db, 15); err != nil {
		return err
	}

	return nil
}

func migrateVersion17(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 17)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 17: %w", err)
	}
	if exists != 0 {
		return nil
	}

	statements := []string{
		`ALTER TABLE bookings ADD COLUMN confirmed_by TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE bookings ADD COLUMN confirmed_at TEXT`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("migrate schema version 17: %w", err)
		}
	}
	if err := recordMigration(db, 17); err != nil {
		return err
	}

	return nil
}

func migrateVersion19(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 19)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 19: %w", err)
	}
	if exists != 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin schema version 19: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.Exec(fmt.Sprintf(`
		%s;

		INSERT INTO email_deliveries_new (
			id, booking_uid, kind, recipient, status, error, attempts, max_attempts, created_at,
			last_attempt_at, next_attempt_at, sent_at, subject, text_body, html_body, to_json, attachments_json
		)
		SELECT id, booking_uid, kind, recipient, status, error, attempts, max_attempts, created_at,
			last_attempt_at, next_attempt_at, sent_at, subject, text_body, html_body, to_json, attachments_json
		FROM email_deliveries;

		DROP TABLE email_deliveries;
		ALTER TABLE email_deliveries_new RENAME TO email_deliveries;

		CREATE INDEX IF NOT EXISTS idx_email_deliveries_pending
		ON email_deliveries(status, next_attempt_at, created_at);
	`, currentEmailDeliveriesTableSQL("email_deliveries_new")))
	if err != nil {
		return fmt.Errorf("migrate schema version 19: %w", err)
	}
	if err := recordMigrationTx(tx, 19); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema version 19: %w", err)
	}

	return nil
}

func migrateVersion20(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 20)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 20: %w", err)
	}
	if exists != 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin schema version 20: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.Exec(fmt.Sprintf(`
		%s;

		INSERT INTO email_deliveries_new (
			id, booking_uid, kind, recipient, status, error, attempts, max_attempts, created_at,
			last_attempt_at, next_attempt_at, sent_at, subject, text_body, html_body, to_json, attachments_json
		)
		SELECT id, booking_uid, kind, recipient, status, error, attempts, max_attempts, created_at,
			last_attempt_at, next_attempt_at, sent_at, subject, text_body, html_body, to_json, attachments_json
		FROM email_deliveries;

		DROP TABLE email_deliveries;
		ALTER TABLE email_deliveries_new RENAME TO email_deliveries;

		CREATE INDEX IF NOT EXISTS idx_email_deliveries_pending
		ON email_deliveries(status, next_attempt_at, created_at);
	`, currentEmailDeliveriesTableSQL("email_deliveries_new")))
	if err != nil {
		return fmt.Errorf("migrate schema version 20: %w", err)
	}
	if err := recordMigrationTx(tx, 20); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema version 20: %w", err)
	}

	return nil
}

func migrateVersion16(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 16)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 16: %w", err)
	}
	if exists != 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin schema version 16: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.Exec(fmt.Sprintf(`
		%s;

		INSERT INTO email_deliveries_new (id, booking_uid, kind, recipient, status, error, created_at, sent_at)
		SELECT id, booking_uid, kind, recipient, status, error, created_at, sent_at FROM email_deliveries;

		DROP TABLE email_deliveries;
		ALTER TABLE email_deliveries_new RENAME TO email_deliveries;

		CREATE INDEX IF NOT EXISTS idx_email_deliveries_pending
		ON email_deliveries(status, next_attempt_at, created_at);
	`, queuedEmailDeliveriesTableSQL("email_deliveries_new")))
	if err != nil {
		return fmt.Errorf("migrate schema version 16: %w", err)
	}
	if err := recordMigrationTx(tx, 16); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema version 16: %w", err)
	}

	return nil
}

func migrateVersion18(db *sql.DB) error {
	var exists int
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 18)`).Scan(&exists); err != nil {
		return fmt.Errorf("check schema version 18: %w", err)
	}
	if exists != 0 {
		return nil
	}

	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS payment_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			booking_id INTEGER NOT NULL,
			payment_provider_id TEXT NOT NULL DEFAULT '',
			type TEXT NOT NULL,
			message TEXT NOT NULL DEFAULT '',
			actor_uid TEXT NOT NULL DEFAULT '',
			actor_email TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
			CHECK (type IN ('reference_submitted', 'confirm_attempt', 'confirm_success', 'confirm_failure', 'cancel_pending', 'expired'))
		);

		CREATE INDEX IF NOT EXISTS idx_payment_events_booking_id_created_at
		ON payment_events(booking_id, created_at, id)
	`)
	if err != nil {
		return fmt.Errorf("migrate schema version 18: %w", err)
	}
	if err := recordMigration(db, 18); err != nil {
		return err
	}

	return nil
}

func emailDeliveryKindCheck() string {
	quoted := make([]string, 0, len(email.DeliveryKinds()))
	for _, kind := range email.DeliveryKinds() {
		quoted = append(quoted, "'"+strings.ReplaceAll(kind, "'", "''")+"'")
	}

	return "CHECK (kind IN (" + strings.Join(quoted, ", ") + "))"
}

func initialEmailDeliveriesTableSQL() string {
	return fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS email_deliveries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			booking_uid TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL,
			recipient TEXT NOT NULL,
			status TEXT NOT NULL,
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			sent_at TEXT,
			%s,
			CHECK (recipient <> ''),
			CHECK (status IN ('sent', 'failed'))
		)
	`, emailDeliveryKindCheck())
}

func queuedEmailDeliveriesTableSQL(tableName string) string {
	return emailDeliveriesTableSQL(tableName, "'pending', 'sent', 'failed', 'retryable'")
}

func currentEmailDeliveriesTableSQL(tableName string) string {
	return emailDeliveriesTableSQL(tableName, "'pending', 'in_progress', 'sent', 'failed', 'retryable'")
}

func emailDeliveriesTableSQL(tableName, statuses string) string {
	return fmt.Sprintf(`CREATE TABLE %s (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			booking_uid TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL,
			recipient TEXT NOT NULL,
			status TEXT NOT NULL,
			error TEXT NOT NULL DEFAULT '',
			attempts INTEGER NOT NULL DEFAULT 0,
			max_attempts INTEGER NOT NULL DEFAULT 3,
			created_at TEXT NOT NULL,
			last_attempt_at TEXT,
			next_attempt_at TEXT,
			sent_at TEXT,
			subject TEXT NOT NULL DEFAULT '',
			text_body TEXT NOT NULL DEFAULT '',
			html_body TEXT NOT NULL DEFAULT '',
			to_json TEXT NOT NULL DEFAULT '[]',
			attachments_json TEXT NOT NULL DEFAULT '[]',
			%s,
			CHECK (recipient <> ''),
			CHECK (status IN (%s)),
			CHECK (attempts >= 0),
			CHECK (max_attempts > 0)
		)`, tableName, emailDeliveryKindCheck(), statuses)
}

func recordMigration(db *sql.DB, version int) error {
	_, err := db.Exec(
		`INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		version,
		formatTime(time.Now().UTC()),
	)
	if err != nil {
		return fmt.Errorf("record schema version %d: %w", version, err)
	}

	return nil
}

func recordMigrationTx(tx *sql.Tx, version int) error {
	_, err := tx.Exec(
		`INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		version,
		formatTime(time.Now().UTC()),
	)
	if err != nil {
		return fmt.Errorf("record schema version %d: %w", version, err)
	}

	return nil
}
