package calendarwrite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)

func TestEventIDIsStableAndUsesGoogleAlphabet(t *testing.T) {
	id := EventID("booking-1")

	if id != EventID("booking-1") {
		t.Fatalf("event id must be stable")
	}
	if id == EventID("booking-2") {
		t.Fatalf("different bookings must get different ids")
	}
	if !IsGoMeetEventUID(id+"@google.com") || !IsGoMeetEventUID(id) {
		t.Fatalf("IsGoMeetEventUID(%q) = false", id)
	}
	if IsGoMeetEventUID("gomeet-weekly-sync@example.com") {
		t.Fatalf("unrelated uid starting with gomeet must not match")
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'v') {
			t.Fatalf("event id %q has %q outside base32hex", id, r)
		}
	}
}

func TestPlanWrite(t *testing.T) {
	start := testNow.Add(24 * time.Hour)
	end := start.Add(30 * time.Minute)
	tests := []struct {
		name  string
		write BookingWrite
		want  Action
	}{
		{"new confirmed booking", BookingWrite{Status: "confirmed", Start: start, End: end}, ActionPut},
		{"already written", BookingWrite{Status: "confirmed", Start: start, End: end, Synced: Synced{Present: true, Start: start, End: end}}, ActionNone},
		{"rescheduled", BookingWrite{Status: "confirmed", Start: start.Add(time.Hour), End: end.Add(time.Hour), Synced: Synced{Present: true, Start: start, End: end}}, ActionPut},
		{"cancelled after write", BookingWrite{Status: "cancelled", Start: start, End: end, Synced: Synced{Present: true, Start: start, End: end}}, ActionDelete},
		{"cancelled before write", BookingWrite{Status: "cancelled", Start: start, End: end}, ActionNone},
		{"pending paid hold", BookingWrite{Status: "pending", Start: start, End: end}, ActionNone},
		{"expired hold after write", BookingWrite{Status: "expired", Start: start, End: end, Synced: Synced{Present: true, Start: start, End: end}}, ActionDelete},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PlanWrite(tt.write); got != tt.want {
				t.Fatalf("PlanWrite() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRetryDelayIsCappedAtOneHour(t *testing.T) {
	if got := RetryDelay(1); got != time.Minute {
		t.Fatalf("RetryDelay(1) = %v", got)
	}
	if got := RetryDelay(3); got != 4*time.Minute {
		t.Fatalf("RetryDelay(3) = %v", got)
	}
	if got := RetryDelay(30); got != time.Hour {
		t.Fatalf("RetryDelay(30) = %v", got)
	}
}

func TestNewEventDescribesInviteeWithoutAttendees(t *testing.T) {
	write := confirmedWrite()
	write.CustomerPhone = "+48 600 000 000"
	write.CustomerNotes = "Pricing question"
	write.WorkspaceSlug = "sales"

	event := NewEvent(write, "https://meet.example.com/")

	if event.ID != EventID("booking-1") || event.Summary != "Intro call: Ada Lovelace" {
		t.Fatalf("event = %+v", event)
	}
	for _, want := range []string{"ada@example.com", "+48 600 000 000", "Pricing question", "https://meet.example.com/app/pages/sales/workspace/bookings/booking-1"} {
		if !strings.Contains(event.Description, want) {
			t.Fatalf("description missing %q: %s", want, event.Description)
		}
	}
}

func TestEventICSIsAPlainEventWithEscapedText(t *testing.T) {
	event := NewEvent(confirmedWrite(), "")
	event.Location = "Room 1, floor 2; door B"

	ics := event.ICS(testNow)

	for _, want := range []string{
		"BEGIN:VCALENDAR\r\n",
		"UID:" + EventID("booking-1") + "\r\n",
		"DTSTART:20261006T100000Z\r\n",
		"DTEND:20261006T103000Z\r\n",
		`LOCATION:Room 1\, floor 2\; door B` + "\r\n",
		"END:VCALENDAR\r\n",
	} {
		if !strings.Contains(ics, want) {
			t.Fatalf("ics missing %q:\n%s", want, ics)
		}
	}
	if strings.Contains(ics, "METHOD:") || strings.Contains(ics, "ATTENDEE") {
		t.Fatalf("stored calendar objects must not carry scheduling data:\n%s", ics)
	}
}

func TestApplyRecordsSuccessAndFailurePerBooking(t *testing.T) {
	ok := confirmedWrite()
	failing := confirmedWrite()
	failing.BookingUID = "booking-2"
	failing.Synced.Attempts = 2
	cancelled := confirmedWrite()
	cancelled.BookingUID = "booking-3"
	cancelled.Status = "cancelled"
	cancelled.Synced.Present = true
	repo := &fakeRepo{}
	target := &fakeTarget{failIDs: map[string]bool{EventID("booking-2"): true}}

	err := Apply(context.Background(), repo, "caldav", target, []BookingWrite{ok, failing, cancelled}, "", testNow)

	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want failure from booking-2", err)
	}
	if strings.Join(target.calls, ",") != "put:"+EventID("booking-1")+",put:"+EventID("booking-2")+",delete:"+EventID("booking-3") {
		t.Fatalf("calls = %v", target.calls)
	}
	if len(repo.successes) != 2 || !repo.successes[0].Present || repo.successes[1].Present {
		t.Fatalf("successes = %+v", repo.successes)
	}
	if len(repo.failures) != 1 || !repo.failures[0].NextAttemptAt.Equal(testNow.Add(4*time.Minute)) {
		t.Fatalf("failures = %+v", repo.failures)
	}
	if repo.provider != "caldav" {
		t.Fatalf("provider = %q", repo.provider)
	}
}

func TestPendingSkipsBookingsWithNothingToDo(t *testing.T) {
	done := confirmedWrite()
	done.Synced = Synced{Present: true, Start: done.Start, End: done.End}
	repo := &fakeRepo{writes: []BookingWrite{done, confirmedWrite()}}

	pending, err := Pending(repo, "google", "host-1", testNow)

	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %+v err %v", pending, err)
	}
}

func confirmedWrite() BookingWrite {
	start := testNow.Add(24 * time.Hour)
	return BookingWrite{
		BookingUID:    "booking-1",
		HostUserUID:   "host-1",
		Status:        "confirmed",
		EventName:     "Intro call",
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
	}
}

type fakeTarget struct {
	calls   []string
	failIDs map[string]bool
}

func (t *fakeTarget) PutEvent(ctx context.Context, event Event) error {
	t.calls = append(t.calls, "put:"+event.ID)
	if t.failIDs[event.ID] {
		return errors.New("boom")
	}
	return nil
}

func (t *fakeTarget) DeleteEvent(ctx context.Context, eventID string) error {
	t.calls = append(t.calls, "delete:"+eventID)
	return nil
}

type fakeRepo struct {
	provider  string
	writes    []BookingWrite
	successes []WriteSuccess
	failures  []WriteFailure
}

func (r *fakeRepo) ListBookingWrites(provider, hostUserUID string, endsAfter, now time.Time) ([]BookingWrite, error) {
	r.provider = provider
	return r.writes, nil
}

func (r *fakeRepo) RecordWriteSuccess(provider string, success WriteSuccess) error {
	r.provider = provider
	r.successes = append(r.successes, success)
	return nil
}

func (r *fakeRepo) RecordWriteFailure(provider string, failure WriteFailure) error {
	r.provider = provider
	r.failures = append(r.failures, failure)
	return nil
}
