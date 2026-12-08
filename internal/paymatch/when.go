package paymatch

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DateOrder says how to read an ambiguous slashed date such as 03/04/2026.
// Indian banks print day first; many Philippine exports print month first.
// ISO dates (2026-04-03) and dates with a month name are never ambiguous and
// ignore this setting.
type DateOrder string

const (
	DMY DateOrder = "DMY"
	MDY DateOrder = "MDY"
)

// Day is a calendar date written YYYY-MM-DD.
type Day string

// DayOf is the calendar date of a wall-clock time.
func DayOf(t time.Time) Day { return Day(t.Format("2006-01-02")) }

// ParseDay reads a YYYY-MM-DD date, as the interface sends it.
func ParseDay(s string) (Day, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return "", fmt.Errorf("%q is not a date written YYYY-MM-DD", s)
	}
	return DayOf(t), nil
}

// Time is the day at midnight.
func (d Day) Time() time.Time {
	t, _ := time.Parse("2006-01-02", string(d))
	return t
}

var monthNames = map[string]time.Month{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "sept": 9, "oct": 10, "nov": 11, "dec": 12,
}

// ParseWhen reads the date and, if there is one, the time of a statement row.
// The time may be in the same cell as the date or in a separate one. Times
// are wall-clock times as the statement printed them; no time zone is applied
// because both the statement and the shop's sales are in the shop's own zone.
// The second result is false when no time of day was given.
func ParseWhen(dateCell, timeCell string, order DateOrder) (time.Time, bool, error) {
	dateCell = strings.TrimSpace(dateCell)
	timeCell = strings.TrimSpace(timeCell)
	if dateCell == "" {
		return time.Time{}, false, fmt.Errorf("no date")
	}
	datePart, inlineTime := splitDateTime(dateCell)
	if timeCell == "" {
		timeCell = inlineTime
	}
	y, m, d, err := parseDate(datePart, order)
	if err != nil {
		return time.Time{}, false, err
	}
	if m < 1 || m > 12 || d < 1 || d > 31 || y < 1990 || y > 2200 {
		return time.Time{}, false, fmt.Errorf("%q is not a real date", dateCell)
	}
	day := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if day.Day() != d { // 31 April rolls over in time.Date
		return time.Time{}, false, fmt.Errorf("%q is not a real date", dateCell)
	}
	if timeCell == "" {
		return day, false, nil
	}
	h, min, sec, err := parseClock(timeCell)
	if err != nil {
		return time.Time{}, false, err
	}
	return day.Add(time.Duration(h)*time.Hour + time.Duration(min)*time.Minute + time.Duration(sec)*time.Second), true, nil
}

// splitDateTime separates "2026-12-01 14:05:33", "01/12/2026, 2:05 PM" or
// "2026-12-01T14:05" into a date and a time. A month-name date such as
// "Dec 1, 2026 2:05 PM" is split at the first token that holds a colon.
func splitDateTime(s string) (string, string) {
	if i := strings.IndexByte(s, 'T'); i == 10 && len(s) > 11 {
		return s[:10], s[11:]
	}
	fields := strings.Fields(strings.ReplaceAll(s, ",", " "))
	for i, f := range fields {
		if strings.Contains(f, ":") {
			return strings.Join(fields[:i], " "), strings.Join(fields[i:], " ")
		}
	}
	return s, ""
}

func parseDate(s string, order DateOrder) (y, m, d int, err error) {
	bad := fmt.Errorf("%q is not a date this tool can read", s)
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == '/' || r == '-' || r == '.' || r == ' ' || r == ','
	})
	if len(fields) != 3 {
		return 0, 0, 0, bad
	}
	// A month written as a name: 01 Dec 2026, 01-Dec-26, Dec 1 2026.
	for i, f := range fields {
		month, ok := monthNames[strings.ToLower(trimTo(f, 4))]
		if !ok {
			month, ok = monthNames[strings.ToLower(trimTo(f, 3))]
		}
		if !ok {
			continue
		}
		rest := append(append([]string{}, fields[:i]...), fields[i+1:]...)
		a, errA := strconv.Atoi(rest[0])
		b, errB := strconv.Atoi(rest[1])
		if errA != nil || errB != nil {
			return 0, 0, 0, bad
		}
		if len(rest[0]) == 4 { // 2026 Dec 01
			return a, int(month), b, nil
		}
		return fullYear(b, rest[1]), int(month), a, nil
	}

	nums := make([]int, 3)
	for i, f := range fields {
		n, convErr := strconv.Atoi(f)
		if convErr != nil {
			return 0, 0, 0, bad
		}
		nums[i] = n
	}
	if len(fields[0]) == 4 { // ISO-like: 2026-12-01 or 2026/12/01
		return nums[0], nums[1], nums[2], nil
	}
	year := fullYear(nums[2], fields[2])
	if order == MDY {
		return year, nums[0], nums[1], nil
	}
	return year, nums[1], nums[0], nil
}

func trimTo(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// fullYear turns a two-digit year into this century's; a two-digit year on a
// payment statement is never a 1900s year.
func fullYear(n int, raw string) int {
	if len(raw) <= 2 {
		return 2000 + n
	}
	return n
}

func parseClock(s string) (h, m, sec int, err error) {
	bad := fmt.Errorf("%q is not a time of day", s)
	s = strings.ToLower(strings.TrimSpace(s))
	pm, am := strings.HasSuffix(s, "pm"), strings.HasSuffix(s, "am")
	if pm || am {
		s = strings.TrimSpace(s[:len(s)-2])
	}
	// "14:05:33+05:30", "14:05:33Z", "14:05:33.120": keep the wall clock and
	// whole seconds only.
	if i := strings.IndexAny(s, "+z"); i > 0 {
		s = s[:i]
	}
	s, _, _ = strings.Cut(s, ".")
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, bad
	}
	vals := []int{0, 0, 0}
	for i, p := range parts {
		n, convErr := strconv.Atoi(p)
		if convErr != nil {
			return 0, 0, 0, bad
		}
		vals[i] = n
	}
	h, m, sec = vals[0], vals[1], vals[2]
	if pm || am {
		if h < 1 || h > 12 {
			return 0, 0, 0, bad
		}
		if h == 12 {
			h = 0
		}
		if pm {
			h += 12
		}
	}
	if h > 23 || m > 59 || sec > 59 {
		return 0, 0, 0, bad
	}
	return h, m, sec, nil
}
