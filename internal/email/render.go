package email

import (
	"fmt"
	"strings"
	"time"
)

type BookingEmailData struct {
	BookingUID     string
	OrganizerEmail string
	Sequence       int
	DTStamp        time.Time
	EventName      string
	CustomerName   string
	CustomerEmail  string
	RecipientEmail string
	AttendeeEmails []string
	Start          time.Time
	End            time.Time
	Location       string
	ManageURL      string
	DeclineURL     string
	PaymentStatus  string
	PaymentExpiry  time.Time
	PaymentDetails string
}

type HostBookingEmailData struct {
	BookingUID          string
	EventName           string
	HostEmail           string
	CustomerName        string
	CustomerEmail       string
	Start               time.Time
	End                 time.Time
	Location            string
	Status              string
	PaymentDeadline     time.Time
	PaymentReference    string
	PaymentInstructions string
	WorkspaceURL        string
	// Invite is an optional iCalendar invite for the host's own calendar.
	Invite       string
	InviteMethod string
}

func RenderBookingConfirmation(data BookingEmailData) (Message, error) {
	if err := data.validateInvitation(); err != nil {
		return Message{}, err
	}

	ical := NewICalEvent(data, ICalMethodRequest)
	calendar := RenderICal(ical)
	subject := fmt.Sprintf("Booking confirmed: %s", data.EventName)
	text := renderBookingBody(data, "confirmed")

	return Message{
		To:       []string{data.recipient()},
		Subject:  subject,
		TextBody: text,
		Attachments: []Attachment{{
			Filename:    "booking.ics",
			ContentType: "text/calendar; charset=utf-8; method=REQUEST",
			Data:        []byte(calendar),
		}},
	}, nil
}

func RenderBookingPendingPayment(data BookingEmailData) (Message, error) {
	if err := data.validate(); err != nil {
		return Message{}, err
	}

	subject := fmt.Sprintf("Pending hold: payment needed for %s", data.EventName)
	text := renderPendingPaymentBody(data)

	return Message{
		To:       []string{data.recipient()},
		Subject:  subject,
		TextBody: text,
	}, nil
}

func RenderBookingCancellation(data BookingEmailData) (Message, error) {
	if err := data.validateInvitation(); err != nil {
		return Message{}, err
	}

	ical := NewICalEvent(data, ICalMethodCancel)
	calendar := RenderICal(ical)
	subject := fmt.Sprintf("Booking cancelled: %s", data.EventName)
	text := renderBookingBody(data, "cancelled")

	return Message{
		To:       []string{data.recipient()},
		Subject:  subject,
		TextBody: text,
		Attachments: []Attachment{{
			Filename:    "booking-cancelled.ics",
			ContentType: "text/calendar; charset=utf-8; method=CANCEL",
			Data:        []byte(calendar),
		}},
	}, nil
}

func RenderHostBookingNotification(data HostBookingEmailData) (Message, error) {
	if err := data.validate(); err != nil {
		return Message{}, err
	}
	status := strings.TrimSpace(data.Status)
	if status == "" {
		status = "updated"
	}

	msg := Message{
		To:       []string{strings.TrimSpace(data.HostEmail)},
		Subject:  fmt.Sprintf("Booking %s: %s", status, data.EventName),
		TextBody: renderHostBookingBody(data, status),
	}
	if data.Invite != "" {
		msg.Attachments = []Attachment{{
			Filename:    "booking.ics",
			ContentType: "text/calendar; charset=utf-8; method=" + data.InviteMethod,
			Data:        []byte(data.Invite),
		}}
	}
	return msg, nil
}

func (d HostBookingEmailData) validate() error {
	if strings.TrimSpace(d.BookingUID) == "" {
		return fmt.Errorf("booking uid is required")
	}
	if strings.TrimSpace(d.EventName) == "" {
		return fmt.Errorf("event name is required")
	}
	if strings.TrimSpace(d.HostEmail) == "" {
		return fmt.Errorf("host email is required")
	}
	if strings.TrimSpace(d.CustomerEmail) == "" {
		return fmt.Errorf("customer email is required")
	}
	if d.Start.IsZero() {
		return fmt.Errorf("booking start is required")
	}
	if !d.End.After(d.Start) {
		return fmt.Errorf("booking end must be after start")
	}
	return nil
}

func (d BookingEmailData) validate() error {
	if strings.TrimSpace(d.BookingUID) == "" {
		return fmt.Errorf("booking uid is required")
	}
	if strings.TrimSpace(d.EventName) == "" {
		return fmt.Errorf("event name is required")
	}
	if strings.TrimSpace(d.CustomerEmail) == "" {
		return fmt.Errorf("customer email is required")
	}
	if strings.TrimSpace(d.recipient()) == "" {
		return fmt.Errorf("recipient email is required")
	}
	if d.Start.IsZero() {
		return fmt.Errorf("booking start is required")
	}
	if !d.End.After(d.Start) {
		return fmt.Errorf("booking end must be after start")
	}

	return nil
}

func (d BookingEmailData) validateInvitation() error {
	if err := d.validate(); err != nil {
		return err
	}
	if strings.TrimSpace(d.OrganizerEmail) == "" {
		return fmt.Errorf("organizer email is required")
	}
	if d.Sequence < 0 {
		return fmt.Errorf("iCalendar sequence must not be negative")
	}
	return nil
}

func (d BookingEmailData) recipient() string {
	if recipient := strings.TrimSpace(d.RecipientEmail); recipient != "" {
		return recipient
	}
	return strings.TrimSpace(d.CustomerEmail)
}

func renderBookingBody(data BookingEmailData, status string) string {
	var b strings.Builder
	b.WriteString("Hello")
	if strings.TrimSpace(data.CustomerName) != "" {
		b.WriteString(" ")
		b.WriteString(strings.TrimSpace(data.CustomerName))
	}
	b.WriteString(",\n\n")
	b.WriteString("Your booking has been ")
	b.WriteString(status)
	b.WriteString(".\n\n")
	if status == "confirmed" && data.PaymentStatus == "paid" {
		b.WriteString("Payment confirmed. Your booking is confirmed/paid.\n\n")
	}
	b.WriteString("Event: ")
	b.WriteString(data.EventName)
	b.WriteString("\n")
	b.WriteString("Starts: ")
	b.WriteString(data.Start.Format(time.RFC1123))
	b.WriteString("\n")
	b.WriteString("Ends: ")
	b.WriteString(data.End.Format(time.RFC1123))
	b.WriteString("\n")
	if strings.TrimSpace(data.Location) != "" {
		b.WriteString("Location: ")
		b.WriteString(strings.TrimSpace(data.Location))
		b.WriteString("\n")
	}
	if strings.TrimSpace(data.ManageURL) != "" {
		b.WriteString("Manage booking: ")
		b.WriteString(strings.TrimSpace(data.ManageURL))
		b.WriteString("\n")
	}
	if strings.TrimSpace(data.DeclineURL) != "" {
		b.WriteString("Decline this invitation: ")
		b.WriteString(strings.TrimSpace(data.DeclineURL))
		b.WriteString("\n")
	}

	return b.String()
}

func renderPendingPaymentBody(data BookingEmailData) string {
	var b strings.Builder
	b.WriteString("Hello")
	if strings.TrimSpace(data.CustomerName) != "" {
		b.WriteString(" ")
		b.WriteString(strings.TrimSpace(data.CustomerName))
	}
	b.WriteString(",\n\n")
	b.WriteString("Your time is held while manual payment is pending. This is a manual, host-confirmed payment flow. Please complete payment before the deadline so the hold does not expire.\n\n")
	b.WriteString("Event: ")
	b.WriteString(data.EventName)
	b.WriteString("\n")
	b.WriteString("Starts: ")
	b.WriteString(data.Start.Format(time.RFC1123))
	b.WriteString("\n")
	b.WriteString("Ends: ")
	b.WriteString(data.End.Format(time.RFC1123))
	b.WriteString("\n")
	if !data.PaymentExpiry.IsZero() {
		b.WriteString("Payment hold expires: ")
		b.WriteString(data.PaymentExpiry.Format(time.RFC1123))
		b.WriteString("\n")
	}
	if strings.TrimSpace(data.PaymentDetails) != "" {
		b.WriteString("Payment instructions: ")
		b.WriteString(strings.TrimSpace(data.PaymentDetails))
		b.WriteString("\n")
	}
	if strings.TrimSpace(data.ManageURL) != "" {
		b.WriteString("Manage booking and add a payment reference: ")
		b.WriteString(strings.TrimSpace(data.ManageURL))
		b.WriteString("\n")
		b.WriteString("After payment, use the manage link to add a transfer title, reference number, or note for the host. Once your reference is submitted, the booking waits for host confirmation.\n")
	}
	if strings.TrimSpace(data.DeclineURL) != "" {
		b.WriteString("Decline this invitation: ")
		b.WriteString(strings.TrimSpace(data.DeclineURL))
		b.WriteString("\n")
	}
	b.WriteString("The host or admin will confirm payment manually before the booking is confirmed/paid.\n")

	return b.String()
}

func renderHostBookingBody(data HostBookingEmailData, status string) string {
	var b strings.Builder
	b.WriteString("Hello,\n\n")
	b.WriteString("Booking state: ")
	b.WriteString(status)
	b.WriteString(".\n\n")
	b.WriteString("Event: ")
	b.WriteString(data.EventName)
	b.WriteString("\n")
	b.WriteString("Customer: ")
	if strings.TrimSpace(data.CustomerName) != "" {
		b.WriteString(strings.TrimSpace(data.CustomerName))
		b.WriteString(" <")
		b.WriteString(strings.TrimSpace(data.CustomerEmail))
		b.WriteString(">")
	} else {
		b.WriteString(strings.TrimSpace(data.CustomerEmail))
	}
	b.WriteString("\n")
	b.WriteString("Starts: ")
	b.WriteString(data.Start.Format(time.RFC1123))
	b.WriteString("\n")
	b.WriteString("Ends: ")
	b.WriteString(data.End.Format(time.RFC1123))
	b.WriteString("\n")
	if strings.TrimSpace(data.Location) != "" {
		b.WriteString("Location: ")
		b.WriteString(strings.TrimSpace(data.Location))
		b.WriteString("\n")
	}
	if !data.PaymentDeadline.IsZero() {
		b.WriteString("Payment deadline: ")
		b.WriteString(data.PaymentDeadline.Format(time.RFC1123))
		b.WriteString("\n")
	}
	if strings.TrimSpace(data.PaymentReference) != "" {
		b.WriteString("Payment reference: ")
		b.WriteString(strings.TrimSpace(data.PaymentReference))
		b.WriteString("\n")
	}
	if strings.TrimSpace(data.PaymentInstructions) != "" {
		b.WriteString("Payment instructions: ")
		b.WriteString(strings.TrimSpace(data.PaymentInstructions))
		b.WriteString("\n")
	}
	if strings.TrimSpace(data.WorkspaceURL) != "" {
		b.WriteString("Workspace booking: ")
		b.WriteString(strings.TrimSpace(data.WorkspaceURL))
		b.WriteString("\n")
	}

	return b.String()
}
