package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/booking"
)

func (r BookingRepository) ConfirmPaidBooking(providerID string, paidAt time.Time, actorUID, actorEmail string) (booking.Booking, error) {
	providerID = strings.TrimSpace(providerID)
	actorUID = strings.TrimSpace(actorUID)
	actorEmail = strings.TrimSpace(actorEmail)
	if providerID == "" {
		return booking.Booking{}, fmt.Errorf("payment provider id is required")
	}
	if paidAt.IsZero() {
		return booking.Booking{}, fmt.Errorf("paid_at is required")
	}

	ctx := context.Background()
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("open confirm paid booking connection: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return booking.Booking{}, fmt.Errorf("begin confirm paid booking transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()
	tx := immediateTransaction{conn: conn, ctx: ctx}
	bookingID, _, err := paymentEventBookingByProvider(tx, providerID)
	if err == nil {
		if err := insertPaymentEvent(tx, bookingID, providerID, booking.PaymentEventConfirmAttempt, "manual payment confirmation attempted", actorUID, actorEmail, paidAt); err != nil {
			return booking.Booking{}, err
		}
	}

	result, err := tx.Exec(
		`UPDATE bookings
		SET status = ?, payment_status = ?, paid_at = ?, confirmed_at = ?, confirmed_by = ?
		WHERE payment_provider_id = ? AND status = ? AND payment_status = ? AND expires_at > ?`,
		booking.BookingStatusConfirmed,
		booking.PaymentStatusPaid,
		formatTime(paidAt),
		formatTime(paidAt),
		actorUID,
		providerID,
		booking.BookingStatusPending,
		booking.PaymentStatusPending,
		formatTime(paidAt),
	)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("confirm paid booking: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return booking.Booking{}, fmt.Errorf("read confirmed paid booking count: %w", err)
	}
	if rowsAffected == 0 {
		var status string
		var expiresAtText sql.NullString
		if err := tx.QueryRow(`SELECT status, expires_at FROM bookings WHERE payment_provider_id = ?`, providerID).Scan(&status, &expiresAtText); err == nil {
			if status == booking.BookingStatusExpired || bookingExpiredAt(expiresAtText, paidAt) {
				if bookingID != 0 {
					if err := insertPaymentEvent(tx, bookingID, providerID, booking.PaymentEventConfirmFailure, "booking payment hold expired", actorUID, actorEmail, paidAt); err != nil {
						return booking.Booking{}, err
					}
					if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
						return booking.Booking{}, fmt.Errorf("commit confirm paid booking failure event: %w", err)
					}
					committed = true
				}
				return booking.Booking{}, fmt.Errorf("booking payment hold expired")
			}
		}
		if bookingID != 0 {
			if err := insertPaymentEvent(tx, bookingID, providerID, booking.PaymentEventConfirmFailure, "booking not found", actorUID, actorEmail, paidAt); err != nil {
				return booking.Booking{}, err
			}
			if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
				return booking.Booking{}, fmt.Errorf("commit confirm paid booking failure event: %w", err)
			}
			committed = true
		}
		return booking.Booking{}, fmt.Errorf("booking not found")
	}
	if err := insertPaymentEvent(tx, bookingID, providerID, booking.PaymentEventConfirmSuccess, "manual payment confirmed", actorUID, actorEmail, paidAt); err != nil {
		return booking.Booking{}, err
	}

	confirmed, err := scanBookingRow(tx.QueryRow(
		`SELECT bookings.uid, bookings.manage_token, pages.slug, users.uid, bookings.organizer_email, bookings.ical_sequence, bookings.status, bookings.event_slug,
			bookings.payment_status, bookings.payment_provider_id, bookings.payment_reference, bookings.paid_at, bookings.expires_at,
			bookings.confirmed_at, bookings.confirmed_by, bookings.customer_name, bookings.customer_email, bookings.customer_phone, bookings.customer_notes, bookings.created_at,
			bookings.start_at, bookings.end_at
		FROM bookings
		JOIN pages ON pages.id = bookings.page_id
		JOIN users ON users.id = bookings.host_user_id
		WHERE bookings.payment_provider_id = ?`,
		providerID,
	))
	if err != nil {
		return booking.Booking{}, err
	}
	confirmed.Guests, err = loadBookingGuestsContext(ctx, conn, confirmed.UID)
	if err != nil {
		return booking.Booking{}, err
	}

	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return booking.Booking{}, fmt.Errorf("commit confirm paid booking transaction: %w", err)
	}
	committed = true

	return confirmed, nil
}

func (r BookingRepository) UpdatePaymentReference(uid, manageToken, reference string, now time.Time) (booking.Booking, error) {
	uid = strings.TrimSpace(uid)
	manageToken = strings.TrimSpace(manageToken)
	if uid == "" || manageToken == "" {
		return booking.Booking{}, fmt.Errorf("booking not found")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := r.db.Begin()
	if err != nil {
		return booking.Booking{}, fmt.Errorf("begin update payment reference transaction: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.Exec(
		`UPDATE bookings
		SET payment_reference = ?
		WHERE uid = ? AND manage_token = ? AND status = ? AND payment_status = ? AND expires_at > ?`,
		strings.TrimSpace(reference),
		uid,
		manageToken,
		booking.BookingStatusPending,
		booking.PaymentStatusPending,
		formatTime(now),
	)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("update payment reference: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return booking.Booking{}, fmt.Errorf("read updated payment reference count: %w", err)
	}
	if rowsAffected == 0 {
		return booking.Booking{}, fmt.Errorf("booking cannot accept payment reference")
	}
	bookingID, providerID, err := paymentEventBookingByUID(tx, uid)
	if err != nil {
		return booking.Booking{}, err
	}
	if err := insertPaymentEvent(tx, bookingID, providerID, booking.PaymentEventReferenceSubmitted, "payment reference submitted", "", "", now); err != nil {
		return booking.Booking{}, err
	}
	if err := tx.Commit(); err != nil {
		return booking.Booking{}, fmt.Errorf("commit update payment reference transaction: %w", err)
	}

	return r.LoadBookingByUIDAndManageToken(uid, manageToken)
}

func bookingExpiredAt(expiresAtText sql.NullString, now time.Time) bool {
	if !expiresAtText.Valid {
		return false
	}
	expiresAt, err := parseTime(expiresAtText.String)
	if err != nil {
		return false
	}
	return !expiresAt.After(now)
}

func (r BookingRepository) ExpirePendingPaidBookings(now time.Time) (int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin expire pending paid bookings transaction: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query(
		`SELECT id, payment_provider_id FROM bookings
		WHERE status = ? AND payment_status = ? AND expires_at <= ?`,
		booking.BookingStatusPending,
		booking.PaymentStatusPending,
		formatTime(now),
	)
	if err != nil {
		return 0, fmt.Errorf("query expiring paid bookings: %w", err)
	}
	expiring := make([]struct {
		id         int64
		providerID string
	}, 0)
	for rows.Next() {
		var item struct {
			id         int64
			providerID string
		}
		if err := rows.Scan(&item.id, &item.providerID); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan expiring paid booking: %w", err)
		}
		expiring = append(expiring, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("iterate expiring paid bookings: %w", err)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("close expiring paid bookings: %w", err)
	}

	result, err := tx.Exec(
		`UPDATE bookings
		SET status = ?
		WHERE status = ? AND payment_status = ? AND expires_at <= ?`,
		booking.BookingStatusExpired,
		booking.BookingStatusPending,
		booking.PaymentStatusPending,
		formatTime(now),
	)
	if err != nil {
		return 0, fmt.Errorf("expire pending paid bookings: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read expired booking count: %w", err)
	}
	for _, item := range expiring {
		if err := insertPaymentEvent(tx, item.id, item.providerID, booking.PaymentEventExpired, "payment hold expired", "", "", now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit expire pending paid bookings transaction: %w", err)
	}

	return count, nil
}

func (r BookingRepository) LoadPaymentEventsForBooking(bookingUID string) ([]booking.PaymentEvent, error) {
	bookingUID = strings.TrimSpace(bookingUID)
	if bookingUID == "" {
		return nil, fmt.Errorf("booking not found")
	}
	rows, err := r.db.Query(
		`SELECT bookings.uid, payment_events.payment_provider_id, payment_events.type, payment_events.message,
			payment_events.actor_uid, payment_events.actor_email, payment_events.created_at
		FROM payment_events
		JOIN bookings ON bookings.id = payment_events.booking_id
		WHERE bookings.uid = ?
		ORDER BY payment_events.created_at, payment_events.id`,
		bookingUID,
	)
	if err != nil {
		return nil, fmt.Errorf("query payment events: %w", err)
	}
	defer rows.Close()

	events := make([]booking.PaymentEvent, 0)
	for rows.Next() {
		var event booking.PaymentEvent
		var createdAtText string
		if err := rows.Scan(&event.BookingUID, &event.PaymentProviderID, &event.Type, &event.Message, &event.ActorUID, &event.ActorEmail, &createdAtText); err != nil {
			return nil, fmt.Errorf("scan payment event: %w", err)
		}
		createdAt, err := parseTime(createdAtText)
		if err != nil {
			return nil, fmt.Errorf("parse payment event created_at: %w", err)
		}
		event.CreatedAt = createdAt
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate payment events: %w", err)
	}

	return events, nil
}

func paymentEventBookingByProvider(tx sqlRunner, providerID string) (int64, string, error) {
	var bookingID int64
	var bookingUID string
	err := tx.QueryRow(`SELECT id, uid FROM bookings WHERE payment_provider_id = ?`, providerID).Scan(&bookingID, &bookingUID)
	if err != nil {
		return 0, "", err
	}
	return bookingID, bookingUID, nil
}

func paymentEventBookingByUID(tx *sql.Tx, uid string) (int64, string, error) {
	var bookingID int64
	var providerID string
	err := tx.QueryRow(`SELECT id, payment_provider_id FROM bookings WHERE uid = ?`, uid).Scan(&bookingID, &providerID)
	if err != nil {
		return 0, "", fmt.Errorf("load booking for payment event: %w", err)
	}
	return bookingID, providerID, nil
}

func insertPaymentEvent(tx sqlRunner, bookingID int64, providerID, eventType, message, actorUID, actorEmail string, createdAt time.Time) error {
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	_, err := tx.Exec(
		`INSERT INTO payment_events (booking_id, payment_provider_id, type, message, actor_uid, actor_email, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		bookingID,
		strings.TrimSpace(providerID),
		eventType,
		strings.TrimSpace(message),
		strings.TrimSpace(actorUID),
		strings.TrimSpace(actorEmail),
		formatTime(createdAt),
	)
	if err != nil {
		return fmt.Errorf("insert payment event: %w", err)
	}
	return nil
}
