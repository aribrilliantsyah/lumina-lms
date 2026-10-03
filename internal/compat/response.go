package compat

import (
	"fmt"
	"strings"
	"time"
)

// Datetime encodes as Python's str(datetime): "YYYY-MM-DD HH:MM:SS[.ffffff]".
type Datetime time.Time

// Date encodes as "YYYY-MM-DD".
type Date time.Time

// Time encodes a time-of-day duration as "HH:MM:SS[.ffffff]".
type Time time.Duration

func (d Datetime) MarshalJSON() ([]byte, error) {
	return []byte(`"` + FormatDatetime(time.Time(d)) + `"`), nil
}

func (d Date) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(d).Format("2006-01-02") + `"`), nil
}

func (t Time) MarshalJSON() ([]byte, error) {
	return []byte(`"` + FormatTime(time.Duration(t)) + `"`), nil
}

// FormatDatetime formats a timestamp the way Frappe returns it.
func FormatDatetime(t time.Time) string {
	s := t.Format("2006-01-02 15:04:05")
	if us := t.Nanosecond() / 1000; us != 0 {
		s += fmt.Sprintf(".%06d", us)
	}
	return s
}

// FormatTime formats a time-of-day duration as HH:MM:SS[.ffffff].
func FormatTime(d time.Duration) string {
	neg := d < 0
	if neg {
		d = -d
	}
	h := d / time.Hour
	d -= h * time.Hour
	m := d / time.Minute
	d -= m * time.Minute
	s := d / time.Second
	d -= s * time.Second
	out := fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	if us := d / time.Microsecond; us != 0 {
		out += fmt.Sprintf(".%06d", us)
	}
	if neg {
		out = "-" + out
	}
	return out
}

// ParseDatetime accepts the formats the SPA sends.
func ParseDatetime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999", "2006-01-02 15:04:05", "2006-01-02 15:04",
		"2006-01-02T15:04:05.999999Z07:00", "2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05.999999",
		"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid datetime %q", s)
}

// ParseTime parses "HH:MM[:SS[.ffffff]]" into a duration.
func ParseTime(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"15:04:05.999999", "15:04:05", "15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute +
				time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond()), nil
		}
	}
	return 0, fmt.Errorf("invalid time %q", s)
}

// Normalize walks a value and converts raw time.Time values to Datetime so
// handler code can return database rows directly.
func Normalize(v any) any {
	switch x := v.(type) {
	case time.Time:
		return Datetime(x)
	case *time.Time:
		if x == nil {
			return nil
		}
		return Datetime(*x)
	case map[string]any:
		for k, val := range x {
			x[k] = Normalize(val)
		}
		return x
	case []map[string]any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = Normalize(x[i])
		}
		return out
	case []any:
		for i := range x {
			x[i] = Normalize(x[i])
		}
		return x
	}
	if n, ok := v.(interface{ AsMap() map[string]any }); ok {
		return Normalize(n.AsMap())
	}
	if l, ok := v.(interface{ AsMaps() []map[string]any }); ok {
		return Normalize(l.AsMaps())
	}
	return v
}

// FormatDate formats a date as YYYY-MM-DD.
func FormatDate(t time.Time) string { return t.Format("2006-01-02") }

// String renders the value as Frappe does in str().
func (d Datetime) String() string { return FormatDatetime(time.Time(d)) }

// String renders YYYY-MM-DD.
func (d Date) String() string { return FormatDate(time.Time(d)) }

// String renders HH:MM:SS[.ffffff].
func (t Time) String() string { return FormatTime(time.Duration(t)) }
