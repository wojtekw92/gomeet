package email

import (
	"strings"
	"testing"
	"time"
)

func TestRenderICalContent(t *testing.T) {
	start := time.Date(2026, 6, 15, 9, 30, 0, 0, time.FixedZone("CEST", 2*60*60))
	event := ICalEvent{
		UID:         "booking-123",
		Method:      ICalMethodRequest,
		Status:      "CONFIRMED",
		Summary:     "Consultation",
		Description: "Initial call",
		Location:    "Video call",
		Start:       start,
		End:         start.Add(30 * time.Minute),
		CreatedAt:   time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
		Attendees:   []string{"ada@example.com", "grace@example.com"},
	}

	ics := RenderICal(event)

	expected := []string{
		"BEGIN:VCALENDAR\r\n",
		"VERSION:2.0\r\n",
		"METHOD:REQUEST\r\n",
		"BEGIN:VEVENT\r\n",
		"UID:booking-123\r\n",
		"DTSTAMP:20260601T080000Z\r\n",
		"DTSTART:20260615T073000Z\r\n",
		"DTEND:20260615T080000Z\r\n",
		"SUMMARY:Consultation\r\n",
		"DESCRIPTION:Initial call\r\n",
		"LOCATION:Video call\r\n",
		"ATTENDEE;CN=ada@example.com:mailto:ada@example.com\r\n",
		"ATTENDEE;CN=grace@example.com:mailto:grace@example.com\r\n",
		"END:VCALENDAR\r\n",
	}
	for _, want := range expected {
		if !strings.Contains(ics, want) {
			t.Fatalf("ical missing %q in:\n%s", want, ics)
		}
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
