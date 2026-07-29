package calendar

import (
	"bufio"
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	maxRecurrenceExpansions = 10000
	maxICalEvents           = 5000
	maxICalBusyWindows      = 20000
)

func ParseICal(req ParseRequest) (ParseResult, error) {
	if !req.Until.After(req.From) {
		return ParseResult{}, fmt.Errorf("parse range end must be after start")
	}

	events, err := readEvents(req.Data)
	if err != nil {
		return ParseResult{}, err
	}

	busy := make([]BusyWindow, 0, len(events))
	for _, event := range events {
		if strings.EqualFold(event.value("STATUS"), "CANCELLED") {
			continue
		}

		start, err := event.timeValue("DTSTART")
		if err != nil {
			return ParseResult{}, err
		}
		end, err := event.endTime(start)
		if err != nil {
			return ParseResult{}, err
		}
		if !end.After(start) {
			return ParseResult{}, fmt.Errorf("event %q end must be after start", event.value("UID"))
		}

		windows, err := event.busyWindows(req, start, end, maxICalBusyWindows-len(busy))
		if err != nil {
			return ParseResult{}, err
		}
		busy = append(busy, windows...)
	}

	return ParseResult{Busy: busy}, nil
}

type icalEvent struct {
	props map[string][]icalProperty
}

type icalProperty struct {
	name   string
	params map[string]string
	value  string
}

func readEvents(data []byte) ([]icalEvent, error) {
	lines, err := unfoldLines(data)
	if err != nil {
		return nil, err
	}

	events := make([]icalEvent, 0)
	eventCount := 0
	var current *icalEvent
	for _, line := range lines {
		upper := strings.ToUpper(strings.TrimSpace(line))
		switch upper {
		case "BEGIN:VEVENT":
			if current != nil {
				return nil, fmt.Errorf("nested VEVENT is not supported")
			}
			eventCount++
			if eventCount > maxICalEvents {
				return nil, fmt.Errorf("iCal VEVENT limit of %d exceeded", maxICalEvents)
			}
			current = &icalEvent{props: map[string][]icalProperty{}}
		case "END:VEVENT":
			if current == nil {
				return nil, fmt.Errorf("VEVENT ended before it began")
			}
			events = append(events, *current)
			current = nil
		default:
			if current == nil || strings.TrimSpace(line) == "" {
				continue
			}
			prop, err := parseProperty(line)
			if err != nil {
				return nil, err
			}
			current.props[prop.name] = append(current.props[prop.name], prop)
		}
	}
	if current != nil {
		return nil, fmt.Errorf("VEVENT began but did not end")
	}

	return events, nil
}

func unfoldLines(data []byte) ([]string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	lines := make([]string, 0)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			if len(lines) == 0 {
				return nil, fmt.Errorf("folded iCal line has no previous line")
			}
			lines[len(lines)-1] += line[1:]
			continue
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read iCal: %w", err)
	}

	return lines, nil
}

func parseProperty(line string) (icalProperty, error) {
	left, value, ok := strings.Cut(line, ":")
	if !ok {
		return icalProperty{}, fmt.Errorf("parse iCal property %q: missing ':'", line)
	}

	parts := strings.Split(left, ";")
	name := strings.ToUpper(strings.TrimSpace(parts[0]))
	if name == "" {
		return icalProperty{}, fmt.Errorf("parse iCal property %q: missing name", line)
	}

	params := map[string]string{}
	for _, part := range parts[1:] {
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		params[strings.ToUpper(strings.TrimSpace(key))] = strings.TrimSpace(val)
	}

	return icalProperty{name: name, params: params, value: value}, nil
}

func (e icalEvent) value(name string) string {
	props := e.props[strings.ToUpper(name)]
	if len(props) == 0 {
		return ""
	}
	return props[0].value
}

func (e icalEvent) property(name string) (icalProperty, bool) {
	props := e.props[strings.ToUpper(name)]
	if len(props) == 0 {
		return icalProperty{}, false
	}
	return props[0], true
}

func (e icalEvent) properties(name string) []icalProperty {
	return e.props[strings.ToUpper(name)]
}

func (e icalEvent) timeValue(name string) (time.Time, error) {
	prop, ok := e.property(name)
	if !ok || strings.TrimSpace(prop.value) == "" {
		return time.Time{}, fmt.Errorf("event is missing %s", strings.ToUpper(name))
	}

	parsed, err := parseICalTime(prop)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse %s: %w", strings.ToUpper(name), err)
	}

	return parsed, nil
}

func (e icalEvent) endTime(start time.Time) (time.Time, error) {
	if prop, ok := e.property("DTEND"); ok && strings.TrimSpace(prop.value) != "" {
		parsed, err := parseICalTime(prop)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse DTEND: %w", err)
		}
		return parsed, nil
	}

	durationText := strings.TrimSpace(e.value("DURATION"))
	if durationText == "" {
		return time.Time{}, fmt.Errorf("event is missing DTEND")
	}
	duration, err := parseICalDuration(durationText)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse DURATION: %w", err)
	}

	return start.Add(duration), nil
}

func (e icalEvent) busyWindows(req ParseRequest, start, end time.Time, maxWindows int) ([]BusyWindow, error) {
	rruleText := strings.TrimSpace(e.value("RRULE"))
	duration := end.Sub(start)
	excluded, err := e.excludedStarts()
	if err != nil {
		return nil, err
	}
	rdates, err := e.recurrenceDates()
	if err != nil {
		return nil, err
	}

	occurrences := []time.Time{start}
	if rruleText == "" {
		occurrences = append(occurrences, rdates...)
	} else {
		rule, err := parseRecurrenceRule(rruleText, start.Location())
		if err != nil {
			return nil, fmt.Errorf("parse RRULE for event %q: %w", e.value("UID"), err)
		}
		occurrences, err = rule.occurrences(start, duration, req)
		if err != nil {
			return nil, fmt.Errorf("expand RRULE for event %q: %w", e.value("UID"), err)
		}
		occurrences = append(occurrences, rdates...)
	}

	sort.Slice(occurrences, func(i, j int) bool { return occurrences[i].Before(occurrences[j]) })
	busy := make([]BusyWindow, 0, len(occurrences))
	seen := map[time.Time]bool{}
	for _, occurrence := range occurrences {
		if seen[occurrence] || excluded[occurrence] {
			continue
		}
		seen[occurrence] = true
		occurrenceEnd := occurrence.Add(duration)
		if overlaps(occurrence, occurrenceEnd, req.From, req.Until) {
			if len(busy) >= maxWindows {
				return nil, fmt.Errorf("event %q exceeded aggregate busy window limit of %d", e.value("UID"), maxICalBusyWindows)
			}
			busy = append(busy, e.busyWindow(req.Source, occurrence, occurrenceEnd))
		}
	}

	return busy, nil
}

func (e icalEvent) busyWindow(source Source, start, end time.Time) BusyWindow {
	return BusyWindow{
		SourceUID: source.UID,
		EventUID:  e.value("UID"),
		Summary:   e.value("SUMMARY"),
		Start:     start,
		End:       end,
	}
}

func (e icalEvent) excludedStarts() (map[time.Time]bool, error) {
	excluded := map[time.Time]bool{}
	for _, prop := range e.properties("EXDATE") {
		if strings.TrimSpace(prop.value) == "" {
			continue
		}
		for _, value := range strings.Split(prop.value, ",") {
			prop.value = strings.TrimSpace(value)
			parsed, err := parseICalTime(prop)
			if err != nil {
				return nil, fmt.Errorf("parse EXDATE for event %q: %w", e.value("UID"), err)
			}
			excluded[parsed] = true
		}
	}

	return excluded, nil
}

func (e icalEvent) recurrenceDates() ([]time.Time, error) {
	dates := make([]time.Time, 0)
	for _, prop := range e.properties("RDATE") {
		if strings.TrimSpace(prop.value) == "" {
			continue
		}
		for _, value := range strings.Split(prop.value, ",") {
			prop.value = strings.TrimSpace(value)
			parsed, err := parseICalTime(prop)
			if err != nil {
				return nil, fmt.Errorf("parse RDATE for event %q: %w", e.value("UID"), err)
			}
			dates = append(dates, parsed)
		}
	}

	return dates, nil
}

type recurrenceRule struct {
	freq      string
	count     int
	until     time.Time
	interval  int
	weekdays  []time.Weekday
	weekStart time.Weekday
}

func parseRecurrenceRule(value string, loc *time.Location) (recurrenceRule, error) {
	rule := recurrenceRule{interval: 1, weekStart: time.Monday}
	for _, part := range strings.Split(value, ";") {
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key = strings.ToUpper(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		switch key {
		case "FREQ":
			rule.freq = strings.ToUpper(val)
		case "COUNT":
			count, err := parsePositiveInt(val)
			if err != nil {
				return recurrenceRule{}, fmt.Errorf("invalid COUNT: %w", err)
			}
			rule.count = count
		case "UNTIL":
			until, err := parseRecurrenceUntil(val, loc)
			if err != nil {
				return recurrenceRule{}, fmt.Errorf("invalid UNTIL: %w", err)
			}
			rule.until = until
		case "INTERVAL":
			interval, err := parsePositiveInt(val)
			if err != nil {
				return recurrenceRule{}, fmt.Errorf("invalid INTERVAL: %w", err)
			}
			rule.interval = interval
		case "BYDAY":
			weekdays, err := parseByDay(val)
			if err != nil {
				return recurrenceRule{}, err
			}
			rule.weekdays = weekdays
		case "WKST":
			weekday, err := parseWeekday(val)
			if err != nil {
				return recurrenceRule{}, fmt.Errorf("invalid WKST: %w", err)
			}
			rule.weekStart = weekday
		default:
			return recurrenceRule{}, fmt.Errorf("unsupported RRULE part %q", key)
		}
	}
	if len(rule.weekdays) > 0 && rule.freq != "WEEKLY" {
		return recurrenceRule{}, fmt.Errorf("BYDAY is only supported with FREQ=WEEKLY")
	}

	switch rule.freq {
	case "DAILY", "WEEKLY", "MONTHLY":
		return rule, nil
	case "":
		return recurrenceRule{}, fmt.Errorf("missing FREQ")
	default:
		return recurrenceRule{}, fmt.Errorf("unsupported FREQ %q", rule.freq)
	}
}

func (r recurrenceRule) next(start, t time.Time) time.Time {
	switch r.freq {
	case "DAILY":
		return t.AddDate(0, 0, r.interval)
	case "WEEKLY":
		return t.AddDate(0, 0, 7*r.interval)
	case "MONTHLY":
		return addMonthsClamped(t, r.interval, start.Day())
	default:
		return t
	}
}

func (r recurrenceRule) occurrences(start time.Time, duration time.Duration, req ParseRequest) ([]time.Time, error) {
	if r.freq == "WEEKLY" && len(r.weekdays) > 0 {
		return r.weeklyByDayOccurrences(start, duration, req)
	}

	occurrences := make([]time.Time, 0)
	for occurrence, seen := start, 0; ; occurrence, seen = r.next(start, occurrence), seen+1 {
		if r.count > 0 && seen >= r.count {
			break
		}
		if seen >= maxRecurrenceExpansions {
			return nil, fmt.Errorf("recurrence expansion exceeded %d occurrences", maxRecurrenceExpansions)
		}
		if !r.includes(occurrence) {
			break
		}
		occurrences = append(occurrences, occurrence)
		if !occurrence.Before(req.Until) && occurrence.Add(duration).After(req.Until) {
			break
		}
	}

	return occurrences, nil
}

func (r recurrenceRule) weeklyByDayOccurrences(start time.Time, duration time.Duration, req ParseRequest) ([]time.Time, error) {
	occurrences := make([]time.Time, 0)
	weekdays := r.orderedWeekdays()
	weekStart := startOfWeek(start, r.weekStart)
	generated := 0
	for ; ; weekStart = weekStart.AddDate(0, 0, 7*r.interval) {
		for _, weekday := range weekdays {
			occurrence := occurrenceInWeek(weekStart, start, weekday)
			if occurrence.Before(start) {
				continue
			}
			if r.count > 0 && generated >= r.count {
				return occurrences, nil
			}
			if generated >= maxRecurrenceExpansions {
				return nil, fmt.Errorf("recurrence expansion exceeded %d occurrences", maxRecurrenceExpansions)
			}
			if !r.includes(occurrence) {
				return occurrences, nil
			}
			generated++
			occurrences = append(occurrences, occurrence)
			if !occurrence.Before(req.Until) && occurrence.Add(duration).After(req.Until) {
				return occurrences, nil
			}
		}
	}
}

func addMonthsClamped(t time.Time, months, preferredDay int) time.Time {
	year, month, _ := t.Date()
	hour, minute, sec := t.Clock()
	firstOfTargetMonth := time.Date(year, month+time.Month(months), 1, hour, minute, sec, t.Nanosecond(), t.Location())
	day := min(preferredDay, daysInMonth(firstOfTargetMonth))
	return time.Date(firstOfTargetMonth.Year(), firstOfTargetMonth.Month(), day, hour, minute, sec, t.Nanosecond(), t.Location())
}

func daysInMonth(t time.Time) int {
	return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day()
}

func (r recurrenceRule) orderedWeekdays() []time.Weekday {
	weekdays := append([]time.Weekday(nil), r.weekdays...)
	sort.Slice(weekdays, func(i, j int) bool {
		return weekdayOffset(r.weekStart, weekdays[i]) < weekdayOffset(r.weekStart, weekdays[j])
	})
	return weekdays
}

func (r recurrenceRule) includes(t time.Time) bool {
	return r.until.IsZero() || !t.After(r.until)
}

func parseByDay(value string) ([]time.Weekday, error) {
	if strings.TrimSpace(value) == "" {
		return nil, fmt.Errorf("empty BYDAY")
	}
	weekdays := make([]time.Weekday, 0)
	for _, part := range strings.Split(value, ",") {
		weekday, err := parseWeekday(strings.TrimSpace(part))
		if err != nil {
			return nil, fmt.Errorf("unsupported BYDAY value %q", strings.TrimSpace(part))
		}
		weekdays = append(weekdays, weekday)
	}
	return weekdays, nil
}

func parseWeekday(value string) (time.Weekday, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "SU":
		return time.Sunday, nil
	case "MO":
		return time.Monday, nil
	case "TU":
		return time.Tuesday, nil
	case "WE":
		return time.Wednesday, nil
	case "TH":
		return time.Thursday, nil
	case "FR":
		return time.Friday, nil
	case "SA":
		return time.Saturday, nil
	default:
		return time.Sunday, fmt.Errorf("unsupported weekday %q", value)
	}
}

func startOfWeek(t time.Time, weekStart time.Weekday) time.Time {
	year, month, day := t.Date()
	date := time.Date(year, month, day, 0, 0, 0, 0, t.Location())
	return date.AddDate(0, 0, -weekdayOffset(weekStart, t.Weekday()))
}

func occurrenceInWeek(weekStart, template time.Time, weekday time.Weekday) time.Time {
	year, month, day := weekStart.AddDate(0, 0, weekdayOffset(weekStart.Weekday(), weekday)).Date()
	hour, min, sec := template.Clock()
	return time.Date(year, month, day, hour, min, sec, template.Nanosecond(), template.Location())
}

func weekdayOffset(start, day time.Weekday) int {
	return (int(day) - int(start) + 7) % 7
}

func parsePositiveInt(value string) (int, error) {
	if value == "" {
		return 0, fmt.Errorf("empty value")
	}
	number := 0
	for _, char := range value {
		if char < '0' || char > '9' {
			return 0, fmt.Errorf("not a number")
		}
		number = number*10 + int(char-'0')
	}
	if number <= 0 {
		return 0, fmt.Errorf("must be positive")
	}
	return number, nil
}

func parseRecurrenceUntil(value string, loc *time.Location) (time.Time, error) {
	if strings.HasSuffix(value, "Z") {
		return time.Parse("20060102T150405Z", value)
	}
	if strings.Contains(value, "T") {
		return time.ParseInLocation("20060102T150405", value, loc)
	}
	parsed, err := time.ParseInLocation("20060102", value, loc)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.AddDate(0, 0, 1).Add(-time.Nanosecond), nil
}

func parseICalTime(prop icalProperty) (time.Time, error) {
	value := strings.TrimSpace(prop.value)
	if strings.EqualFold(prop.params["VALUE"], "DATE") {
		return time.ParseInLocation("20060102", value, time.UTC)
	}

	loc := time.UTC
	if timezone := strings.TrimSpace(prop.params["TZID"]); timezone != "" {
		loaded, err := time.LoadLocation(timezone)
		if err != nil {
			return time.Time{}, fmt.Errorf("load timezone %q: %w", timezone, err)
		}
		loc = loaded
	}

	if strings.HasSuffix(value, "Z") {
		return time.Parse("20060102T150405Z", value)
	}

	return time.ParseInLocation("20060102T150405", value, loc)
}

func overlaps(start, end, from, until time.Time) bool {
	return end.After(from) && start.Before(until)
}

func parseICalDuration(value string) (time.Duration, error) {
	if value == "" {
		return 0, fmt.Errorf("duration is empty")
	}
	if strings.HasPrefix(value, "-") {
		return 0, fmt.Errorf("negative durations are not supported")
	}
	value = strings.TrimPrefix(value, "+")
	if !strings.HasPrefix(value, "P") {
		return 0, fmt.Errorf("duration must start with P")
	}

	var total time.Duration
	number := 0
	hasNumber := false
	inTime := false
	for _, char := range value[1:] {
		switch {
		case char >= '0' && char <= '9':
			number = number*10 + int(char-'0')
			hasNumber = true
		case char == 'T':
			if hasNumber || inTime {
				return 0, fmt.Errorf("invalid duration")
			}
			inTime = true
		case char == 'W' && hasNumber && !inTime:
			total += time.Duration(number) * 7 * 24 * time.Hour
			number = 0
			hasNumber = false
		case char == 'D' && hasNumber && !inTime:
			total += time.Duration(number) * 24 * time.Hour
			number = 0
			hasNumber = false
		case char == 'H' && hasNumber && inTime:
			total += time.Duration(number) * time.Hour
			number = 0
			hasNumber = false
		case char == 'M' && hasNumber && inTime:
			total += time.Duration(number) * time.Minute
			number = 0
			hasNumber = false
		case char == 'S' && hasNumber && inTime:
			total += time.Duration(number) * time.Second
			number = 0
			hasNumber = false
		default:
			return 0, fmt.Errorf("invalid duration")
		}
	}
	if hasNumber || total <= 0 {
		return 0, fmt.Errorf("invalid duration")
	}

	return total, nil
}
