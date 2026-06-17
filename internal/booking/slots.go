package booking

import (
	"fmt"
	"sort"
	"time"
)

type SlotRequest struct {
	Date           time.Time
	Timezone       *time.Location
	Duration       time.Duration
	SlotInterval   time.Duration
	BufferBefore   time.Duration
	BufferAfter    time.Duration
	MinNoticeUntil time.Time
	MaxFutureUntil time.Time
	Availability   []AvailabilityRule
	Exceptions     []AvailabilityException
	Busy           []TimeRange
}

type AvailabilityRule struct {
	Weekday time.Weekday
	Start   string
	End     string
}

type AvailabilityException struct {
	Date  time.Time
	Start string
	End   string
	Type  ExceptionType
}

type ExceptionType string

const (
	ExceptionUnavailable ExceptionType = "unavailable"
	ExceptionAvailable   ExceptionType = "available"
)

type Slot struct {
	Start time.Time
	End   time.Time
}

type TimeRange struct {
	Start time.Time
	End   time.Time
}

func GenerateSlots(req SlotRequest) ([]Slot, error) {
	if req.Timezone == nil {
		return nil, fmt.Errorf("timezone is required")
	}
	if req.Duration <= 0 {
		return nil, fmt.Errorf("duration must be positive")
	}
	if req.SlotInterval <= 0 {
		return nil, fmt.Errorf("slot interval must be positive")
	}
	if req.BufferBefore < 0 || req.BufferAfter < 0 {
		return nil, fmt.Errorf("buffer must not be negative")
	}
	if !req.MaxFutureUntil.IsZero() && req.MaxFutureUntil.Before(req.MinNoticeUntil) {
		return nil, fmt.Errorf("max future must be after min notice")
	}
	for _, rule := range req.Availability {
		if rule.Weekday < time.Sunday || rule.Weekday > time.Saturday {
			return nil, fmt.Errorf("unknown weekday")
		}
	}
	for _, busy := range req.Busy {
		if !busy.End.After(busy.Start) {
			return nil, fmt.Errorf("busy window end must be after start")
		}
	}
	for _, exception := range req.Exceptions {
		if exception.Type != ExceptionUnavailable && exception.Type != ExceptionAvailable {
			return nil, fmt.Errorf("unknown exception type")
		}
	}

	date := dayInLocation(req.Date, req.Timezone)
	windows, err := availabilityWindowsOnDate(date, req.Timezone, req.Availability, req.Exceptions)
	if err != nil {
		return nil, err
	}

	unavailable, err := unavailableExceptionsOnDate(date, req.Timezone, req.Exceptions)
	if err != nil {
		return nil, err
	}

	busy := append([]TimeRange{}, req.Busy...)
	busy = append(busy, unavailable...)
	busy = expandRanges(busy, req.BufferBefore, req.BufferAfter)
	slots := make([]Slot, 0)

	for _, window := range windows {
		for start := window.Start; !start.Add(req.Duration).After(window.End); start = start.Add(req.SlotInterval) {
			end := start.Add(req.Duration)
			if start.Before(req.MinNoticeUntil) || (!req.MaxFutureUntil.IsZero() && start.After(req.MaxFutureUntil)) {
				continue
			}
			if overlapsAny(TimeRange{Start: start, End: end}, busy) {
				continue
			}

			slots = append(slots, Slot{Start: start, End: end})
		}
	}

	sort.Slice(slots, func(i, j int) bool {
		if slots[i].Start.Equal(slots[j].Start) {
			return slots[i].End.Before(slots[j].End)
		}

		return slots[i].Start.Before(slots[j].Start)
	})

	deduped := slots[:0]
	for _, slot := range slots {
		if len(deduped) > 0 {
			last := deduped[len(deduped)-1]
			if slot.Start.Equal(last.Start) && slot.End.Equal(last.End) {
				continue
			}
		}

		deduped = append(deduped, slot)
	}

	slots = deduped

	return slots, nil
}

func expandRanges(ranges []TimeRange, before, after time.Duration) []TimeRange {
	if before == 0 && after == 0 {
		return ranges
	}

	expanded := make([]TimeRange, 0, len(ranges))
	for _, timeRange := range ranges {
		expanded = append(expanded, TimeRange{
			Start: timeRange.Start.Add(-before),
			End:   timeRange.End.Add(after),
		})
	}

	return expanded
}

func availabilityWindowsOnDate(date time.Time, loc *time.Location, rules []AvailabilityRule, exceptions []AvailabilityException) ([]TimeRange, error) {
	windows := make([]TimeRange, 0)

	for _, rule := range rules {
		if rule.Weekday != date.Weekday() {
			continue
		}

		window, err := timeRangeOnDate(date, loc, rule.Start, rule.End, "availability")
		if err != nil {
			return nil, err
		}

		windows = append(windows, window)
	}

	for _, exception := range exceptions {
		if exception.Type != ExceptionAvailable || !sameDay(exception.Date, date, loc) {
			continue
		}

		if exception.Start == "" && exception.End == "" {
			windows = append(windows, TimeRange{Start: date, End: date.AddDate(0, 0, 1)})
			continue
		}

		window, err := timeRangeOnDate(date, loc, exception.Start, exception.End, "available exception")
		if err != nil {
			return nil, err
		}

		windows = append(windows, window)
	}

	return windows, nil
}

func unavailableExceptionsOnDate(date time.Time, loc *time.Location, exceptions []AvailabilityException) ([]TimeRange, error) {
	ranges := make([]TimeRange, 0)

	for _, exception := range exceptions {
		if exception.Type != ExceptionUnavailable || !sameDay(exception.Date, date, loc) {
			continue
		}

		if exception.Start == "" && exception.End == "" {
			ranges = append(ranges, TimeRange{Start: date, End: date.AddDate(0, 0, 1)})
			continue
		}

		timeRange, err := timeRangeOnDate(date, loc, exception.Start, exception.End, "unavailable exception")
		if err != nil {
			return nil, err
		}

		ranges = append(ranges, timeRange)
	}

	return ranges, nil
}

func timeRangeOnDate(date time.Time, loc *time.Location, startClock, endClock, label string) (TimeRange, error) {
	start, err := timeOnDate(date, loc, startClock)
	if err != nil {
		return TimeRange{}, fmt.Errorf("parse %s start: %w", label, err)
	}

	end, err := timeOnDate(date, loc, endClock)
	if err != nil {
		return TimeRange{}, fmt.Errorf("parse %s end: %w", label, err)
	}
	if !end.After(start) {
		return TimeRange{}, fmt.Errorf("%s end must be after start", label)
	}

	return TimeRange{Start: start, End: end}, nil
}

func sameDay(a, b time.Time, loc *time.Location) bool {
	localA := a.In(loc)
	localB := b.In(loc)

	return localA.Year() == localB.Year() && localA.YearDay() == localB.YearDay()
}

func overlapsAny(candidate TimeRange, busy []TimeRange) bool {
	for _, blocked := range busy {
		if candidate.Start.Before(blocked.End) && candidate.End.After(blocked.Start) {
			return true
		}
	}

	return false
}

func dayInLocation(date time.Time, loc *time.Location) time.Time {
	local := date.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
}

func timeOnDate(date time.Time, loc *time.Location, clock string) (time.Time, error) {
	parsed, err := time.Parse("15:04", clock)
	if err != nil {
		return time.Time{}, err
	}

	return time.Date(date.Year(), date.Month(), date.Day(), parsed.Hour(), parsed.Minute(), 0, 0, loc), nil
}
