package calendar

import (
	"context"
	"testing"
	"time"
)

func TestSyncServiceFetchesAndParsesSources(t *testing.T) {
	client := fakeClient{calendars: map[string][]byte{
		"work": []byte("BEGIN:VCALENDAR\n" +
			"BEGIN:VEVENT\n" +
			"UID:work-1\n" +
			"SUMMARY:Work meeting\n" +
			"DTSTART:20260615T100000Z\n" +
			"DTEND:20260615T110000Z\n" +
			"END:VEVENT\n" +
			"END:VCALENDAR\n"),
		"personal": []byte("BEGIN:VCALENDAR\n" +
			"BEGIN:VEVENT\n" +
			"UID:personal-1\n" +
			"SUMMARY:Personal appointment\n" +
			"DTSTART:20260615T080000Z\n" +
			"DTEND:20260615T083000Z\n" +
			"END:VEVENT\n" +
			"END:VCALENDAR\n"),
	}}
	service := NewSyncService(client)

	result, err := service.Sync(context.Background(), SyncRequest{
		Sources: []Source{{UID: "work"}, {UID: "personal"}},
		From:    time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:   time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Sync returned error: %v", err)
	}

	if len(result.Busy) != 2 {
		t.Fatalf("got %d busy windows, want 2: %#v", len(result.Busy), result.Busy)
	}
	if result.Busy[0].SourceUID != "personal" || result.Busy[0].EventUID != "personal-1" {
		t.Fatalf("first busy window = %#v", result.Busy[0])
	}
	if result.Busy[1].SourceUID != "work" || result.Busy[1].EventUID != "work-1" {
		t.Fatalf("second busy window = %#v", result.Busy[1])
	}
}

func TestSyncServiceKeepsOverlappingBusyWindows(t *testing.T) {
	client := fakeClient{calendars: map[string][]byte{
		"work": []byte("BEGIN:VCALENDAR\n" +
			"BEGIN:VEVENT\n" +
			"UID:later\n" +
			"DTSTART:20260615T093000Z\n" +
			"DTEND:20260615T103000Z\n" +
			"END:VEVENT\n" +
			"BEGIN:VEVENT\n" +
			"UID:earlier\n" +
			"DTSTART:20260615T090000Z\n" +
			"DTEND:20260615T100000Z\n" +
			"END:VEVENT\n" +
			"END:VCALENDAR\n"),
	}}
	service := NewSyncService(client)

	result, err := service.Sync(context.Background(), SyncRequest{
		Sources: []Source{{UID: "work"}},
		From:    time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:   time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Sync returned error: %v", err)
	}
	if len(result.Busy) != 2 {
		t.Fatalf("got %d busy windows, want 2: %#v", len(result.Busy), result.Busy)
	}
	if result.Busy[0].EventUID != "earlier" || result.Busy[1].EventUID != "later" {
		t.Fatalf("busy windows = %#v", result.Busy)
	}
}

type fakeClient struct {
	calendars map[string][]byte
}

func (c fakeClient) FetchCalendar(_ context.Context, source Source) ([]byte, error) {
	return c.calendars[source.UID], nil
}

func TestSyncServiceSkipsEventsWrittenByGoMeet(t *testing.T) {
	client := fakeClient{calendars: map[string][]byte{
		"google": []byte("BEGIN:VCALENDAR\n" +
			"BEGIN:VEVENT\n" +
			"UID:gomeet0123456789abcdef0123456789abcdef@google.com\n" +
			"DTSTART:20260615T090000Z\n" +
			"DTEND:20260615T093000Z\n" +
			"END:VEVENT\n" +
			"BEGIN:VEVENT\n" +
			"UID:real-meeting@google.com\n" +
			"DTSTART:20260615T100000Z\n" +
			"DTEND:20260615T110000Z\n" +
			"END:VEVENT\n" +
			"END:VCALENDAR\n"),
	}}
	service := NewSyncService(client)

	result, err := service.Sync(context.Background(), SyncRequest{
		Sources: []Source{{UID: "google"}},
		From:    time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:   time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Sync returned error: %v", err)
	}

	if len(result.Busy) != 1 || result.Busy[0].EventUID != "real-meeting@google.com" {
		t.Fatalf("busy = %#v, want only the real meeting", result.Busy)
	}
}
