// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"fmt"
	"strings"
	"time"
)

// LocalDate is a TOML local date: a day with no time and no offset.
type LocalDate struct{ Year, Month, Day int }

// LocalTime is a TOML local time of day, with no date and no offset.
type LocalTime struct{ Hour, Minute, Second, Nanosecond int }

// LocalDateTime is a TOML local date and time, with no offset.
type LocalDateTime struct {
	Date LocalDate
	Time LocalTime
}

func (d LocalDate) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }

func (t LocalTime) String() string {
	s := fmt.Sprintf("%02d:%02d:%02d", t.Hour, t.Minute, t.Second)
	if t.Nanosecond != 0 {
		s += strings.TrimRight(fmt.Sprintf(".%09d", t.Nanosecond), "0")
	}
	return s
}

func (dt LocalDateTime) String() string { return dt.Date.String() + "T" + dt.Time.String() }

// parseDateTime reads a TOML date-time value (RFC 3339, with the date and
// time separated by T, t or one space). It returns a time.Time when there
// is an offset, else a LocalDateTime, LocalDate or LocalTime. ok is false
// when s doesn't look like a date or time at all; err is set when it does
// but isn't a valid one.
func parseDateTime(s string) (v any, ok bool, err error) {
	if len(s) >= 10 && isDigits(s[0:4]) && s[4] == '-' {
		d, err := parseDate(s[:10])
		if err != nil {
			return nil, true, err
		}
		rest := s[10:]
		if rest == "" {
			return d, true, nil
		}
		if rest[0] != 'T' && rest[0] != 't' && rest[0] != ' ' {
			return nil, true, fmt.Errorf("invalid date-time %q", s)
		}
		t, offset, err := parseTimeAndOffset(rest[1:])
		if err != nil {
			return nil, true, fmt.Errorf("invalid date-time %q: %v", s, err)
		}
		if offset == nil {
			return LocalDateTime{Date: d, Time: t}, true, nil
		}
		return time.Date(d.Year, time.Month(d.Month), d.Day, t.Hour, t.Minute, t.Second, t.Nanosecond, offset), true, nil
	}
	if len(s) >= 5 && isDigits(s[0:2]) && s[2] == ':' {
		t, offset, err := parseTimeAndOffset(s)
		if err != nil {
			return nil, true, fmt.Errorf("invalid time %q: %v", s, err)
		}
		if offset != nil {
			return nil, true, fmt.Errorf("a time without a date can't have an offset: %q", s)
		}
		return t, true, nil
	}
	return nil, false, nil
}

func parseDate(s string) (LocalDate, error) {
	if len(s) != 10 || !isDigits(s[0:4]) || s[4] != '-' || !isDigits(s[5:7]) || s[7] != '-' || !isDigits(s[8:10]) {
		return LocalDate{}, fmt.Errorf("invalid date %q", s)
	}
	d := LocalDate{Year: atoi(s[0:4]), Month: atoi(s[5:7]), Day: atoi(s[8:10])}
	if d.Month < 1 || d.Month > 12 || d.Day < 1 || d.Day > daysIn(d.Year, d.Month) {
		return LocalDate{}, fmt.Errorf("invalid date %q", s)
	}
	return d, nil
}

// parseTimeAndOffset reads HH:MM[:SS[.fraction]][Z|+HH:MM|-HH:MM]; TOML
// 1.1 made the seconds optional. The offset is nil for a local time. Digits
// past nanoseconds are dropped, not rounded, as TOML asks.
func parseTimeAndOffset(s string) (LocalTime, *time.Location, error) {
	if len(s) < 5 || !isDigits(s[0:2]) || s[2] != ':' || !isDigits(s[3:5]) {
		return LocalTime{}, nil, fmt.Errorf("a time needs hours and minutes")
	}
	t := LocalTime{Hour: atoi(s[0:2]), Minute: atoi(s[3:5])}
	rest := s[5:]
	seconds := len(rest) >= 3 && rest[0] == ':' && isDigits(rest[1:3])
	if seconds {
		t.Second = atoi(rest[1:3])
		rest = rest[3:]
	}
	// RFC 3339 allows a leap second (60), but Go's time can't hold one, and
	// ezbx's parser before this one refused it too.
	if t.Hour > 23 || t.Minute > 59 || t.Second > 59 {
		return LocalTime{}, nil, fmt.Errorf("time out of range")
	}
	if strings.HasPrefix(rest, ".") {
		if !seconds {
			return LocalTime{}, nil, fmt.Errorf("a fraction of a second needs the seconds")
		}
		i := 1
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 1 {
			return LocalTime{}, nil, fmt.Errorf("a decimal point needs digits after it")
		}
		frac := rest[1:i]
		if len(frac) > 9 {
			frac = frac[:9]
		}
		frac += strings.Repeat("0", 9-len(frac))
		t.Nanosecond = atoi(frac)
		rest = rest[i:]
	}
	switch {
	case rest == "":
		return t, nil, nil
	case rest == "Z" || rest == "z":
		return t, time.UTC, nil
	case len(rest) == 6 && (rest[0] == '+' || rest[0] == '-') && isDigits(rest[1:3]) && rest[3] == ':' && isDigits(rest[4:6]):
		h, m := atoi(rest[1:3]), atoi(rest[4:6])
		if h > 23 || m > 59 {
			return LocalTime{}, nil, fmt.Errorf("offset out of range")
		}
		secs := h*3600 + m*60
		if rest[0] == '-' {
			secs = -secs
		}
		return t, time.FixedZone("", secs), nil
	}
	return LocalTime{}, nil, fmt.Errorf("unexpected %q after the time", rest)
}

func daysIn(year, month int) int {
	switch month {
	case 2:
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// atoi reads a short run of digits already checked by isDigits.
func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}
