package paymatch

import (
	"errors"
	"testing"
	"time"
)

func TestParseAmount(t *testing.T) {
	cases := []struct {
		in   string
		want Minor
		hint Hint
	}{
		{"120", 12000, NoHint},
		{"120.5", 12050, NoHint},
		{"₹1,23,456.75", 12345675, NoHint},
		{"Rs. 450.00", 45000, NoHint},
		{"INR 99", 9900, NoHint},
		{"₱1,250.00", 125000, NoHint},
		{"PHP 1,250", 125000, NoHint},
		{"P350.25", 35025, NoHint},
		{"350.25 PHP", 35025, NoHint},
		{"-75.10", -7510, NoHint},
		{"(75.10)", -7510, NoHint},
		{"₹-20", -2000, NoHint},
		{"1,250.00 Cr", 125000, CreditHint},
		{"450.00 DR", 45000, DebitHint},
		{".5", 50, NoHint},
		{"10.500", 1050, NoHint},
		{"1\u00a0000.00", 100000, NoHint},
	}
	for _, c := range cases {
		got, hint, err := ParseAmount(c.in)
		if err != nil {
			t.Errorf("ParseAmount(%q) error %v", c.in, err)
			continue
		}
		if got != c.want || hint != c.hint {
			t.Errorf("ParseAmount(%q) = %d,%v want %d,%v", c.in, got, hint, c.want, c.hint)
		}
	}
}

func TestParseAmountRefuses(t *testing.T) {
	for _, in := range []string{"12.345", "1.250,00", "12,5", "abc", "1.2.3", "Paid", "9999999999999999"} {
		if _, _, err := ParseAmount(in); err == nil {
			t.Errorf("ParseAmount(%q) should fail", in)
		}
	}
	for _, in := range []string{"", "  ", "₹", "PHP"} {
		if _, _, err := ParseAmount(in); !errors.Is(err, ErrNoAmount) {
			t.Errorf("ParseAmount(%q) = %v, want ErrNoAmount", in, err)
		}
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		m    Minor
		c    Currency
		want string
	}{
		{12345675, INR, "₹1,23,456.75"},
		{100000000, INR, "₹10,00,000.00"},
		{99, INR, "₹0.99"},
		{12345675, PHP, "₱123,456.75"},
		{-125000, PHP, "-₱1,250.00"},
		{50000, PHP, "₱500.00"},
	}
	for _, c := range cases {
		if got := Format(c.m, c.c); got != c.want {
			t.Errorf("Format(%d,%s) = %q want %q", c.m, c.c, got, c.want)
		}
	}
	if Decimal(-7510) != "-75.10" || Decimal(5) != "0.05" {
		t.Errorf("Decimal wrong: %s %s", Decimal(-7510), Decimal(5))
	}
}

func TestParseWhen(t *testing.T) {
	at := func(y, m, d, h, min, s int) time.Time {
		return time.Date(y, time.Month(m), d, h, min, s, 0, time.UTC)
	}
	cases := []struct {
		date, clock string
		order       DateOrder
		want        time.Time
		hasTime     bool
	}{
		{"2026-12-01", "", DMY, at(2026, 12, 1, 0, 0, 0), false},
		{"2026-12-01 14:05:33", "", DMY, at(2026, 12, 1, 14, 5, 33), true},
		{"2026-12-01T14:05:33+05:30", "", DMY, at(2026, 12, 1, 14, 5, 33), true},
		{"03/04/2026", "", DMY, at(2026, 4, 3, 0, 0, 0), false},
		{"03/04/2026", "", MDY, at(2026, 3, 4, 0, 0, 0), false},
		{"03-04-26", "09:15", DMY, at(2026, 4, 3, 9, 15, 0), true},
		{"01 Dec 2026", "2:05 PM", MDY, at(2026, 12, 1, 14, 5, 0), true},
		{"Dec 1, 2026 12:30 AM", "", DMY, at(2026, 12, 1, 0, 30, 0), true},
		{"01-Dec-26", "", DMY, at(2026, 12, 1, 0, 0, 0), false},
		{"2026 Sept 15", "", DMY, at(2026, 9, 15, 0, 0, 0), false},
		{"12/01/2026, 11:59:59 pm", "", MDY, at(2026, 12, 1, 23, 59, 59), true},
	}
	for _, c := range cases {
		got, hasTime, err := ParseWhen(c.date, c.clock, c.order)
		if err != nil {
			t.Errorf("ParseWhen(%q,%q) error %v", c.date, c.clock, err)
			continue
		}
		if !got.Equal(c.want) || hasTime != c.hasTime {
			t.Errorf("ParseWhen(%q,%q,%s) = %v,%v want %v,%v", c.date, c.clock, c.order, got, hasTime, c.want, c.hasTime)
		}
	}
	for _, bad := range []string{"", "31/04/2026", "2026-13-01", "Opening balance", "13:00"} {
		if _, _, err := ParseWhen(bad, "", DMY); err == nil {
			t.Errorf("ParseWhen(%q) should fail", bad)
		}
	}
	if _, _, err := ParseWhen("2026-12-01", "25:00", DMY); err == nil {
		t.Error("25:00 should fail")
	}
}

func TestParseStatus(t *testing.T) {
	cases := map[string]Status{
		"":                 Success,
		"SUCCESS":          Success,
		"Completed":        Success,
		"Processed":        Success,
		"Payment received": Success,
		"FAILED":           Failed,
		"Declined":         Failed,
		"Refund failed":    Failed,
		"Pending":          Pending,
		"In progress":      Pending,
		"Deemed approved":  Pending,
		"Reversed":         Reversed,
		"Refunded":         Reversed,
		"Chargeback":       Disputed,
		"Under dispute":    Disputed,
		"weird":            Unknown,
	}
	for in, want := range cases {
		if got := ParseStatus(in); got != want {
			t.Errorf("ParseStatus(%q) = %s want %s", in, got, want)
		}
	}
}
