// Package calendarwrite keeps a host's external calendar in step with their
// GoMeet bookings. It holds the provider-neutral rules; the google and
// calendar (CalDAV) packages supply the transport.
//
// The rule is simple: confirmed bookings exist as events, everything else is
// removed. Each booking's last written state is stored per provider, so a
// failed write is retried with backoff and never affects the booking itself.
package calendarwrite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	ProviderGoogle = "google"
	ProviderCalDAV = "caldav"

	// Interval is how often background writers reconcile bookings.
	Interval = time.Minute

	// eventIDPrefix marks events written by GoMeet. Google event IDs must use
	// base32hex characters (a-v, 0-9); every letter here and hex digits do.
	eventIDPrefix = "gomeet"
	// pastBookingWindow limits work to bookings that have not long finished.
	pastBookingWindow = 24 * time.Hour
	maxRetryDelay     = time.Hour
)

type Action int

const (
	ActionNone Action = iota
	ActionPut
	ActionDelete
)

// BookingWrite is one booking together with what GoMeet last wrote for it.
type BookingWrite struct {
	BookingUID    string
	HostUserUID   string
	Status        string
	EventName     string
	Location      string
	CustomerName  string
	CustomerEmail string
	CustomerPhone string
	CustomerNotes string
	WorkspaceSlug string
	Start         time.Time
	End           time.Time
	Synced        Synced
}

type Synced struct {
	Present  bool
	Start    time.Time
	End      time.Time
	Attempts int
}

type WriteSuccess struct {
	BookingUID string
	Present    bool
	Start      time.Time
	End        time.Time
	At         time.Time
}

type WriteFailure struct {
	BookingUID    string
	Error         string
	NextAttemptAt time.Time
	At            time.Time
}

// Event is a booking as it appears in the host's calendar.
type Event struct {
	ID          string
	BookingUID  string
	Summary     string
	Description string
	Location    string
	Start       time.Time
	End         time.Time
}

type Repository interface {
	ListBookingWrites(provider, hostUserUID string, endsAfter, now time.Time) ([]BookingWrite, error)
	RecordWriteSuccess(provider string, success WriteSuccess) error
	RecordWriteFailure(provider string, failure WriteFailure) error
}

// Target is one connected calendar.
type Target interface {
	PutEvent(ctx context.Context, event Event) error
	DeleteEvent(ctx context.Context, eventID string) error
}

func EventID(bookingUID string) string {
	sum := sha256.Sum256([]byte(bookingUID))
	return eventIDPrefix + hex.EncodeToString(sum[:16])
}

// IsGoMeetEventUID reports whether an iCal UID belongs to an event GoMeet wrote,
// so importing busy time does not block a slot twice or keep a cancelled one.
func IsGoMeetEventUID(uid string) bool {
	id, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(uid)), "@")
	if !strings.HasPrefix(id, eventIDPrefix) || len(id) != len(eventIDPrefix)+32 {
		return false
	}
	_, err := hex.DecodeString(id[len(eventIDPrefix):])
	return err == nil
}

func PlanWrite(w BookingWrite) Action {
	wanted := w.Status == "confirmed"
	switch {
	case wanted && !w.Synced.Present:
		return ActionPut
	case wanted && (!w.Synced.Start.Equal(w.Start) || !w.Synced.End.Equal(w.End)):
		return ActionPut
	case !wanted && w.Synced.Present:
		return ActionDelete
	default:
		return ActionNone
	}
}

func RetryDelay(attempts int) time.Duration {
	delay := time.Minute
	for i := 1; i < attempts; i++ {
		delay *= 2
		if delay >= maxRetryDelay {
			return maxRetryDelay
		}
	}
	return delay
}

// Pending returns the host's bookings that need a write for this provider.
func Pending(repo Repository, provider, hostUserUID string, now time.Time) ([]BookingWrite, error) {
	writes, err := repo.ListBookingWrites(provider, hostUserUID, now.Add(-pastBookingWindow), now)
	if err != nil {
		return nil, fmt.Errorf("list %s booking writes: %w", provider, err)
	}
	pending := make([]BookingWrite, 0, len(writes))
	for _, write := range writes {
		if PlanWrite(write) != ActionNone {
			pending = append(pending, write)
		}
	}
	return pending, nil
}

// Apply writes each pending booking to the target and records the outcome.
// One failing booking does not stop the others.
func Apply(ctx context.Context, repo Repository, provider string, target Target, writes []BookingWrite, publicURL string, now time.Time) error {
	var errs []error
	for _, write := range writes {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		action := PlanWrite(write)
		var err error
		switch action {
		case ActionPut:
			err = target.PutEvent(ctx, NewEvent(write, publicURL))
		case ActionDelete:
			err = target.DeleteEvent(ctx, EventID(write.BookingUID))
		default:
			continue
		}

		if err != nil {
			errs = append(errs, err)
			failure := WriteFailure{
				BookingUID:    write.BookingUID,
				Error:         err.Error(),
				NextAttemptAt: now.Add(RetryDelay(write.Synced.Attempts + 1)),
				At:            now,
			}
			if recordErr := repo.RecordWriteFailure(provider, failure); recordErr != nil {
				errs = append(errs, recordErr)
			}
			continue
		}
		success := WriteSuccess{BookingUID: write.BookingUID, Present: action == ActionPut, Start: write.Start, End: write.End, At: now}
		if err := repo.RecordWriteSuccess(provider, success); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// LastErrorText is the message shown to the host for a failed run.
func LastErrorText(err error) string {
	if err == nil {
		return ""
	}
	lines := strings.Split(err.Error(), "\n")
	return lines[len(lines)-1]
}

func NewEvent(write BookingWrite, publicURL string) Event {
	lines := []string{"Booked with GoMeet.", "", "Invitee: " + write.CustomerName + " <" + write.CustomerEmail + ">"}
	if write.CustomerPhone != "" {
		lines = append(lines, "Phone: "+write.CustomerPhone)
	}
	if write.CustomerNotes != "" {
		lines = append(lines, "", "Notes:", write.CustomerNotes)
	}
	if base := strings.TrimRight(strings.TrimSpace(publicURL), "/"); base != "" && write.WorkspaceSlug != "" {
		manageURL := base + "/app/pages/" + url.PathEscape(write.WorkspaceSlug) + "/workspace/bookings/" + url.PathEscape(write.BookingUID)
		lines = append(lines, "", "Manage in GoMeet: "+manageURL)
	}

	return Event{
		ID:          EventID(write.BookingUID),
		BookingUID:  write.BookingUID,
		Summary:     write.EventName + ": " + write.CustomerName,
		Description: strings.Join(lines, "\n"),
		Location:    write.Location,
		Start:       write.Start,
		End:         write.End,
	}
}

// ICS renders the event as a stored calendar object (RFC 5545) for CalDAV.
// It has no METHOD, organizer, or attendees, so no server sends invitations.
func (e Event) ICS(now time.Time) string {
	lines := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//GoMeet//Booking//EN",
		"CALSCALE:GREGORIAN",
		"BEGIN:VEVENT",
		"UID:" + e.ID,
		"DTSTAMP:" + icsTime(now),
		"DTSTART:" + icsTime(e.Start),
		"DTEND:" + icsTime(e.End),
		"SUMMARY:" + icsText(e.Summary),
		"DESCRIPTION:" + icsText(e.Description),
		"STATUS:CONFIRMED",
		"TRANSP:OPAQUE",
	}
	if strings.TrimSpace(e.Location) != "" {
		lines = append(lines, "LOCATION:"+icsText(e.Location))
	}
	lines = append(lines, "END:VEVENT", "END:VCALENDAR")

	var b strings.Builder
	for _, line := range lines {
		b.WriteString(foldLine(line))
		b.WriteString("\r\n")
	}
	return b.String()
}

func icsTime(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

func icsText(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, ";", `\;`)
	value = strings.ReplaceAll(value, ",", `\,`)
	value = strings.ReplaceAll(value, "\r\n", `\n`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	return strings.ReplaceAll(value, "\r", `\n`)
}

func foldLine(line string) string {
	if len(line) <= 75 {
		return line
	}
	var b strings.Builder
	limit := 75
	for len(line) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		b.WriteString(line[:cut])
		b.WriteString("\r\n ")
		line = line[cut:]
		limit = 74
	}
	b.WriteString(line)
	return b.String()
}
