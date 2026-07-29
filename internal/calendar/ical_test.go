package calendar

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseICalVEVENTBusyWindows(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:in-range\n" +
		"SUMMARY:Planning\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T100000Z\n" +
		"END:VEVENT\n" +
		"BEGIN:VEVENT\n" +
		"UID:cancelled\n" +
		"SUMMARY:Cancelled\n" +
		"STATUS:CANCELLED\n" +
		"DTSTART:20260615T110000Z\n" +
		"DTEND:20260615T120000Z\n" +
		"END:VEVENT\n" +
		"BEGIN:VEVENT\n" +
		"UID:outside\n" +
		"SUMMARY:Outside\n" +
		"DTSTART:20260620T090000Z\n" +
		"DTEND:20260620T100000Z\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	if len(result.Busy) != 1 {
		t.Fatalf("got %d busy windows, want 1: %#v", len(result.Busy), result.Busy)
	}
	busy := result.Busy[0]
	if busy.SourceUID != "work" || busy.EventUID != "in-range" || busy.Summary != "Planning" {
		t.Fatalf("busy metadata = %#v", busy)
	}
	if got := busy.Start.Format(time.RFC3339); got != "2026-06-15T09:00:00Z" {
		t.Fatalf("start = %s", got)
	}
	if got := busy.End.Format(time.RFC3339); got != "2026-06-15T10:00:00Z" {
		t.Fatalf("end = %s", got)
	}
}

func TestParseICalVEVENTWithTimezone(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:warsaw\n" +
		"SUMMARY:Local time\n" +
		"DTSTART;TZID=Europe/Warsaw:20260615T090000\n" +
		"DTEND;TZID=Europe/Warsaw:20260615T100000\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 6, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 15, 9, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	if len(result.Busy) != 1 {
		t.Fatalf("got %d busy windows, want 1: %#v", len(result.Busy), result.Busy)
	}
	if got := result.Busy[0].Start.Format(time.RFC3339); got != "2026-06-15T09:00:00+02:00" {
		t.Fatalf("start = %s", got)
	}
}

func TestParseICalFoldedLines(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:folded\n" +
		"SUMMARY:Planning\n" +
		" notes\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T100000Z\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}
	if len(result.Busy) != 1 || result.Busy[0].Summary != "Planningnotes" {
		t.Fatalf("busy windows = %#v", result.Busy)
	}
}

func TestParseICalAllDayEvent(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:all-day\n" +
		"SUMMARY:Conference\n" +
		"DTSTART;VALUE=DATE:20260615\n" +
		"DTEND;VALUE=DATE:20260616\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 12, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 15, 13, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}
	if len(result.Busy) != 1 {
		t.Fatalf("got %d busy windows, want 1: %#v", len(result.Busy), result.Busy)
	}
	if got := result.Busy[0].Start.Format(time.RFC3339); got != "2026-06-15T00:00:00Z" {
		t.Fatalf("start = %s", got)
	}
	if got := result.Busy[0].End.Format(time.RFC3339); got != "2026-06-16T00:00:00Z" {
		t.Fatalf("end = %s", got)
	}
}

func TestParseICalDurationEvent(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:duration\n" +
		"SUMMARY:Focus\n" +
		"DTSTART:20260615T090000Z\n" +
		"DURATION:PT1H30M\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}
	if len(result.Busy) != 1 {
		t.Fatalf("got %d busy windows, want 1: %#v", len(result.Busy), result.Busy)
	}
	if got := result.Busy[0].End.Format(time.RFC3339); got != "2026-06-15T10:30:00Z" {
		t.Fatalf("end = %s", got)
	}
}

func TestParseICalEmptyCalendar(t *testing.T) {
	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Data:   []byte("BEGIN:VCALENDAR\nEND:VCALENDAR\n"),
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}
	if len(result.Busy) != 0 {
		t.Fatalf("busy windows = %#v, want none", result.Busy)
	}
}

func TestParseICalKeepsOverlappingEvents(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:first\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T100000Z\n" +
		"END:VEVENT\n" +
		"BEGIN:VEVENT\n" +
		"UID:second\n" +
		"DTSTART:20260615T093000Z\n" +
		"DTEND:20260615T103000Z\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}
	if len(result.Busy) != 2 || result.Busy[0].EventUID != "first" || result.Busy[1].EventUID != "second" {
		t.Fatalf("busy windows = %#v", result.Busy)
	}
}

func TestParseICalDailyRecurrenceWithinRange(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:daily\n" +
		"SUMMARY:Standup\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T093000Z\n" +
		"RRULE:FREQ=DAILY;COUNT=5\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 18, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{"2026-06-16T09:00:00Z", "2026-06-17T09:00:00Z"})
}

func TestParseICalWeeklyRecurrenceUntilWithinRange(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:weekly\n" +
		"SUMMARY:Review\n" +
		"DTSTART:20260601T140000Z\n" +
		"DTEND:20260601T150000Z\n" +
		"RRULE:FREQ=WEEKLY;UNTIL=20260622T140000Z\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 8, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 30, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{"2026-06-08T14:00:00Z", "2026-06-15T14:00:00Z", "2026-06-22T14:00:00Z"})
}

func TestParseICalMonthlyRecurrenceWithinRange(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:monthly\n" +
		"SUMMARY:Billing\n" +
		"DTSTART:20260610T100000Z\n" +
		"DTEND:20260610T110000Z\n" +
		"RRULE:FREQ=MONTHLY;COUNT=4\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{"2026-07-10T10:00:00Z", "2026-08-10T10:00:00Z"})
}

func TestParseICalMonthlyRecurrenceClampsMonthEnd(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:month-end\n" +
		"SUMMARY:Month end\n" +
		"DTSTART:20260131T100000Z\n" +
		"DTEND:20260131T110000Z\n" +
		"RRULE:FREQ=MONTHLY;COUNT=4\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{
		"2026-01-31T10:00:00Z",
		"2026-02-28T10:00:00Z",
		"2026-03-31T10:00:00Z",
		"2026-04-30T10:00:00Z",
	})
}

func TestParseICalDailyRecurrenceWithInterval(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:google-every-other-day\n" +
		"SUMMARY:Google focus block\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T093000Z\n" +
		"RRULE:FREQ=DAILY;INTERVAL=2;COUNT=4\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "google"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 23, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{
		"2026-06-15T09:00:00Z",
		"2026-06-17T09:00:00Z",
		"2026-06-19T09:00:00Z",
		"2026-06-21T09:00:00Z",
	})
}

func TestParseICalWeeklyRecurrenceWithByDayAndInterval(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:google-team-sync\n" +
		"SUMMARY:Google team sync\n" +
		"DTSTART;TZID=Europe/Warsaw:20260601T100000\n" +
		"DTEND;TZID=Europe/Warsaw:20260601T103000\n" +
		"RRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE;COUNT=4;WKST=MO\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "google"},
		From:   time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 30, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{
		"2026-06-01T10:00:00+02:00",
		"2026-06-03T10:00:00+02:00",
		"2026-06-15T10:00:00+02:00",
		"2026-06-17T10:00:00+02:00",
	})
	if result.Busy[0].SourceUID != "google" {
		t.Fatalf("SourceUID = %q, want google", result.Busy[0].SourceUID)
	}
}

func TestParseICalRepeatedExdateExcludesOccurrences(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:apple-standup\n" +
		"SUMMARY:Apple standup\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T093000Z\n" +
		"RRULE:FREQ=DAILY;COUNT=5\n" +
		"EXDATE:20260616T090000Z\n" +
		"EXDATE:20260618T090000Z\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "apple"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 21, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{"2026-06-15T09:00:00Z", "2026-06-17T09:00:00Z", "2026-06-19T09:00:00Z"})
}

func TestParseICalRDateAddsOccurrences(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:outlook-town-hall\n" +
		"SUMMARY:Outlook town hall\n" +
		"DTSTART:20260615T150000Z\n" +
		"DTEND:20260615T160000Z\n" +
		"RDATE:20260622T150000Z,20260629T150000Z\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "outlook"},
		From:   time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{"2026-06-15T15:00:00Z", "2026-06-22T15:00:00Z", "2026-06-29T15:00:00Z"})
}

func TestParseICalAllDayRecurringEvent(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:all-day-recurring\n" +
		"SUMMARY:Company holidays\n" +
		"DTSTART;VALUE=DATE:20260615\n" +
		"DTEND;VALUE=DATE:20260616\n" +
		"RRULE:FREQ=DAILY;COUNT=2\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 17, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{"2026-06-15T00:00:00Z", "2026-06-16T00:00:00Z"})
	if got := result.Busy[1].End.Format(time.RFC3339); got != "2026-06-17T00:00:00Z" {
		t.Fatalf("second end = %s", got)
	}
}

func TestParseICalTimezoneRecurrenceKeepsWallClockAcrossDST(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:dst-weekly\n" +
		"SUMMARY:Weekly DST meeting\n" +
		"DTSTART;TZID=Europe/Warsaw:20260323T090000\n" +
		"DTEND;TZID=Europe/Warsaw:20260323T100000\n" +
		"RRULE:FREQ=WEEKLY;COUNT=3\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	result, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.April, 7, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("ParseICal returned error: %v", err)
	}

	assertBusyStarts(t, result.Busy, []string{
		"2026-03-23T09:00:00+01:00",
		"2026-03-30T09:00:00+02:00",
		"2026-04-06T09:00:00+02:00",
	})
}

func TestParseICalRejectsUnsupportedByDayOrdinal(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:unsupported-byday\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T100000Z\n" +
		"RRULE:FREQ=MONTHLY;BYDAY=1MO;COUNT=2\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	_, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.August, 1, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported BYDAY value") {
		t.Fatalf("error = %v, want unsupported BYDAY value", err)
	}
}

func TestParseICalRejectsUnsupportedRecurrenceFrequency(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:hourly\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T100000Z\n" +
		"RRULE:FREQ=HOURLY;COUNT=2\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	_, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported FREQ") {
		t.Fatalf("error = %v, want unsupported FREQ", err)
	}
}

func TestParseICalRejectsMalformedRecurrence(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:malformed\n" +
		"DTSTART:20260615T090000Z\n" +
		"DTEND:20260615T100000Z\n" +
		"RRULE:FREQ=DAILY;COUNT=not-a-number\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	_, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err == nil || !strings.Contains(err.Error(), "invalid COUNT") {
		t.Fatalf("error = %v, want invalid COUNT", err)
	}
}

func TestParseICalCapsLargeRecurrenceExpansion(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:malicious\n" +
		"DTSTART:20000101T090000Z\n" +
		"DTEND:20000101T100000Z\n" +
		"RRULE:FREQ=DAILY\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n")

	_, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2050, time.January, 1, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2050, time.January, 2, 0, 0, 0, 0, time.UTC),
		Data:   data,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeded 10000 occurrences") || !strings.Contains(err.Error(), "malicious") {
		t.Fatalf("error = %v, want recurrence cap error", err)
	}
}

func TestParseICalLimitsVEVENTCount(t *testing.T) {
	tests := []struct {
		name       string
		eventCount int
		wantError  string
	}{
		{name: "accepts maximum", eventCount: maxICalEvents},
		{name: "rejects over maximum", eventCount: maxICalEvents + 1, wantError: "VEVENT limit of 5000"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var data strings.Builder
			data.WriteString("BEGIN:VCALENDAR\n")
			for i := 0; i < test.eventCount; i++ {
				data.WriteString("BEGIN:VEVENT\n")
				data.WriteString("UID:event-" + strconv.Itoa(i) + "\n")
				data.WriteString("DTSTART:20260615T090000Z\n")
				data.WriteString("DTEND:20260615T100000Z\n")
				data.WriteString("END:VEVENT\n")
			}
			data.WriteString("END:VCALENDAR\n")

			result, err := ParseICal(ParseRequest{
				Source: Source{UID: "work"},
				From:   time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC),
				Until:  time.Date(2026, time.June, 16, 0, 0, 0, 0, time.UTC),
				Data:   []byte(data.String()),
			})
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("error = %v, want %q", err, test.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseICal returned error: %v", err)
			}
			if len(result.Busy) != maxICalEvents {
				t.Fatalf("got %d busy windows, want %d", len(result.Busy), maxICalEvents)
			}
		})
	}
}

func TestParseICalLimitsAggregateBusyWindows(t *testing.T) {
	const occurrencesPerEvent = 7000

	var data strings.Builder
	data.WriteString("BEGIN:VCALENDAR\n")
	for i := 0; i < 3; i++ {
		data.WriteString("BEGIN:VEVENT\n")
		data.WriteString("UID:recurring-" + strconv.Itoa(i) + "\n")
		data.WriteString("DTSTART:20260101T090000Z\n")
		data.WriteString("DTEND:20260101T100000Z\n")
		data.WriteString("RRULE:FREQ=DAILY;COUNT=" + strconv.Itoa(occurrencesPerEvent) + "\n")
		data.WriteString("END:VEVENT\n")
	}
	data.WriteString("END:VCALENDAR\n")

	_, err := ParseICal(ParseRequest{
		Source: Source{UID: "work"},
		From:   time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		Until:  time.Date(2046, time.January, 1, 0, 0, 0, 0, time.UTC),
		Data:   []byte(data.String()),
	})
	if err == nil || !strings.Contains(err.Error(), "aggregate busy window limit of 20000") || !strings.Contains(err.Error(), "recurring-2") {
		t.Fatalf("error = %v, want contextual aggregate busy window limit error", err)
	}
	if strings.Contains(err.Error(), "recurrence expansion exceeded") {
		t.Fatalf("error = %v, aggregate limit should apply before the per-event recurrence cap", err)
	}
}

func assertBusyStarts(t *testing.T, busy []BusyWindow, want []string) {
	t.Helper()
	if len(busy) != len(want) {
		t.Fatalf("got %d busy windows, want %d: %#v", len(busy), len(want), busy)
	}
	for i := range want {
		if got := busy[i].Start.Format(time.RFC3339); got != want[i] {
			t.Fatalf("busy[%d].Start = %s, want %s", i, got, want[i])
		}
	}
}
