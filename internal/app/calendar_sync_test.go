package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gomeet/internal/booking"
	"gomeet/internal/calendar"
)

func TestCalendarSyncHorizonMatchesBookingHorizon(t *testing.T) {
	if calendarSyncHorizon != booking.MaxBookingHorizon+24*time.Hour {
		t.Fatalf("calendarSyncHorizon = %v, want booking horizon plus safety margin", calendarSyncHorizon)
	}
}

func TestSyncEnabledCalendarsContinuesAfterSourceFailure(t *testing.T) {
	now := time.Date(2026, time.July, 27, 9, 0, 0, 0, time.UTC)
	repo := &calendarSyncTestRepository{sources: []calendar.Source{
		{UID: "good", HostUserUID: "alice", Name: "good", URL: "https://example.com/good.ics", Enabled: true},
		{UID: "bad", HostUserUID: "bob", Name: "bad", URL: "https://example.com/bad.ics", Enabled: true},
	}}
	client := calendarSyncTestClient{data: map[string][]byte{
		"good": []byte("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:busy\nDTSTART:20260728T090000Z\nDTEND:20260728T100000Z\nEND:VEVENT\nEND:VCALENDAR\n"),
	}, errs: map[string]error{"bad": errors.New("feed unavailable")}}

	processed, err := SyncEnabledCalendars(context.Background(), repo, client, now)

	if processed != 2 {
		t.Fatalf("processed = %d, want 2", processed)
	}
	if err == nil || !strings.Contains(err.Error(), "feed unavailable") {
		t.Fatalf("error = %v, want source failure", err)
	}
	if len(repo.replaced["good"]) != 1 {
		t.Fatalf("good busy windows = %#v, want one", repo.replaced["good"])
	}
	if failure := repo.failures["bad"]; failure.LastSyncAt != now || !strings.Contains(failure.LastSyncResult, "feed unavailable") {
		t.Fatalf("bad failure = %#v, want recorded failure at %v", failure, now)
	}
}

func TestStartCalendarSyncRunsImmediatelyAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	repo := &calendarSyncTestRepository{listed: make(chan struct{}, 2)}
	done := StartCalendarSync(ctx, repo, calendarSyncTestClient{}, time.Hour, nil)

	select {
	case <-repo.listed:
	case <-time.After(time.Second):
		t.Fatalf("calendar sync worker did not run immediately")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("calendar sync worker did not stop")
	}
}

func TestStartCalendarSyncCancellationPreservesFailureStateAndStopsIteration(t *testing.T) {
	previousFailureAt := time.Date(2026, time.July, 26, 9, 0, 0, 0, time.UTC)
	first := calendar.Source{
		UID:            "first",
		HostUserUID:    "alice",
		Name:           "first",
		URL:            "https://example.com/first.ics",
		Enabled:        true,
		LastSyncAt:     previousFailureAt,
		LastSyncResult: "previous failure",
	}
	repo := &calendarSyncTestRepository{
		sources: []calendar.Source{
			first,
			{UID: "second", HostUserUID: "alice", Name: "second", URL: "https://example.com/second.ics", Enabled: true},
		},
		failures: map[string]calendar.Source{"first": first},
	}
	client := &cancelAwareCalendarSyncClient{started: make(chan string, 2)}
	ctx, cancel := context.WithCancel(context.Background())
	done := StartCalendarSync(ctx, repo, client, time.Hour, nil)

	select {
	case uid := <-client.started:
		if uid != "first" {
			t.Fatalf("first fetched source = %q, want first", uid)
		}
	case <-time.After(time.Second):
		t.Fatalf("calendar fetch did not start")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("calendar sync worker did not stop after fetch cancellation")
	}
	if failure := repo.failures["first"]; failure.LastSyncAt != previousFailureAt || failure.LastSyncResult != "previous failure" {
		t.Fatalf("first failure = %#v, want previous failure preserved", failure)
	}
	if _, ok := repo.failures["second"]; ok {
		t.Fatalf("second source was recorded as failed after cancellation")
	}
	if len(client.fetched) != 1 || client.fetched[0] != "first" {
		t.Fatalf("fetched sources = %v, want only first", client.fetched)
	}
}

type calendarSyncTestRepository struct {
	mu       sync.Mutex
	sources  []calendar.Source
	replaced map[string][]calendar.BusyWindow
	failures map[string]calendar.Source
	listed   chan struct{}
}

func (r *calendarSyncTestRepository) ListEnabledCalendarSources() ([]calendar.Source, error) {
	if r.listed != nil {
		r.listed <- struct{}{}
	}
	return r.sources, nil
}

func (r *calendarSyncTestRepository) ReplaceCalendarBusyWindows(source calendar.Source, busy []calendar.BusyWindow) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.replaced == nil {
		r.replaced = make(map[string][]calendar.BusyWindow)
	}
	r.replaced[source.UID] = busy
	return nil
}

func (r *calendarSyncTestRepository) SaveCalendarSyncResult(source calendar.Source) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failures == nil {
		r.failures = make(map[string]calendar.Source)
	}
	r.failures[source.UID] = source
	return nil
}

type calendarSyncTestClient struct {
	data map[string][]byte
	errs map[string]error
}

func (c calendarSyncTestClient) FetchCalendar(_ context.Context, source calendar.Source) ([]byte, error) {
	if err := c.errs[source.UID]; err != nil {
		return nil, err
	}
	return c.data[source.UID], nil
}

type cancelAwareCalendarSyncClient struct {
	started chan string
	fetched []string
}

func (c *cancelAwareCalendarSyncClient) FetchCalendar(ctx context.Context, source calendar.Source) ([]byte, error) {
	c.fetched = append(c.fetched, source.UID)
	c.started <- source.UID
	<-ctx.Done()
	return nil, ctx.Err()
}
