package evaluation

import (
	"context"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // zone names must resolve on hosts without zoneinfo

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/platform"
)

// systemTimezone ports frappe.utils.get_system_timezone.
func systemTimezone(ctx context.Context, p *platform.Platform) string {
	v, _ := p.Store.SingleValue(ctx, p.Model.DB(ctx), "System Settings", "time_zone")
	if s := document.ToString(v); s != "" {
		return s
	}
	return "Asia/Kolkata"
}

// zone ports lms.lms.utils.get_zone: nil when name is not an IANA zone.
func zone(name string) *time.Location {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return loc
}

func systemLocation(ctx context.Context, p *platform.Platform) *time.Location {
	if loc := zone(systemTimezone(ctx, p)); loc != nil {
		return loc
	}
	return time.Local
}

// nowSystem is frappe.utils.now_datetime(): wall clock in the system timezone.
func nowSystem(ctx context.Context, p *platform.Platform) time.Time {
	return time.Now().In(systemLocation(ctx, p))
}

// formatTimezone ports format_timezone. at is a wall-clock time read in tz (zero = now).
func formatTimezone(tz string, at time.Time) string {
	if tz == "" {
		return ""
	}
	loc := zone(tz)
	if loc == nil {
		return tz
	}
	var moment time.Time
	if at.IsZero() {
		moment = time.Now().In(loc)
	} else {
		moment = time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), 0, loc)
	}
	_, off := moment.Zone()
	total := off / 60
	sign := "+"
	if total < 0 {
		sign = "-"
		total = -total
	}
	return fmt.Sprintf("%s (GMT%s%d:%02d)", tz, sign, total/60, total%60)
}

// wallClock combines a date and a time-of-day in loc.
func wallClock(date time.Time, tod time.Duration, loc *time.Location) time.Time {
	return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc).Add(tod)
}

// convertFromSystem ports convert_from_system_timezone; returns the wall clock in tz.
func convertFromSystem(ctx context.Context, p *platform.Platform, date time.Time, tod time.Duration, tz string) time.Time {
	z := zone(tz)
	sys := zone(systemTimezone(ctx, p))
	if z == nil || sys == nil || z.String() == sys.String() {
		return wallClock(date, tod, time.UTC)
	}
	return wallClock(date, tod, sys).In(z)
}

// timeOf reads a Time field value (compat.Time, string or duration).
func timeOf(v any) (time.Duration, bool) {
	switch x := v.(type) {
	case compat.Time:
		return time.Duration(x), true
	case time.Duration:
		return x, true
	case string:
		d, err := parseClock(x)
		return d, err == nil
	}
	return 0, false
}

// parseClock accepts what frappe.utils.get_time accepts in practice: H:MM[:SS[.ffffff]].
func parseClock(s string) (time.Duration, error) {
	d, err := compat.ParseTime(s)
	if err != nil {
		return 0, err
	}
	if d < 0 || d >= 24*time.Hour {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	return d, nil
}

// dateOf reads a Date field value (compat.Date, time or string).
func dateOf(v any) (time.Time, bool) {
	switch x := v.(type) {
	case compat.Date:
		t := time.Time(x)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true
	case compat.Datetime:
		t := time.Time(x)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true
	case time.Time:
		return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, time.UTC), true
	case string:
		t, err := compat.ParseDatetime(x)
		if err != nil {
			return time.Time{}, false
		}
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true
	}
	return time.Time{}, false
}

// today returns today's date in the system timezone as a UTC midnight.
func today(ctx context.Context, p *platform.Platform) time.Time {
	n := nowSystem(ctx, p)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// sinceMidnight returns the time of day of t.
func sinceMidnight(t time.Time) time.Duration {
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute +
		time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond())
}
