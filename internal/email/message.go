package email

import (
	"context"
	"time"
)

type Message struct {
	From        string
	To          []string
	Subject     string
	TextBody    string
	HTMLBody    string
	Attachments []Attachment
}

type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

type Sender interface {
	Send(context.Context, Message) error
}

type NoopSender struct{}

func (NoopSender) Send(context.Context, Message) error {
	return nil
}

type Delivery struct {
	ID            int64
	BookingUID    string
	Kind          string
	Recipient     string
	Status        string
	Error         string
	Attempts      int
	MaxAttempts   int
	CreatedAt     time.Time
	LastAttemptAt time.Time
	NextAttemptAt time.Time
	SentAt        time.Time
	Message       Message
}
