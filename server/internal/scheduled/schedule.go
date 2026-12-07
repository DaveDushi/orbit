// Package scheduled is work that runs later (Rust apps/server/src/scheduled): the agent's routines (a recurring
// job that the agent does as its creator and posts in a conversation), reminders (a one-time DM from the agent) and
// scheduled messages (posted as their author). Design notes: .ai/agent-design.md, "Routines".
package scheduled

// When a routine runs next, and what a time that a person or the agent wrote means (Rust scheduled/schedule.rs).
// Routines use a 5-field cron expression (minute hour day month weekday) in a named IANA time zone, so 9:00 stays
// 9:00 across clock changes. All results are UTC milliseconds.

import (
	"errors"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // A bundled tzdb: the zones do not depend on the host.
)

const (
	// MinIntervalMs is the shortest time between two runs of a routine, so one cannot burn its creator's tokens.
	MinIntervalMs = 15 * 60 * 1000
	// checkedRuns is how many coming runs the interval check looks at.
	checkedRuns = 200
	// lastYear: the cron crate's schedules end in 2100.
	lastYear = 2100
)

// ScheduleError is why a schedule is refused.
type ScheduleError int

const (
	ErrCron ScheduleError = iota + 1
	ErrTimeZone
	ErrTooOften
	ErrNever
)

func (e ScheduleError) Error() string {
	switch e {
	case ErrCron:
		return "The schedule must be a cron expression with 5 fields: minute hour day month weekday, for example `0 9 * * 1-5`."
	case ErrTimeZone:
		return "The time zone must be an IANA name such as Europe/Berlin."
	case ErrTooOften:
		return "A routine can run at most every 15 minutes."
	}
	return "This schedule never runs."
}

// TimeZone is the zone of an IANA name.
func TimeZone(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "Local" {
		return nil, ErrTimeZone
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, ErrTimeZone
	}
	return location, nil
}

// field is the allowed values of one cron field.
type field []bool

// RoutineSchedule is a checked schedule: the cron expression and its zone.
type RoutineSchedule struct {
	minute, hour, day, month, weekday field
	zone                              *time.Location
}

var (
	monthNames = []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}
	dayNames   = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

// parseField is the cron crate's rules: a list of *, ?, n, n-m (numbers or names), each with an optional /step.
func parseField(text string, low, high int, names []string, nameBase int) (field, error) {
	allowed := make(field, high+1)
	value := func(item string) (int, error) {
		if number, err := strconv.Atoi(item); err == nil && item != "" && strings.Trim(item, "0123456789") == "" {
			if number < low || number > high {
				return 0, ErrCron
			}
			return number, nil
		}
		for index, name := range names {
			if strings.EqualFold(item, name) {
				return index + nameBase, nil
			}
		}
		return 0, ErrCron
	}
	for _, item := range strings.Split(text, ",") {
		base, stepText, stepped := strings.Cut(item, "/")
		step := 1
		if stepped {
			parsed, err := strconv.Atoi(stepText)
			if err != nil || parsed < 1 || parsed > high {
				return nil, ErrCron
			}
			step = parsed
		}
		from, to := low, high
		switch {
		case base == "*" || base == "?":
		case strings.Contains(base, "-"):
			first, last, _ := strings.Cut(base, "-")
			var err error
			if from, err = value(first); err != nil {
				return nil, err
			}
			if to, err = value(last); err != nil {
				return nil, err
			}
			if from > to {
				return nil, ErrCron
			}
		default:
			single, err := value(base)
			if err != nil {
				return nil, err
			}
			from = single
			if !stepped {
				to = single
			}
		}
		for v := from; v <= to; v += step {
			allowed[v] = true
		}
	}
	return allowed, nil
}

// standardWeekdays is the weekday field of standard cron (0 or 7 = Sunday, 1 = Monday, …, names too) with names,
// which the cron crate reads the same way. A range that ends on 7 (5-7) becomes FRI-SAT,SUN.
func standardWeekdays(text string) (string, bool) {
	type day struct {
		number int
		name   string
		isName bool
	}
	parse := func(item string) (day, bool) {
		if item != "" && strings.Trim(item, "0123456789") == "" {
			number, err := strconv.Atoi(item)
			if err != nil || number > 7 {
				return day{}, false
			}
			return day{number: number}, true
		}
		return day{name: strings.ToUpper(item), isName: true}, true
	}
	name := func(d day) string {
		if d.isName {
			return d.name
		}
		return dayNames[d.number%7]
	}
	var parts []string
	for _, part := range strings.Split(text, ",") {
		rangeText, stepText, hasStep := strings.Cut(part, "/")
		step := ""
		if hasStep {
			step = "/" + stepText
		}
		if rangeText == "*" || rangeText == "?" {
			parts = append(parts, rangeText+step)
			continue
		}
		if first, last, isRange := strings.Cut(rangeText, "-"); isRange {
			from, ok1 := parse(first)
			to, ok2 := parse(last)
			if !ok1 || !ok2 {
				return "", false
			}
			switch {
			case !from.isName && from.number == 7:
				return "", false
			case !from.isName && from.number > 0 && !to.isName && to.number == 7:
				if step != "" {
					return "", false
				}
				parts = append(parts, name(from)+"-SAT,SUN")
			default:
				parts = append(parts, name(from)+"-"+name(to)+step)
			}
			continue
		}
		single, ok := parse(rangeText)
		if !ok {
			return "", false
		}
		parts = append(parts, name(single)+step)
	}
	return strings.Join(parts, ","), true
}

// ParseSchedule parses expression (5 fields) in zone. It does not check the interval: see CheckSchedule.
func ParseSchedule(expression, zone string) (*RoutineSchedule, error) {
	fields := strings.Fields(expression)
	if len(fields) != 5 || len(expression) > 120 {
		return nil, ErrCron
	}
	weekdays, ok := standardWeekdays(fields[4])
	if !ok {
		return nil, ErrCron
	}
	var err error
	s := &RoutineSchedule{}
	if s.minute, err = parseField(fields[0], 0, 59, nil, 0); err != nil {
		return nil, ErrCron
	}
	if s.hour, err = parseField(fields[1], 0, 23, nil, 0); err != nil {
		return nil, ErrCron
	}
	if s.day, err = parseField(fields[2], 1, 31, nil, 0); err != nil {
		return nil, ErrCron
	}
	if s.month, err = parseField(fields[3], 1, 12, monthNames, 1); err != nil {
		return nil, ErrCron
	}
	// The cron crate counts weekdays from Sunday = 1; standardWeekdays gave names only (and * ? with steps).
	if s.weekday, err = parseField(weekdays, 1, 7, dayNames, 1); err != nil {
		return nil, ErrCron
	}
	if s.zone, err = TimeZone(zone); err != nil {
		return nil, err
	}
	return s, nil
}

// CheckSchedule parses and checks that the schedule runs, and never twice within MinIntervalMs.
func CheckSchedule(expression, zone string, nowMs int64) (*RoutineSchedule, error) {
	parsed, err := ParseSchedule(expression, zone)
	if err != nil {
		return nil, err
	}
	var previous *int64
	after := nowMs
	for range checkedRuns {
		next, ok := parsed.NextAfter(after)
		if !ok {
			break
		}
		if previous != nil && next-*previous < MinIntervalMs {
			return nil, ErrTooOften
		}
		previous, after = &next, next
	}
	if previous == nil {
		return nil, ErrNever
	}
	return parsed, nil
}

// NextAfter is the first run strictly after afterMs. A local time that a clock change skips does not happen that
// day; a local time that happens twice (the clock goes back) runs once, at its first occurrence.
func (s *RoutineSchedule) NextAfter(afterMs int64) (int64, bool) {
	after := time.UnixMilli(afterMs).In(s.zone)
	day := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, time.UTC)
	for ; day.Year() <= lastYear; day = day.AddDate(0, 0, 1) {
		if !s.month[int(day.Month())] || !s.day[day.Day()] || !s.weekday[int(day.Weekday())+1] {
			continue
		}
		for hour := 0; hour < 24; hour++ {
			if !s.hour[hour] {
				continue
			}
			for minute := 0; minute < 60; minute++ {
				if !s.minute[minute] {
					continue
				}
				local := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, s.zone)
				// A skipped local time is moved by Go: it does not happen that day.
				if local.Hour() != hour || local.Minute() != minute || local.Day() != day.Day() {
					continue
				}
				// A repeated local time: its first occurrence.
				if earlier := local.Add(-time.Hour); earlier.Hour() == hour && earlier.Minute() == minute &&
					earlier.Day() == day.Day() {
					local = earlier
				}
				if local.UnixMilli() > afterMs {
					return local.UnixMilli(), true
				}
			}
		}
	}
	return 0, false
}

// LocalTime is ms as a person reads it in zone: `Wed 11 Nov 2026, 17:00 (Europe/Berlin)`.
func LocalTime(ms int64, zone string) string {
	t := time.UnixMilli(ms)
	if location, err := TimeZone(zone); err == nil {
		return t.In(location).Format("Mon 2 Jan 2006, 15:04") + " (" + zone + ")"
	}
	return t.UTC().Format("Mon 2 Jan 2006, 15:04") + " (UTC)"
}

// ParseTime is a time that a person or the agent wrote: RFC 3339 with an offset, or a local time without one in
// zone. A local time that a clock change skips is refused; one that happens twice means the first.
func ParseTime(text, zone string) (int64, error) {
	text = strings.TrimSpace(text)
	if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return parsed.UnixMilli(), nil
	}
	location, err := TimeZone(zone)
	if err != nil {
		return 0, err
	}
	var local time.Time
	found := false
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			local, found = parsed, true
			break
		}
	}
	if !found {
		return 0, errors.New("The time must look like 2026-11-11T17:00 (local) or 2026-11-11T15:00:00Z.")
	}
	in := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), 0, location)
	if in.Hour() != local.Hour() || in.Minute() != local.Minute() || in.Day() != local.Day() {
		return 0, errors.New("This local time does not exist: the clock skips it.")
	}
	if earlier := in.Add(-time.Hour); earlier.Hour() == local.Hour() && earlier.Minute() == local.Minute() &&
		earlier.Day() == local.Day() {
		in = earlier
	}
	return in.UnixMilli(), nil
}
