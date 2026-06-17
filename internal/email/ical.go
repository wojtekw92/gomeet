package email

import (
	"strings"
	"time"
)

const (
	ICalMethodRequest = "REQUEST"
	ICalMethodCancel  = "CANCEL"
)

type ICalEvent struct {
	UID         string
	Method      string
	Status      string
	Summary     string
	Description string
	Location    string
	Start       time.Time
	End         time.Time
	CreatedAt   time.Time
	Attendees   []string
}

func NewICalEvent(data BookingEmailData, method string) ICalEvent {
	status := "CONFIRMED"
	if method == ICalMethodCancel {
		status = "CANCELLED"
	}

	return ICalEvent{
		UID:         data.BookingUID,
		Method:      method,
		Status:      status,
		Summary:     data.EventName,
		Description: "GoMeet booking for " + data.EventName,
		Location:    data.Location,
		Start:       data.Start,
		End:         data.End,
		CreatedAt:   time.Now().UTC(),
		Attendees:   attendeeEmails(data),
	}
}

func RenderICal(event ICalEvent) string {
	createdAt := event.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	method := event.Method
	if method == "" {
		method = ICalMethodRequest
	}
	status := event.Status
	if status == "" {
		status = "CONFIRMED"
	}

	lines := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//GoMeet//Booking//EN",
		"CALSCALE:GREGORIAN",
		"METHOD:" + method,
		"BEGIN:VEVENT",
		"UID:" + escapeICalText(event.UID),
		"DTSTAMP:" + formatICalTime(createdAt),
		"DTSTART:" + formatICalTime(event.Start),
		"DTEND:" + formatICalTime(event.End),
		"SUMMARY:" + escapeICalText(event.Summary),
		"DESCRIPTION:" + escapeICalText(event.Description),
		"STATUS:" + status,
	}
	if strings.TrimSpace(event.Location) != "" {
		lines = append(lines, "LOCATION:"+escapeICalText(event.Location))
	}
	for _, attendee := range event.Attendees {
		attendee = strings.TrimSpace(attendee)
		if attendee != "" {
			lines = append(lines, "ATTENDEE;CN="+escapeICalParam(attendee)+":mailto:"+attendee)
		}
	}
	lines = append(lines, "END:VEVENT", "END:VCALENDAR")

	for i, line := range lines {
		lines[i] = foldICalLine(line)
	}

	return strings.Join(lines, "\r\n") + "\r\n"
}

func attendeeEmails(data BookingEmailData) []string {
	if len(data.AttendeeEmails) > 0 {
		return append([]string{}, data.AttendeeEmails...)
	}
	return []string{data.CustomerEmail}
}

func formatICalTime(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

func escapeICalText(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, ";", `\;`)
	value = strings.ReplaceAll(value, ",", `\,`)
	value = strings.ReplaceAll(value, "\r\n", `\n`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	value = strings.ReplaceAll(value, "\r", `\n`)
	return value
}

func escapeICalParam(value string) string {
	return strings.ReplaceAll(value, `"`, `'`)
}

func foldICalLine(line string) string {
	if len(line) <= 75 {
		return line
	}

	var b strings.Builder
	for len(line) > 75 {
		b.WriteString(line[:75])
		b.WriteString("\r\n ")
		line = line[75:]
	}
	b.WriteString(line)
	return b.String()
}
