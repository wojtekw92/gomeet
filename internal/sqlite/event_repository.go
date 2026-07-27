package sqlite

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/booking"
)

func (r BookingRepository) SaveEventConfig(config booking.EventConfig) error {
	return r.saveEventConfig(config, true)
}

func (r BookingRepository) CreateEventConfig(config booking.EventConfig) error {
	return r.saveEventConfig(config, false)
}

func (r BookingRepository) saveEventConfig(config booking.EventConfig, updateExisting bool) error {
	if err := validateEventConfig(config); err != nil {
		return err
	}
	pageSlug := defaultString(strings.TrimSpace(config.PageSlug), "default")
	hostUserUID := defaultString(strings.TrimSpace(config.HostUserUID), "system")
	eventSlug := strings.TrimSpace(config.Slug)

	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("begin save event config transaction: %w", err)
	}
	defer tx.Rollback()
	pageID, err := resolvePageID(tx, pageSlug)
	if err != nil {
		return err
	}
	hostUserID, err := resolveUserID(tx, hostUserUID)
	if err != nil {
		return err
	}
	if err := ensurePageMember(tx, pageID, hostUserID); err != nil {
		return err
	}

	statement := `INSERT INTO event_types (
			page_id, host_user_id, slug, name, description, location, invitee_question, invitee_question_default, timezone, duration_minutes, slot_interval_minutes,
			buffer_before_minutes, buffer_after_minutes, min_notice_minutes, max_future_minutes,
			paid, price_cents, currency, payment_ttl_minutes, payment_instructions
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if updateExisting {
		statement += ` ON CONFLICT(page_id, slug) DO UPDATE SET
			host_user_id = excluded.host_user_id,
			name = excluded.name,
			description = excluded.description,
			location = excluded.location,
			invitee_question = excluded.invitee_question,
			invitee_question_default = excluded.invitee_question_default,
			timezone = excluded.timezone,
			duration_minutes = excluded.duration_minutes,
			slot_interval_minutes = excluded.slot_interval_minutes,
			buffer_before_minutes = excluded.buffer_before_minutes,
			buffer_after_minutes = excluded.buffer_after_minutes,
			min_notice_minutes = excluded.min_notice_minutes,
			max_future_minutes = excluded.max_future_minutes,
			paid = excluded.paid,
			price_cents = excluded.price_cents,
			currency = excluded.currency,
			payment_ttl_minutes = excluded.payment_ttl_minutes,
			payment_instructions = excluded.payment_instructions`
	}
	_, err = tx.Exec(
		statement,
		pageID,
		hostUserID,
		eventSlug,
		strings.TrimSpace(config.Name),
		strings.TrimSpace(config.Description),
		strings.TrimSpace(config.Location),
		strings.TrimSpace(config.InviteeQuestion),
		strings.TrimSpace(config.InviteeQuestionDefault),
		strings.TrimSpace(config.Timezone),
		int(config.Duration/time.Minute),
		int(config.SlotInterval/time.Minute),
		int(config.BufferBefore/time.Minute),
		int(config.BufferAfter/time.Minute),
		int(config.MinNotice/time.Minute),
		int(config.MaxFuture/time.Minute),
		config.Paid,
		config.PriceCents,
		strings.TrimSpace(config.Currency),
		int(config.PaymentTTL/time.Minute),
		strings.TrimSpace(config.PaymentInstructions),
	)
	if err != nil {
		if !updateExisting && strings.Contains(err.Error(), "UNIQUE constraint failed: event_types.page_id, event_types.slug") {
			return fmt.Errorf("event slug already exists")
		}
		return fmt.Errorf("save event config: %w", err)
	}

	var eventID int64
	if err := tx.QueryRow(`SELECT id FROM event_types WHERE page_id = ? AND slug = ?`, pageID, eventSlug).Scan(&eventID); err != nil {
		return fmt.Errorf("load saved event config id: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM event_availability_rules WHERE event_type_id = ?`, eventID); err != nil {
		return fmt.Errorf("replace event availability rules: %w", err)
	}
	for _, rule := range config.Availability {
		_, err := tx.Exec(
			`INSERT INTO event_availability_rules (event_type_id, weekday, start_time, end_time) VALUES (?, ?, ?, ?)`,
			eventID,
			int(rule.Weekday),
			rule.Start,
			rule.End,
		)
		if err != nil {
			return fmt.Errorf("insert event availability rule: %w", err)
		}
	}

	if _, err := tx.Exec(`DELETE FROM event_availability_exceptions WHERE event_type_id = ?`, eventID); err != nil {
		return fmt.Errorf("replace event availability exceptions: %w", err)
	}
	for _, exception := range config.Exceptions {
		_, err := tx.Exec(
			`INSERT INTO event_availability_exceptions (event_type_id, date, start_time, end_time, type) VALUES (?, ?, ?, ?, ?)`,
			eventID,
			exception.Date.Format("2006-01-02"),
			nullString(exception.Start),
			nullString(exception.End),
			string(exception.Type),
		)
		if err != nil {
			return fmt.Errorf("insert event availability exception: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit save event config transaction: %w", err)
	}

	return nil
}

func (r BookingRepository) LoadEventConfigBySlug(slug string) (booking.EventConfig, error) {
	return r.LoadEventConfigByPageSlug("default", slug)
}

func (r BookingRepository) ListEventConfigsByPageSlug(pageSlug string) ([]booking.EventConfig, error) {
	rows, err := r.db.Query(
		`SELECT event_types.id, pages.slug, users.uid, users.email, event_types.slug, event_types.name, event_types.description, event_types.location,
			event_types.invitee_question, event_types.invitee_question_default, event_types.timezone,
			event_types.duration_minutes, event_types.slot_interval_minutes,
			event_types.buffer_before_minutes, event_types.buffer_after_minutes,
			event_types.min_notice_minutes, event_types.max_future_minutes,
			event_types.paid, event_types.price_cents, event_types.currency, event_types.payment_ttl_minutes,
			event_types.payment_instructions
		FROM event_types
		JOIN pages ON pages.id = event_types.page_id
		JOIN users ON users.id = event_types.host_user_id
		WHERE pages.slug = ?
		ORDER BY event_types.name, event_types.slug`,
		defaultString(strings.TrimSpace(pageSlug), "default"),
	)
	if err != nil {
		return nil, fmt.Errorf("query event configs: %w", err)
	}
	defer rows.Close()

	configs := make([]booking.EventConfig, 0)
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		config, err := scanEventConfigRow(rows, &id)
		if err != nil {
			return nil, err
		}

		ids = append(ids, id)
		configs = append(configs, config)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate event configs: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close event config rows: %w", err)
	}

	for i := range configs {
		if err := r.loadEventConfigDetails(ids[i], &configs[i]); err != nil {
			return nil, err
		}
	}

	return configs, nil
}

func (r BookingRepository) LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error) {
	var id int64
	row := r.db.QueryRow(
		`SELECT event_types.id, pages.slug, users.uid, users.email, event_types.slug, event_types.name, event_types.description, event_types.location,
			event_types.invitee_question, event_types.invitee_question_default, event_types.timezone,
			event_types.duration_minutes, event_types.slot_interval_minutes,
			event_types.buffer_before_minutes, event_types.buffer_after_minutes,
			event_types.min_notice_minutes, event_types.max_future_minutes,
			event_types.paid, event_types.price_cents, event_types.currency, event_types.payment_ttl_minutes,
			event_types.payment_instructions
		FROM event_types
		JOIN pages ON pages.id = event_types.page_id
		JOIN users ON users.id = event_types.host_user_id
		WHERE pages.slug = ? AND event_types.slug = ?`,
		defaultString(strings.TrimSpace(pageSlug), "default"),
		strings.TrimSpace(eventSlug),
	)
	config, err := scanEventConfigRow(row, &id)
	if err == sql.ErrNoRows {
		return booking.EventConfig{}, fmt.Errorf("event config not found")
	}
	if err != nil {
		return booking.EventConfig{}, fmt.Errorf("load event config: %w", err)
	}

	if err := r.loadEventConfigDetails(id, &config); err != nil {
		return booking.EventConfig{}, err
	}

	return config, nil
}

type eventConfigScanner interface {
	Scan(dest ...any) error
}

func scanEventConfigRow(scanner eventConfigScanner, id *int64) (booking.EventConfig, error) {
	var (
		config              booking.EventConfig
		durationMinutes     int
		slotIntervalMinutes int
		bufferBeforeMinutes int
		bufferAfterMinutes  int
		minNoticeMinutes    int
		maxFutureMinutes    int
		paymentTTLMinutes   int
	)
	err := scanner.Scan(
		id,
		&config.PageSlug,
		&config.HostUserUID,
		&config.OrganizerEmail,
		&config.Slug,
		&config.Name,
		&config.Description,
		&config.Location,
		&config.InviteeQuestion,
		&config.InviteeQuestionDefault,
		&config.Timezone,
		&durationMinutes,
		&slotIntervalMinutes,
		&bufferBeforeMinutes,
		&bufferAfterMinutes,
		&minNoticeMinutes,
		&maxFutureMinutes,
		&config.Paid,
		&config.PriceCents,
		&config.Currency,
		&paymentTTLMinutes,
		&config.PaymentInstructions,
	)
	if err != nil {
		return booking.EventConfig{}, err
	}

	config.Duration = time.Duration(durationMinutes) * time.Minute
	config.SlotInterval = time.Duration(slotIntervalMinutes) * time.Minute
	config.BufferBefore = time.Duration(bufferBeforeMinutes) * time.Minute
	config.BufferAfter = time.Duration(bufferAfterMinutes) * time.Minute
	config.MinNotice = time.Duration(minNoticeMinutes) * time.Minute
	config.MaxFuture = time.Duration(maxFutureMinutes) * time.Minute
	config.PaymentTTL = time.Duration(paymentTTLMinutes) * time.Minute

	return config, nil
}

func (r BookingRepository) loadEventConfigDetails(id int64, config *booking.EventConfig) error {
	rules, err := r.loadAvailabilityRules(id)
	if err != nil {
		return err
	}
	config.Availability = rules

	loc, err := time.LoadLocation(config.Timezone)
	if err != nil {
		return fmt.Errorf("load event config timezone: %w", err)
	}

	exceptions, err := r.loadAvailabilityExceptions(id, loc)
	if err != nil {
		return err
	}
	config.Exceptions = exceptions

	return nil
}

func (r BookingRepository) loadAvailabilityRules(eventID int64) ([]booking.AvailabilityRule, error) {
	rows, err := r.db.Query(
		`SELECT weekday, start_time, end_time
		FROM event_availability_rules
		WHERE event_type_id = ?
		ORDER BY weekday, start_time, end_time`,
		eventID,
	)
	if err != nil {
		return nil, fmt.Errorf("query event availability rules: %w", err)
	}
	defer rows.Close()

	rules := make([]booking.AvailabilityRule, 0)
	for rows.Next() {
		var weekday int
		var rule booking.AvailabilityRule
		if err := rows.Scan(&weekday, &rule.Start, &rule.End); err != nil {
			return nil, fmt.Errorf("scan event availability rule: %w", err)
		}
		rule.Weekday = time.Weekday(weekday)
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate event availability rules: %w", err)
	}

	return rules, nil
}

func (r BookingRepository) loadAvailabilityExceptions(eventID int64, loc *time.Location) ([]booking.AvailabilityException, error) {
	rows, err := r.db.Query(
		`SELECT date, start_time, end_time, type
		FROM event_availability_exceptions
		WHERE event_type_id = ?
		ORDER BY date, start_time, end_time, type`,
		eventID,
	)
	if err != nil {
		return nil, fmt.Errorf("query event availability exceptions: %w", err)
	}
	defer rows.Close()

	exceptions := make([]booking.AvailabilityException, 0)
	for rows.Next() {
		var dateText, exceptionType string
		var start, end sql.NullString
		if err := rows.Scan(&dateText, &start, &end, &exceptionType); err != nil {
			return nil, fmt.Errorf("scan event availability exception: %w", err)
		}

		date, err := time.ParseInLocation("2006-01-02", dateText, loc)
		if err != nil {
			return nil, fmt.Errorf("parse event availability exception date: %w", err)
		}

		exceptions = append(exceptions, booking.AvailabilityException{
			Date:  date,
			Start: start.String,
			End:   end.String,
			Type:  booking.ExceptionType(exceptionType),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate event availability exceptions: %w", err)
	}

	return exceptions, nil
}

func validateEventConfig(config booking.EventConfig) error {
	if _, err := config.SlotRequest(time.Now().UTC(), time.Now().UTC()); err != nil {
		return err
	}
	if config.Duration%time.Minute != 0 || config.SlotInterval%time.Minute != 0 || config.BufferBefore%time.Minute != 0 || config.BufferAfter%time.Minute != 0 || config.MinNotice%time.Minute != 0 || config.MaxFuture%time.Minute != 0 {
		return fmt.Errorf("event config durations must use whole minutes")
	}
	if config.PaymentTTL%time.Minute != 0 {
		return fmt.Errorf("event config payment ttl must use whole minutes")
	}
	for _, rule := range config.Availability {
		if rule.Weekday < time.Sunday || rule.Weekday > time.Saturday {
			return fmt.Errorf("unknown weekday")
		}
		if err := validateClockRange(rule.Start, rule.End, "availability"); err != nil {
			return err
		}
	}
	for _, exception := range config.Exceptions {
		if exception.Type != booking.ExceptionUnavailable && exception.Type != booking.ExceptionAvailable {
			return fmt.Errorf("unknown exception type")
		}
		if exception.Date.IsZero() {
			return fmt.Errorf("exception date is required")
		}
		if exception.Start == "" && exception.End == "" {
			continue
		}
		if exception.Start == "" || exception.End == "" {
			return fmt.Errorf("exception start and end must both be set")
		}
		if err := validateClockRange(exception.Start, exception.End, "exception"); err != nil {
			return err
		}
	}

	return nil
}

func validateClockRange(startClock, endClock, label string) error {
	start, err := time.Parse("15:04", startClock)
	if err != nil {
		return fmt.Errorf("parse %s start: %w", label, err)
	}
	end, err := time.Parse("15:04", endClock)
	if err != nil {
		return fmt.Errorf("parse %s end: %w", label, err)
	}
	if !end.After(start) {
		return fmt.Errorf("%s end must be after start", label)
	}

	return nil
}
