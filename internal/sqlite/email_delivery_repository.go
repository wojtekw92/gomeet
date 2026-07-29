package sqlite

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/email"
)

func (r BookingRepository) RecordEmailDeliverySent(bookingUID, kind, recipient string, sentAt time.Time) error {
	if sentAt.IsZero() {
		sentAt = time.Now().UTC()
	}
	return r.recordEmailDelivery(bookingUID, kind, recipient, "sent", "", sentAt, sentAt)
}

func (r BookingRepository) RecordEmailDeliveryFailed(bookingUID, kind, recipient, errorText string, attemptedAt time.Time) error {
	if attemptedAt.IsZero() {
		attemptedAt = time.Now().UTC()
	}
	return r.recordEmailDelivery(bookingUID, kind, recipient, "failed", errorText, attemptedAt, time.Time{})
}

func (r BookingRepository) EnqueueEmailDelivery(bookingUID, kind, recipient string, msg email.Message, createdAt time.Time) (int64, error) {
	kind = strings.TrimSpace(kind)
	recipient = strings.TrimSpace(recipient)
	if kind == "" {
		return 0, fmt.Errorf("email delivery kind is required")
	}
	if recipient == "" {
		return 0, fmt.Errorf("email delivery recipient is required")
	}
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	if len(msg.To) == 0 {
		msg.To = []string{recipient}
	}

	toJSON, err := json.Marshal(msg.To)
	if err != nil {
		return 0, fmt.Errorf("encode email recipients: %w", err)
	}
	attachmentsJSON, err := json.Marshal(msg.Attachments)
	if err != nil {
		return 0, fmt.Errorf("encode email attachments: %w", err)
	}

	result, err := r.db.Exec(
		`INSERT INTO email_deliveries (booking_uid, kind, recipient, status, attempts, max_attempts, created_at, subject, text_body, html_body, to_json, attachments_json)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
		strings.TrimSpace(bookingUID),
		kind,
		recipient,
		email.DeliveryStatusPending,
		email.DefaultMaxDeliveryAttempts,
		formatTime(createdAt),
		strings.TrimSpace(msg.Subject),
		msg.TextBody,
		msg.HTMLBody,
		string(toJSON),
		string(attachmentsJSON),
	)
	if err != nil {
		return 0, fmt.Errorf("enqueue email delivery: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("load email delivery id: %w", err)
	}

	return id, nil
}

func (r BookingRepository) MarkEmailDeliverySent(id int64, sentAt time.Time) error {
	if sentAt.IsZero() {
		sentAt = time.Now().UTC()
	}
	_, err := r.db.Exec(
		`UPDATE email_deliveries SET status = ?, error = '', attempts = attempts + 1, sent_at = ?, last_attempt_at = ?, next_attempt_at = NULL WHERE id = ?`,
		email.DeliveryStatusSent,
		formatTime(sentAt),
		formatTime(sentAt),
		id,
	)
	if err != nil {
		return fmt.Errorf("mark email delivery sent: %w", err)
	}

	return nil
}

func (r BookingRepository) MarkEmailDeliveryRetryable(id int64, errorText string, nextAttemptAt, attemptedAt time.Time) error {
	return r.markEmailDeliveryAttempt(id, email.DeliveryStatusRetryable, errorText, nextAttemptAt, attemptedAt)
}

func (r BookingRepository) MarkEmailDeliveryFailed(id int64, errorText string, attemptedAt time.Time) error {
	return r.markEmailDeliveryAttempt(id, email.DeliveryStatusFailed, errorText, time.Time{}, attemptedAt)
}

func (r BookingRepository) ReleaseEmailDelivery(id int64) error {
	_, err := r.db.Exec(
		`UPDATE email_deliveries
		SET status = ?, error = '', last_attempt_at = NULL, next_attempt_at = NULL
		WHERE id = ? AND status = ?`,
		email.DeliveryStatusPending,
		id,
		email.DeliveryStatusInProgress,
	)
	if err != nil {
		return fmt.Errorf("release email delivery: %w", err)
	}

	return nil
}

func (r BookingRepository) markEmailDeliveryAttempt(id int64, status, errorText string, nextAttemptAt, attemptedAt time.Time) error {
	if attemptedAt.IsZero() {
		attemptedAt = time.Now().UTC()
	}
	_, err := r.db.Exec(
		`UPDATE email_deliveries SET status = ?, error = ?, attempts = attempts + 1, last_attempt_at = ?, next_attempt_at = ? WHERE id = ?`,
		status,
		strings.TrimSpace(errorText),
		formatTime(attemptedAt),
		nullTime(nextAttemptAt),
		id,
	)
	if err != nil {
		return fmt.Errorf("mark email delivery %s: %w", status, err)
	}

	return nil
}

func (r BookingRepository) ClaimPendingEmailDeliveries(now time.Time, limit int) ([]email.Delivery, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 {
		limit = 10
	}
	staleTimeout := r.EmailDeliveryStaleTimeout
	if staleTimeout <= 0 {
		staleTimeout = email.DefaultDeliveryStaleTimeout
	}
	staleBefore := now.Add(-staleTimeout)
	rows, err := r.db.Query(
		`UPDATE email_deliveries
		SET status = ?, last_attempt_at = ?, next_attempt_at = NULL
		WHERE id IN (
			SELECT id FROM email_deliveries
			WHERE status = ?
				OR (status = ? AND (next_attempt_at IS NULL OR next_attempt_at <= ?))
				OR (status = ? AND ((last_attempt_at IS NOT NULL AND last_attempt_at <= ?) OR (last_attempt_at IS NULL AND created_at <= ?)))
			ORDER BY created_at, id
			LIMIT ?
		)
		RETURNING id, booking_uid, kind, recipient, status, error, attempts, max_attempts, created_at, last_attempt_at, next_attempt_at, sent_at, subject, text_body, html_body, to_json, attachments_json`,
		email.DeliveryStatusInProgress,
		formatTime(now),
		email.DeliveryStatusPending,
		email.DeliveryStatusRetryable,
		formatTime(now),
		email.DeliveryStatusInProgress,
		formatTime(staleBefore),
		formatTime(staleBefore),
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("claim pending email deliveries: %w", err)
	}
	defer rows.Close()

	var deliveries []email.Delivery
	for rows.Next() {
		delivery, err := scanEmailDelivery(rows)
		if err != nil {
			return nil, err
		}
		deliveries = append(deliveries, delivery)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending email deliveries: %w", err)
	}

	return deliveries, nil
}

func (r BookingRepository) recordEmailDelivery(bookingUID, kind, recipient, status, errorText string, createdAt, sentAt time.Time) error {
	kind = strings.TrimSpace(kind)
	recipient = strings.TrimSpace(recipient)
	if kind == "" {
		return fmt.Errorf("email delivery kind is required")
	}
	if recipient == "" {
		return fmt.Errorf("email delivery recipient is required")
	}
	if createdAt.IsZero() {
		return fmt.Errorf("email delivery created_at is required")
	}

	_, err := r.db.Exec(
		`INSERT INTO email_deliveries (booking_uid, kind, recipient, status, error, created_at, sent_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		strings.TrimSpace(bookingUID),
		kind,
		recipient,
		status,
		strings.TrimSpace(errorText),
		formatTime(createdAt),
		nullTime(sentAt),
	)
	if err != nil {
		return fmt.Errorf("insert email delivery: %w", err)
	}

	return nil
}

var _ email.DeliveryRepository = BookingRepository{}
var _ email.QueueRepository = BookingRepository{}

func scanEmailDelivery(rows *sql.Rows) (email.Delivery, error) {
	var delivery email.Delivery
	var createdAt string
	var lastAttemptAt, nextAttemptAt, sentAt sql.NullString
	var toJSON, attachmentsJSON string
	if err := rows.Scan(
		&delivery.ID,
		&delivery.BookingUID,
		&delivery.Kind,
		&delivery.Recipient,
		&delivery.Status,
		&delivery.Error,
		&delivery.Attempts,
		&delivery.MaxAttempts,
		&createdAt,
		&lastAttemptAt,
		&nextAttemptAt,
		&sentAt,
		&delivery.Message.Subject,
		&delivery.Message.TextBody,
		&delivery.Message.HTMLBody,
		&toJSON,
		&attachmentsJSON,
	); err != nil {
		return email.Delivery{}, fmt.Errorf("scan email delivery: %w", err)
	}

	parsedCreatedAt, err := parseTime(createdAt)
	if err != nil {
		return email.Delivery{}, fmt.Errorf("parse email delivery created_at: %w", err)
	}
	delivery.CreatedAt = parsedCreatedAt
	if delivery.LastAttemptAt, err = parseNullEmailTime(lastAttemptAt); err != nil {
		return email.Delivery{}, err
	}
	if delivery.NextAttemptAt, err = parseNullEmailTime(nextAttemptAt); err != nil {
		return email.Delivery{}, err
	}
	if delivery.SentAt, err = parseNullEmailTime(sentAt); err != nil {
		return email.Delivery{}, err
	}
	if err := json.Unmarshal([]byte(toJSON), &delivery.Message.To); err != nil {
		return email.Delivery{}, fmt.Errorf("decode email recipients: %w", err)
	}
	if err := json.Unmarshal([]byte(attachmentsJSON), &delivery.Message.Attachments); err != nil {
		return email.Delivery{}, fmt.Errorf("decode email attachments: %w", err)
	}

	return delivery, nil
}

func parseNullEmailTime(value sql.NullString) (time.Time, error) {
	if !value.Valid || strings.TrimSpace(value.String) == "" {
		return time.Time{}, nil
	}
	parsed, err := parseTime(value.String)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse email delivery time: %w", err)
	}

	return parsed, nil
}
