package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/booking"
)

const sqliteTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

type BookingRepository struct {
	db                        *sql.DB
	EmailDeliveryStaleTimeout time.Duration
}

type sqlRunner interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

type immediateTransaction struct {
	conn *sql.Conn
	ctx  context.Context
}

func (tx immediateTransaction) Exec(query string, args ...any) (sql.Result, error) {
	return tx.conn.ExecContext(tx.ctx, query, args...)
}

func (tx immediateTransaction) QueryRow(query string, args ...any) *sql.Row {
	return tx.conn.QueryRowContext(tx.ctx, query, args...)
}

func NewBookingRepository(db *sql.DB) BookingRepository {
	return BookingRepository{db: db}
}

func (r BookingRepository) SaveBooking(b booking.Booking) error {
	pageSlug := defaultString(strings.TrimSpace(b.PageSlug), "default")
	hostUserUID := defaultString(strings.TrimSpace(b.HostUserUID), "system")
	eventSlug := strings.TrimSpace(b.EventSlug)
	if !b.End.After(b.Start) {
		return fmt.Errorf("booking end must be after start")
	}
	if strings.TrimSpace(b.UID) == "" {
		return fmt.Errorf("booking uid is required")
	}
	if strings.TrimSpace(b.ManageToken) == "" {
		return fmt.Errorf("booking manage token is required")
	}
	if strings.TrimSpace(b.CustomerName) == "" {
		return fmt.Errorf("booking customer name is required")
	}
	if strings.TrimSpace(b.CustomerEmail) == "" {
		return fmt.Errorf("booking customer email is required")
	}
	if b.Status == "" {
		return fmt.Errorf("booking status is required")
	}
	if !validBookingStatus(b.Status) {
		return fmt.Errorf("invalid booking status %q", b.Status)
	}
	if b.PaymentStatus == "" {
		b.PaymentStatus = booking.PaymentStatusNone
	}
	if !validPaymentStatus(b.PaymentStatus) {
		return fmt.Errorf("invalid payment status %q", b.PaymentStatus)
	}
	if b.Status == booking.BookingStatusPending && b.ExpiresAt.IsZero() {
		return fmt.Errorf("pending booking expires_at is required")
	}
	if b.PaymentStatus == booking.PaymentStatusPaid {
		if b.PaidAt.IsZero() {
			return fmt.Errorf("paid booking paid_at is required")
		}
		if strings.TrimSpace(b.PaymentProviderID) == "" {
			return fmt.Errorf("paid booking payment_provider_id is required")
		}
	}
	if b.CreatedAt.IsZero() {
		return fmt.Errorf("booking created_at is required")
	}
	if b.Sequence < 0 {
		return fmt.Errorf("booking sequence must not be negative")
	}
	for _, guest := range b.Guests {
		if strings.TrimSpace(guest.UID) == "" {
			return fmt.Errorf("booking guest uid is required")
		}
		if strings.TrimSpace(guest.Email) == "" {
			return fmt.Errorf("booking guest email is required")
		}
		if !validGuestStatus(guest.Status) {
			return fmt.Errorf("invalid booking guest status %q", guest.Status)
		}
		if strings.TrimSpace(guest.DeclineToken) == "" {
			return fmt.Errorf("booking guest decline token is required")
		}
		if guest.CreatedAt.IsZero() {
			return fmt.Errorf("booking guest created_at is required")
		}
	}

	ctx := context.Background()
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open save booking connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return fmt.Errorf("begin save booking transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()
	tx := immediateTransaction{conn: conn, ctx: ctx}

	start := formatTime(b.Start)
	end := formatTime(b.End)
	createdAt := formatTime(b.CreatedAt)
	paidAt := nullTime(b.PaidAt)
	expiresAt := nullTime(b.ExpiresAt)
	pageID, err := resolvePageID(tx, pageSlug)
	if err != nil {
		return err
	}
	hostUserID, err := resolveUserID(tx, hostUserUID)
	if err != nil {
		return err
	}
	organizerEmail := strings.TrimSpace(b.OrganizerEmail)
	if organizerEmail == "" {
		if err := tx.QueryRow(`SELECT email FROM users WHERE id = ?`, hostUserID).Scan(&organizerEmail); err != nil {
			return fmt.Errorf("load booking organizer email: %w", err)
		}
	}
	if err := ensurePageMember(tx, pageID, hostUserID); err != nil {
		return err
	}

	var overlaps int
	if err := tx.QueryRow(
		`SELECT EXISTS(
			SELECT 1 FROM bookings
			WHERE host_user_id = ? AND start_at < ? AND end_at > ?
				AND (status = ? OR (status = ? AND expires_at > ?))
		)`,
		hostUserID,
		end,
		start,
		booking.BookingStatusConfirmed,
		booking.BookingStatusPending,
		formatTime(time.Now().UTC()),
	).Scan(&overlaps); err != nil {
		return fmt.Errorf("check booking overlap: %w", err)
	}
	if overlaps != 0 {
		return fmt.Errorf("booking overlaps existing booking")
	}

	result, err := tx.Exec(
		`INSERT INTO bookings (
			uid, manage_token, page_id, host_user_id, organizer_email, ical_sequence, status, payment_status, payment_provider_id, payment_reference, paid_at, expires_at,
			confirmed_at, confirmed_by, event_slug, customer_name, customer_email, customer_phone, customer_notes, created_at, start_at, end_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.UID,
		b.ManageToken,
		pageID,
		hostUserID,
		organizerEmail,
		b.Sequence,
		b.Status,
		b.PaymentStatus,
		strings.TrimSpace(b.PaymentProviderID),
		strings.TrimSpace(b.PaymentReference),
		paidAt,
		expiresAt,
		nullTime(b.ConfirmedAt),
		strings.TrimSpace(b.ConfirmedBy),
		eventSlug,
		b.CustomerName,
		b.CustomerEmail,
		b.CustomerPhone,
		strings.TrimSpace(b.CustomerNotes),
		createdAt,
		start,
		end,
	)
	if err != nil {
		return fmt.Errorf("insert booking: %w", err)
	}
	bookingID, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("read inserted booking id: %w", err)
	}
	for _, guest := range b.Guests {
		_, err := tx.Exec(
			`INSERT INTO booking_guests (uid, booking_id, email, status, decline_token, created_at, responded_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			strings.TrimSpace(guest.UID),
			bookingID,
			strings.TrimSpace(guest.Email),
			guest.Status,
			strings.TrimSpace(guest.DeclineToken),
			formatTime(guest.CreatedAt),
			nullTime(guest.RespondedAt),
		)
		if err != nil {
			return fmt.Errorf("insert booking guest: %w", err)
		}
	}

	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return fmt.Errorf("commit save booking transaction: %w", err)
	}
	committed = true

	return nil
}

func (r BookingRepository) CancelBooking(uid, manageToken string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("begin cancel booking transaction: %w", err)
	}
	defer tx.Rollback()

	var bookingID int64
	var providerID, status, paymentStatus string
	_ = tx.QueryRow(`SELECT id, payment_provider_id, status, payment_status FROM bookings WHERE uid = ? AND manage_token = ?`, uid, manageToken).Scan(&bookingID, &providerID, &status, &paymentStatus)

	result, err := tx.Exec(
		`UPDATE bookings
		SET status = ?, ical_sequence = ical_sequence + 1
		WHERE uid = ? AND manage_token = ? AND status IN (?, ?)`,
		booking.BookingStatusCancelled,
		uid,
		manageToken,
		booking.BookingStatusPending,
		booking.BookingStatusConfirmed,
	)
	if err != nil {
		return fmt.Errorf("cancel booking: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read cancelled booking count: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("booking not found")
	}
	if bookingID != 0 && status == booking.BookingStatusPending && paymentStatus == booking.PaymentStatusPending {
		if err := insertPaymentEvent(tx, bookingID, providerID, booking.PaymentEventCancelPending, "pending payment hold cancelled", "", "", time.Now().UTC()); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cancel booking transaction: %w", err)
	}

	return nil
}

func (r BookingRepository) RescheduleBooking(uid, manageToken string, start, end time.Time) (booking.Booking, error) {
	uid = strings.TrimSpace(uid)
	manageToken = strings.TrimSpace(manageToken)
	if uid == "" || manageToken == "" {
		return booking.Booking{}, fmt.Errorf("booking not found")
	}
	if !end.After(start) {
		return booking.Booking{}, fmt.Errorf("booking end must be after start")
	}

	ctx := context.Background()
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("open reschedule booking connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return booking.Booking{}, fmt.Errorf("begin reschedule booking transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()

	var bookingID, hostUserID int64
	var status string
	var expiresAtText sql.NullString
	if err := conn.QueryRowContext(ctx,
		`SELECT id, host_user_id, status, expires_at FROM bookings WHERE uid = ? AND manage_token = ?`,
		uid,
		manageToken,
	).Scan(&bookingID, &hostUserID, &status, &expiresAtText); err != nil {
		if err == sql.ErrNoRows {
			return booking.Booking{}, fmt.Errorf("booking not found")
		}
		return booking.Booking{}, fmt.Errorf("load booking for reschedule: %w", err)
	}
	if status != booking.BookingStatusConfirmed && status != booking.BookingStatusPending {
		return booking.Booking{}, fmt.Errorf("booking cannot be rescheduled")
	}
	if status == booking.BookingStatusPending && expiresAtText.Valid {
		expiresAt, err := parseTime(expiresAtText.String)
		if err != nil {
			return booking.Booking{}, fmt.Errorf("parse booking expires_at: %w", err)
		}
		if !expiresAt.After(time.Now().UTC()) {
			return booking.Booking{}, fmt.Errorf("booking cannot be rescheduled")
		}
	}

	startText := formatTime(start)
	endText := formatTime(end)
	var overlaps int
	if err := conn.QueryRowContext(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM bookings
			WHERE host_user_id = ? AND id <> ? AND start_at < ? AND end_at > ?
				AND (status = ? OR (status = ? AND expires_at > ?))
		)`,
		hostUserID,
		bookingID,
		endText,
		startText,
		booking.BookingStatusConfirmed,
		booking.BookingStatusPending,
		formatTime(time.Now().UTC()),
	).Scan(&overlaps); err != nil {
		return booking.Booking{}, fmt.Errorf("check booking overlap: %w", err)
	}
	if overlaps != 0 {
		return booking.Booking{}, fmt.Errorf("booking overlaps existing booking")
	}

	result, err := conn.ExecContext(ctx,
		`UPDATE bookings SET start_at = ?, end_at = ?, ical_sequence = ical_sequence + 1 WHERE id = ?`,
		startText,
		endText,
		bookingID,
	)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("update booking time: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return booking.Booking{}, fmt.Errorf("read rescheduled booking count: %w", err)
	}
	if rowsAffected == 0 {
		return booking.Booking{}, fmt.Errorf("booking not found")
	}

	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return booking.Booking{}, fmt.Errorf("commit reschedule booking transaction: %w", err)
	}
	committed = true

	loaded, err := scanBookingRow(conn.QueryRowContext(ctx,
		`SELECT bookings.uid, bookings.manage_token, pages.slug, users.uid, bookings.organizer_email, bookings.ical_sequence, bookings.status, bookings.event_slug,
			bookings.payment_status, bookings.payment_provider_id, bookings.payment_reference, bookings.paid_at, bookings.expires_at,
			bookings.confirmed_at, bookings.confirmed_by, bookings.customer_name, bookings.customer_email, bookings.customer_phone, bookings.customer_notes, bookings.created_at,
			bookings.start_at, bookings.end_at
		FROM bookings
		JOIN pages ON pages.id = bookings.page_id
		JOIN users ON users.id = bookings.host_user_id
		WHERE bookings.uid = ?`,
		uid,
	))
	if err != nil {
		return booking.Booking{}, err
	}
	loaded.Guests, err = loadBookingGuestsContext(ctx, conn, loaded.UID)
	if err != nil {
		return booking.Booking{}, err
	}

	return loaded, nil
}

func (r BookingRepository) ForceCancelBooking(uid, actorUID, actorEmail string) error {
	actorUID = strings.TrimSpace(actorUID)
	actorEmail = strings.TrimSpace(actorEmail)
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("begin force cancel booking transaction: %w", err)
	}
	defer tx.Rollback()

	var bookingID int64
	var providerID, status, paymentStatus string
	_ = tx.QueryRow(`SELECT id, payment_provider_id, status, payment_status FROM bookings WHERE uid = ?`, uid).Scan(&bookingID, &providerID, &status, &paymentStatus)

	result, err := tx.Exec(
		`UPDATE bookings
		SET status = ?, ical_sequence = ical_sequence + 1
		WHERE uid = ? AND status IN (?, ?)`,
		booking.BookingStatusCancelled,
		uid,
		booking.BookingStatusPending,
		booking.BookingStatusConfirmed,
	)
	if err != nil {
		return fmt.Errorf("force cancel booking: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read force cancelled booking count: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("booking not found")
	}
	if bookingID != 0 && status == booking.BookingStatusPending && paymentStatus == booking.PaymentStatusPending {
		if err := insertPaymentEvent(tx, bookingID, providerID, booking.PaymentEventCancelPending, "pending payment hold cancelled", actorUID, actorEmail, time.Now().UTC()); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit force cancel booking transaction: %w", err)
	}

	return nil
}

func (r BookingRepository) DeclineBookingGuest(bookingUID, guestUID, declineToken string, respondedAt time.Time) error {
	bookingUID = strings.TrimSpace(bookingUID)
	guestUID = strings.TrimSpace(guestUID)
	declineToken = strings.TrimSpace(declineToken)
	if bookingUID == "" || guestUID == "" || declineToken == "" {
		return fmt.Errorf("booking guest not found")
	}
	if respondedAt.IsZero() {
		respondedAt = time.Now().UTC()
	}

	result, err := r.db.Exec(
		`UPDATE booking_guests
		SET status = ?, responded_at = ?
		WHERE uid = ? AND decline_token = ? AND booking_id = (SELECT id FROM bookings WHERE uid = ?)`,
		booking.BookingGuestStatusDeclined,
		formatTime(respondedAt),
		guestUID,
		declineToken,
		bookingUID,
	)
	if err != nil {
		return fmt.Errorf("decline booking guest: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read declined booking guest count: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("booking guest not found")
	}

	return nil
}

func (r BookingRepository) ListBookings(start, end time.Time) ([]booking.Booking, error) {
	return r.listBookings("", start, end)
}

func (r BookingRepository) ListBookingsForPage(pageSlug string, start, end time.Time) ([]booking.Booking, error) {
	return r.listBookings(defaultString(strings.TrimSpace(pageSlug), "default"), start, end)
}

func (r BookingRepository) LoadBookingByUIDAndManageToken(uid, manageToken string) (booking.Booking, error) {
	uid = strings.TrimSpace(uid)
	manageToken = strings.TrimSpace(manageToken)
	if uid == "" || manageToken == "" {
		return booking.Booking{}, fmt.Errorf("booking not found")
	}

	loaded, err := scanBookingRow(r.db.QueryRow(
		`SELECT bookings.uid, bookings.manage_token, pages.slug, users.uid, bookings.organizer_email, bookings.ical_sequence, bookings.status, bookings.event_slug,
			bookings.payment_status, bookings.payment_provider_id, bookings.payment_reference, bookings.paid_at, bookings.expires_at,
			bookings.confirmed_at, bookings.confirmed_by, bookings.customer_name, bookings.customer_email, bookings.customer_phone, bookings.customer_notes, bookings.created_at,
			bookings.start_at, bookings.end_at
		FROM bookings
		JOIN pages ON pages.id = bookings.page_id
		JOIN users ON users.id = bookings.host_user_id
		WHERE bookings.uid = ? AND bookings.manage_token = ?`,
		uid,
		manageToken,
	))
	if err != nil {
		if strings.Contains(err.Error(), sql.ErrNoRows.Error()) {
			return booking.Booking{}, fmt.Errorf("booking not found")
		}

		return booking.Booking{}, err
	}
	loaded.Guests, err = loadBookingGuests(r.db, loaded.UID)
	if err != nil {
		return booking.Booking{}, err
	}

	return loaded, nil
}

func (r BookingRepository) LoadBookingByUID(uid string) (booking.Booking, error) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return booking.Booking{}, fmt.Errorf("booking not found")
	}

	loaded, err := scanBookingRow(r.db.QueryRow(
		`SELECT bookings.uid, bookings.manage_token, pages.slug, users.uid, bookings.organizer_email, bookings.ical_sequence, bookings.status, bookings.event_slug,
			bookings.payment_status, bookings.payment_provider_id, bookings.payment_reference, bookings.paid_at, bookings.expires_at,
			bookings.confirmed_at, bookings.confirmed_by, bookings.customer_name, bookings.customer_email, bookings.customer_phone, bookings.customer_notes, bookings.created_at,
			bookings.start_at, bookings.end_at
		FROM bookings
		JOIN pages ON pages.id = bookings.page_id
		JOIN users ON users.id = bookings.host_user_id
		WHERE bookings.uid = ?`,
		uid,
	))
	if err != nil {
		if strings.Contains(err.Error(), sql.ErrNoRows.Error()) {
			return booking.Booking{}, fmt.Errorf("booking not found")
		}

		return booking.Booking{}, err
	}
	loaded.Guests, err = loadBookingGuests(r.db, loaded.UID)
	if err != nil {
		return booking.Booking{}, err
	}

	return loaded, nil
}

func (r BookingRepository) listBookings(pageSlug string, start, end time.Time) ([]booking.Booking, error) {
	if !end.After(start) {
		return nil, fmt.Errorf("booking list end must be after start")
	}

	args := []any{formatTime(end), formatTime(start)}
	pageFilter := ""
	if pageSlug != "" {
		pageFilter = " AND pages.slug = ?"
		args = append(args, pageSlug)
	}

	rows, err := r.db.Query(
		`SELECT bookings.uid, bookings.manage_token, pages.slug, users.uid, bookings.organizer_email, bookings.ical_sequence, bookings.status, bookings.event_slug,
			bookings.payment_status, bookings.payment_provider_id, bookings.payment_reference, bookings.paid_at, bookings.expires_at,
			bookings.confirmed_at, bookings.confirmed_by, bookings.customer_name, bookings.customer_email, bookings.customer_phone, bookings.customer_notes, bookings.created_at,
			bookings.start_at, bookings.end_at
		FROM bookings
		JOIN pages ON pages.id = bookings.page_id
		JOIN users ON users.id = bookings.host_user_id
		WHERE bookings.start_at < ? AND bookings.end_at > ?`+pageFilter+`
		ORDER BY bookings.start_at, bookings.end_at, bookings.uid`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("query bookings: %w", err)
	}
	defer rows.Close()

	bookings := make([]booking.Booking, 0)
	for rows.Next() {
		b, err := scanBookingRow(rows)
		if err != nil {
			return nil, err
		}
		bookings = append(bookings, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate bookings: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close booking rows: %w", err)
	}
	for i := range bookings {
		guests, err := loadBookingGuests(r.db, bookings[i].UID)
		if err != nil {
			return nil, err
		}
		bookings[i].Guests = guests
	}

	return bookings, nil
}

type bookingScanner interface {
	Scan(dest ...any) error
}

type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func scanBookingRow(scanner bookingScanner) (booking.Booking, error) {
	var b booking.Booking
	var createdAtText, startText, endText string
	var paidAtText, expiresAtText, confirmedAtText sql.NullString
	if err := scanner.Scan(
		&b.UID,
		&b.ManageToken,
		&b.PageSlug,
		&b.HostUserUID,
		&b.OrganizerEmail,
		&b.Sequence,
		&b.Status,
		&b.EventSlug,
		&b.PaymentStatus,
		&b.PaymentProviderID,
		&b.PaymentReference,
		&paidAtText,
		&expiresAtText,
		&confirmedAtText,
		&b.ConfirmedBy,
		&b.CustomerName,
		&b.CustomerEmail,
		&b.CustomerPhone,
		&b.CustomerNotes,
		&createdAtText,
		&startText,
		&endText,
	); err != nil {
		return booking.Booking{}, fmt.Errorf("scan booking: %w", err)
	}

	createdAt, err := parseTime(createdAtText)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("parse booking created_at: %w", err)
	}
	bookingStart, err := parseTime(startText)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("parse booking start: %w", err)
	}
	bookingEnd, err := parseTime(endText)
	if err != nil {
		return booking.Booking{}, fmt.Errorf("parse booking end: %w", err)
	}

	b.CreatedAt = createdAt
	b.Start = bookingStart
	b.End = bookingEnd
	if paidAtText.Valid {
		paidAt, err := parseTime(paidAtText.String)
		if err != nil {
			return booking.Booking{}, fmt.Errorf("parse booking paid_at: %w", err)
		}
		b.PaidAt = paidAt
	}
	if expiresAtText.Valid {
		expiresAt, err := parseTime(expiresAtText.String)
		if err != nil {
			return booking.Booking{}, fmt.Errorf("parse booking expires_at: %w", err)
		}
		b.ExpiresAt = expiresAt
	}
	if confirmedAtText.Valid {
		confirmedAt, err := parseTime(confirmedAtText.String)
		if err != nil {
			return booking.Booking{}, fmt.Errorf("parse booking confirmed_at: %w", err)
		}
		b.ConfirmedAt = confirmedAt
	}

	return b, nil
}

func loadBookingGuests(q queryer, bookingUID string) ([]booking.BookingGuest, error) {
	rows, err := q.Query(
		`SELECT booking_guests.uid, booking_guests.email, booking_guests.status, booking_guests.decline_token,
			booking_guests.created_at, booking_guests.responded_at
		FROM booking_guests
		JOIN bookings ON bookings.id = booking_guests.booking_id
		WHERE bookings.uid = ?
		ORDER BY booking_guests.id`,
		strings.TrimSpace(bookingUID),
	)
	if err != nil {
		return nil, fmt.Errorf("query booking guests: %w", err)
	}
	defer rows.Close()

	guests := make([]booking.BookingGuest, 0)
	for rows.Next() {
		var guest booking.BookingGuest
		var createdAtText string
		var respondedAtText sql.NullString
		if err := rows.Scan(&guest.UID, &guest.Email, &guest.Status, &guest.DeclineToken, &createdAtText, &respondedAtText); err != nil {
			return nil, fmt.Errorf("scan booking guest: %w", err)
		}
		createdAt, err := parseTime(createdAtText)
		if err != nil {
			return nil, fmt.Errorf("parse booking guest created_at: %w", err)
		}
		guest.CreatedAt = createdAt
		if respondedAtText.Valid {
			respondedAt, err := parseTime(respondedAtText.String)
			if err != nil {
				return nil, fmt.Errorf("parse booking guest responded_at: %w", err)
			}
			guest.RespondedAt = respondedAt
		}
		guests = append(guests, guest)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate booking guests: %w", err)
	}

	return guests, nil
}

func loadBookingGuestsContext(ctx context.Context, conn *sql.Conn, bookingUID string) ([]booking.BookingGuest, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT booking_guests.uid, booking_guests.email, booking_guests.status, booking_guests.decline_token,
			booking_guests.created_at, booking_guests.responded_at
		FROM booking_guests
		JOIN bookings ON bookings.id = booking_guests.booking_id
		WHERE bookings.uid = ?
		ORDER BY booking_guests.id`,
		strings.TrimSpace(bookingUID),
	)
	if err != nil {
		return nil, fmt.Errorf("query booking guests: %w", err)
	}
	defer rows.Close()

	guests := make([]booking.BookingGuest, 0)
	for rows.Next() {
		var guest booking.BookingGuest
		var createdAtText string
		var respondedAtText sql.NullString
		if err := rows.Scan(&guest.UID, &guest.Email, &guest.Status, &guest.DeclineToken, &createdAtText, &respondedAtText); err != nil {
			return nil, fmt.Errorf("scan booking guest: %w", err)
		}
		createdAt, err := parseTime(createdAtText)
		if err != nil {
			return nil, fmt.Errorf("parse booking guest created_at: %w", err)
		}
		guest.CreatedAt = createdAt
		if respondedAtText.Valid {
			respondedAt, err := parseTime(respondedAtText.String)
			if err != nil {
				return nil, fmt.Errorf("parse booking guest responded_at: %w", err)
			}
			guest.RespondedAt = respondedAt
		}
		guests = append(guests, guest)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate booking guests: %w", err)
	}

	return guests, nil
}

func resolvePageID(tx sqlRunner, slug string) (int64, error) {
	if _, err := tx.Exec(`INSERT OR IGNORE INTO pages (slug, name) VALUES (?, ?)`, slug, slug); err != nil {
		return 0, fmt.Errorf("resolve page: %w", err)
	}

	var id int64
	if err := tx.QueryRow(`SELECT id FROM pages WHERE slug = ?`, slug).Scan(&id); err != nil {
		return 0, fmt.Errorf("load page: %w", err)
	}

	return id, nil
}

func resolveUserID(tx sqlRunner, uid string) (int64, error) {
	now := formatTime(time.Now().UTC())
	if _, err := tx.Exec(`INSERT OR IGNORE INTO users (uid, email, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, uid, uid+"@gomeet.local", uid, now, now); err != nil {
		return 0, fmt.Errorf("resolve user: %w", err)
	}

	var id int64
	if err := tx.QueryRow(`SELECT id FROM users WHERE uid = ?`, uid).Scan(&id); err != nil {
		return 0, fmt.Errorf("load user: %w", err)
	}

	return id, nil
}

func ensurePageMember(tx sqlRunner, pageID, userID int64) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO page_members (page_id, user_id, role) VALUES (?, ?, 'owner')`, pageID, userID)
	if err != nil {
		return fmt.Errorf("ensure page member: %w", err)
	}

	return nil
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}

func validBookingStatus(status string) bool {
	switch status {
	case booking.BookingStatusPending, booking.BookingStatusConfirmed, booking.BookingStatusCancelled, booking.BookingStatusExpired:
		return true
	default:
		return false
	}
}

func validPaymentStatus(status string) bool {
	switch status {
	case booking.PaymentStatusNone, booking.PaymentStatusPending, booking.PaymentStatusPaid, booking.PaymentStatusFailed, booking.PaymentStatusRefunded:
		return true
	default:
		return false
	}
}

func validGuestStatus(status string) bool {
	switch status {
	case booking.BookingGuestStatusInvited, booking.BookingGuestStatusDeclined:
		return true
	default:
		return false
	}
}

func nullString(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}

func nullTime(value time.Time) sql.NullString {
	if value.IsZero() {
		return sql.NullString{}
	}

	return sql.NullString{String: formatTime(value), Valid: true}
}

func boolInt(value bool) int {
	if value {
		return 1
	}

	return 0
}

func formatTime(t time.Time) string {
	return t.UTC().Format(sqliteTimeLayout)
}

func parseTime(value string) (time.Time, error) {
	parsed, err := time.Parse(sqliteTimeLayout, value)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339Nano, value)
	}
	if err != nil {
		return time.Time{}, err
	}

	return parsed.UTC(), nil
}
