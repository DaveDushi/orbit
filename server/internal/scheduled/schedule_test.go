package scheduled

// Tests of schedule.go: the next run of a cron expression and the parsing of written times.

import (
	"errors"
	"testing"
	"time"
)

func ms(text string) int64 {
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		panic(err)
	}
	return parsed.UnixMilli()
}

func utc(value int64) string { return time.UnixMilli(value).UTC().Format(time.RFC3339) }

func next(t *testing.T, cron, zone string, after int64) string {
	t.Helper()
	schedule, err := CheckSchedule(cron, zone, 0)
	if err != nil {
		t.Fatalf("%s: %v", cron, err)
	}
	value, ok := schedule.NextAfter(after)
	if !ok {
		t.Fatalf("%s: never", cron)
	}
	return utc(value)
}

func TestWeekdaysAtNineFollowTheZoneAcrossTheClockChange(t *testing.T) {
	if got := next(t, "0 9 * * 1-5", "Europe/Berlin", ms("2026-10-23T08:00:00Z")); got != "2026-10-26T08:00:00Z" {
		t.Fatal(got)
	}
	if got := next(t, "0 9 * * 1-5", "Europe/Berlin", ms("2026-10-22T06:00:00Z")); got != "2026-10-22T07:00:00Z" {
		t.Fatal(got)
	}
}

func TestWeekdaysCountFromSundayZeroAsInStandardCron(t *testing.T) {
	sunday := ms("2026-11-15T06:00:00Z")
	for cron, want := range map[string]string{"0 9 * * 1-5": "2026-11-16T09:00:00Z", "0 9 * * MON-FRI": "2026-11-16T09:00:00Z",
		"0 9 * * 0": "2026-11-15T09:00:00Z", "0 9 * * 7": "2026-11-15T09:00:00Z", "0 5 * * 5-7": "2026-11-20T05:00:00Z",
		"0 5 * * 1,3": "2026-11-16T05:00:00Z", "0 5 * * 6": "2026-11-21T05:00:00Z"} {
		if got := next(t, cron, "UTC", sunday); got != want {
			t.Errorf("%s: %s, want %s", cron, got, want)
		}
	}
	if got := next(t, "0 9 * * 1-5", "UTC", ms("2026-11-20T10:00:00Z")); got != "2026-11-23T09:00:00Z" {
		t.Fatal(got)
	}
	if _, err := CheckSchedule("0 9 * * 8", "UTC", 0); err == nil {
		t.Fatal("8 is no weekday")
	}
}

func TestASkippedLocalTimeDoesNotRunThatDay(t *testing.T) {
	if got := next(t, "30 2 * * *", "America/New_York", ms("2026-03-07T08:00:00Z")); got != "2026-03-09T06:30:00Z" {
		t.Fatal(got)
	}
}

func TestARepeatedLocalTimeRunsOnce(t *testing.T) {
	schedule, _ := CheckSchedule("30 1 * * *", "America/New_York", 0)
	first, _ := schedule.NextAfter(ms("2026-11-01T00:00:00Z"))
	if utc(first) != "2026-11-01T05:30:00Z" {
		t.Fatal(utc(first))
	}
	if after, _ := schedule.NextAfter(first); utc(after) != "2026-11-02T06:30:00Z" {
		t.Fatal(utc(after))
	}
}

func TestBadSchedulesAreRefusedWithAReason(t *testing.T) {
	for _, c := range []struct {
		cron, zone string
		want       error
	}{{"0 9 * *", "UTC", ErrCron}, {"0 0 9 * * *", "UTC", ErrCron}, {"every day", "UTC", ErrCron},
		{"61 9 * * *", "UTC", ErrCron}, {"0 9 * * *", "Mars/Olympus", ErrTimeZone}, {"*/5 * * * *", "UTC", ErrTooOften},
		{"0,10 9 * * *", "UTC", ErrTooOften}, {"0 9 30 2 *", "UTC", ErrNever}, {"*/15 * * * *", "UTC", nil},
		{"0 9 * * 1-5", "Asia/Jerusalem", nil}} {
		_, err := CheckSchedule(c.cron, c.zone, 0)
		if (c.want == nil) != (err == nil) || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%s %s: %v, want %v", c.cron, c.zone, err, c.want)
		}
	}
	schedule, _ := CheckSchedule("*/15 * * * *", "UTC", 0)
	first, _ := schedule.NextAfter(ms("2026-11-11T10:01:00Z"))
	if second, _ := schedule.NextAfter(first); second-first != MinIntervalMs {
		t.Fatal(second - first)
	}
}

func TestTimesParseWithAnOffsetOrInTheZone(t *testing.T) {
	for text, want := range map[[2]string]string{{"2026-11-11T15:00:00Z", "Asia/Jerusalem"}: "2026-11-11T15:00:00Z",
		{"2026-11-11T17:00", "Asia/Jerusalem"}: "2026-11-11T15:00:00Z", {"2026-07-01 17:00:00", "Asia/Jerusalem"}: "2026-07-01T14:00:00Z",
		{"2026-11-01T01:30", "America/New_York"}: "2026-11-01T05:30:00Z"} {
		if got, err := ParseTime(text[0], text[1]); err != nil || utc(got) != want {
			t.Errorf("%v: %s %v", text, utc(got), err)
		}
	}
	for _, bad := range [][2]string{{"2026-03-08T02:30", "America/New_York"}, {"tomorrow at five", "UTC"},
		{"2026-11-11T17:00", "Nowhere/Land"}} {
		if _, err := ParseTime(bad[0], bad[1]); err == nil {
			t.Errorf("%v is refused", bad)
		}
	}
}
