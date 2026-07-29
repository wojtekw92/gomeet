package booking

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxBookingHorizon      = 365 * 24 * time.Hour
	maxEventLocationLength = 500
)

type EventConfig struct {
	PageSlug               string
	HostUserUID            string
	OrganizerEmail         string
	Slug                   string
	Name                   string
	Description            string
	Location               string
	InviteeQuestion        string
	InviteeQuestionDefault string
	Timezone               string
	Duration               time.Duration
	SlotInterval           time.Duration
	BufferBefore           time.Duration
	BufferAfter            time.Duration
	MinNotice              time.Duration
	MaxFuture              time.Duration
	Paid                   bool
	PriceCents             int
	Currency               string
	PaymentTTL             time.Duration
	PaymentInstructions    string
	Availability           []AvailabilityRule
	Exceptions             []AvailabilityException
}

func (c EventConfig) SlotRequest(date, now time.Time) (SlotRequest, error) {
	if strings.TrimSpace(c.Slug) == "" {
		return SlotRequest{}, fmt.Errorf("event slug is required")
	}
	if strings.TrimSpace(c.Name) == "" {
		return SlotRequest{}, fmt.Errorf("event name is required")
	}
	if utf8.RuneCountInString(strings.TrimSpace(c.Location)) > maxEventLocationLength {
		return SlotRequest{}, fmt.Errorf("event location must not exceed %d characters", maxEventLocationLength)
	}
	if strings.TrimSpace(c.Timezone) == "" {
		return SlotRequest{}, fmt.Errorf("event timezone is required")
	}
	if c.Duration <= 0 {
		return SlotRequest{}, fmt.Errorf("event duration must be positive")
	}
	if c.SlotInterval <= 0 {
		return SlotRequest{}, fmt.Errorf("event slot interval must be positive")
	}
	if c.BufferBefore < 0 || c.BufferAfter < 0 {
		return SlotRequest{}, fmt.Errorf("event buffer must not be negative")
	}
	if c.MinNotice < 0 {
		return SlotRequest{}, fmt.Errorf("event notice limits must not be negative")
	}
	if c.MaxFuture <= 0 {
		return SlotRequest{}, fmt.Errorf("event max future must be positive")
	}
	if c.MaxFuture > MaxBookingHorizon {
		return SlotRequest{}, fmt.Errorf("event max future must not exceed 365 days")
	}
	if c.MaxFuture < c.MinNotice {
		return SlotRequest{}, fmt.Errorf("event max future must be after min notice")
	}
	if c.Paid {
		if c.PriceCents <= 0 {
			return SlotRequest{}, fmt.Errorf("paid event price must be positive")
		}
		if strings.TrimSpace(c.Currency) == "" {
			return SlotRequest{}, fmt.Errorf("paid event currency is required")
		}
		if c.PaymentTTL <= 0 {
			return SlotRequest{}, fmt.Errorf("paid event payment ttl must be positive")
		}
	}

	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return SlotRequest{}, fmt.Errorf("load event timezone: %w", err)
	}

	req := SlotRequest{
		Date:           dayInLocation(date, loc),
		Timezone:       loc,
		Duration:       c.Duration,
		SlotInterval:   c.SlotInterval,
		BufferBefore:   c.BufferBefore,
		BufferAfter:    c.BufferAfter,
		MinNoticeUntil: now.Add(c.MinNotice),
		Availability:   append([]AvailabilityRule{}, c.Availability...),
		Exceptions:     append([]AvailabilityException{}, c.Exceptions...),
	}
	req.MaxFutureUntil = now.Add(c.MaxFuture)

	return req, nil
}
