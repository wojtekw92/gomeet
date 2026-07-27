package email

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRenderICalContent(t *testing.T) {
	start := time.Date(2026, 6, 15, 9, 30, 0, 0, time.FixedZone("CEST", 2*60*60))
	event := ICalEvent{
		UID:            "booking-123",
		Method:         ICalMethodRequest,
		Status:         "CONFIRMED",
		OrganizerEmail: "host@example.com",
		Sequence:       3,
		Summary:        "Consultation",
		Description:    "Initial call",
		Location:       "Video call",
		Start:          start,
		End:            start.Add(30 * time.Minute),
		CreatedAt:      time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
		Attendees:      []string{"ada@example.com", "grace@example.com"},
	}

	ics := RenderICal(event)
	if !utf8.ValidString(ics) {
		t.Fatalf("folded iCal is not valid UTF-8: %q", ics)
	}
	unfolded := unfoldICal(ics)

	expected := []string{
		"BEGIN:VCALENDAR\r\n",
		"VERSION:2.0\r\n",
		"METHOD:REQUEST\r\n",
		"BEGIN:VEVENT\r\n",
		"UID:booking-123\r\n",
		"DTSTAMP:20260601T080000Z\r\n",
		"SEQUENCE:3\r\n",
		"DTSTART:20260615T073000Z\r\n",
		"DTEND:20260615T080000Z\r\n",
		"SUMMARY:Consultation\r\n",
		"DESCRIPTION:Initial call\r\n",
		"STATUS:CONFIRMED\r\n",
		"ORGANIZER:mailto:host@example.com\r\n",
		"LOCATION:Video call\r\n",
		"ATTENDEE;CN=\"ada@example.com\";CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:ada@example.com\r\n",
		"ATTENDEE;CN=\"grace@example.com\";CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:grace@example.com\r\n",
		"END:VCALENDAR\r\n",
	}
	for _, want := range expected {
		if !strings.Contains(unfolded, want) {
			t.Fatalf("ical missing %q in:\n%s", want, ics)
		}
	}
}

func TestRenderICalFoldsUTF8ByRFC75Octets(t *testing.T) {
	event := ICalEvent{
		UID:       "booking-123",
		Summary:   strings.Repeat("Zażółć ", 20),
		Start:     time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC),
		End:       time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC),
		CreatedAt: time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
	}

	ics := RenderICal(event)
	if !utf8.ValidString(ics) {
		t.Fatalf("folded iCal is not valid UTF-8: %q", ics)
	}
	if strings.Contains(strings.ReplaceAll(ics, "\r\n", ""), "\n") {
		t.Fatalf("ical contains bare LF: %q", ics)
	}
	for _, line := range strings.Split(strings.TrimSuffix(ics, "\r\n"), "\r\n") {
		if len([]byte(line)) > 75 {
			t.Fatalf("folded line has %d octets: %q", len([]byte(line)), line)
		}
	}
	if !strings.Contains(unfoldICal(ics), "SUMMARY:"+escapeICalText(event.Summary)+"\r\n") {
		t.Fatalf("folding changed UTF-8 content: %s", ics)
	}
}

func TestRenderICalEscapesText(t *testing.T) {
	event := ICalEvent{
		UID:         "booking-123",
		Summary:     "Planning, design; launch",
		Description: "Line one\nLine two \\ done",
		Start:       time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC),
		End:         time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC),
		CreatedAt:   time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
	}

	ics := RenderICal(event)

	if !strings.Contains(ics, `SUMMARY:Planning\, design\; launch`) {
		t.Fatalf("summary was not escaped: %s", ics)
	}
	if !strings.Contains(ics, `DESCRIPTION:Line one\nLine two \\ done`) {
		t.Fatalf("description was not escaped: %s", ics)
	}
}

func TestRenderICalCancellation(t *testing.T) {
	event := ICalEvent{
		UID:       "booking-123",
		Method:    ICalMethodCancel,
		Status:    "CANCELLED",
		Summary:   "Consultation",
		Start:     time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC),
		End:       time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC),
		CreatedAt: time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
	}

	ics := RenderICal(event)

	if !strings.Contains(ics, "METHOD:CANCEL\r\n") {
		t.Fatalf("ical missing cancel method: %s", ics)
	}
	if !strings.Contains(ics, "STATUS:CANCELLED\r\n") {
		t.Fatalf("ical missing cancelled status: %s", ics)
	}
}

func unfoldICal(value string) string {
	return strings.ReplaceAll(value, "\r\n ", "")
}
