// Package paymatch reconciles a UPI or e-wallet statement against the sales a
// shop recorded, and sorts every inflow into what the shop earned, what was
// personal money, and what never actually arrived.
//
// Money is held in integer minor units — paise for rupees, centavos for pesos
// — and parsed from text digit by digit. No binary float ever touches an
// amount.
package paymatch

import (
	"errors"
	"fmt"
	"strings"
)

// Minor is an amount in the currency's minor unit: paise or centavos.
type Minor int64

// Currency is the ISO 4217 code of the money on the statement.
type Currency string

const (
	INR Currency = "INR"
	PHP Currency = "PHP"
)

// Symbol is what the interface prints before an amount.
func (c Currency) Symbol() string {
	switch c {
	case INR:
		return "₹"
	case PHP:
		return "₱"
	}
	return string(c) + " "
}

// Format prints an amount the way the owner reads it on a receipt. Rupees use
// the Indian lakh grouping (1,23,456.50); pesos use thousands (123,456.50).
func Format(amount Minor, c Currency) string {
	sign := ""
	if amount < 0 {
		sign = "-"
		amount = -amount
	}
	whole := int64(amount) / 100
	frac := int64(amount) % 100
	digits := fmt.Sprintf("%d", whole)
	return fmt.Sprintf("%s%s%s.%02d", sign, c.Symbol(), group(digits, c == INR), frac)
}

func group(digits string, lakh bool) string {
	if len(digits) <= 3 {
		return digits
	}
	head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
	step := 3
	if lakh {
		step = 2
	}
	var parts []string
	for len(head) > step {
		parts = append([]string{head[len(head)-step:]}, parts...)
		head = head[:len(head)-step]
	}
	parts = append([]string{head}, parts...)
	return strings.Join(parts, ",") + "," + tail
}

// Hint is what an amount cell says about direction on its own, as in
// "1,250.00 Cr" or "450.00 DR".
type Hint int

const (
	NoHint Hint = iota
	CreditHint
	DebitHint
)

// ErrNoAmount means the cell was empty or held only a currency sign.
var ErrNoAmount = errors.New("no amount")

// ParseAmount reads an amount as a statement prints it: with or without a
// currency sign (₹, Rs, INR, ₱, PHP), thousands or lakh separators, a leading
// minus or accounting parentheses, and an optional trailing Cr or Dr. At most
// two decimal places are accepted unless the extra places are zeros: a third
// significant decimal is not money and is refused rather than rounded.
func ParseAmount(raw string) (Minor, Hint, error) {
	s := strings.TrimSpace(raw)
	hint := NoHint
	lower := strings.ToLower(s)
	switch {
	case strings.HasSuffix(lower, "cr"):
		hint, s = CreditHint, strings.TrimSpace(s[:len(s)-2])
	case strings.HasSuffix(lower, "dr"):
		hint, s = DebitHint, strings.TrimSpace(s[:len(s)-2])
	}

	negative := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		negative, s = true, s[1:len(s)-1]
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "-") {
		negative, s = !negative, s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	s = stripCurrency(strings.TrimSpace(s))
	if strings.HasPrefix(s, "-") { // "₹-120.00"
		negative, s = !negative, s[1:]
	}
	s = strings.NewReplacer(" ", "", "\u00a0", "", "'", "").Replace(s)
	// Separators must group thousands (or lakhs): the digits after the last
	// comma are exactly three. That refuses a decimal comma — "1.250,00" or
	// "12,5" — rather than misreading it a hundred times too small or large.
	if i := strings.LastIndex(s, ","); i >= 0 {
		whole, _, _ := strings.Cut(s[i+1:], ".")
		if len(whole) != 3 {
			return 0, hint, fmt.Errorf("%q does not use commas as thousands separators", raw)
		}
		s = strings.ReplaceAll(s, ",", "")
	}
	if s == "" {
		return 0, hint, ErrNoAmount
	}

	whole, frac, hasDot := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if hasDot {
		frac = strings.TrimRight(frac, "0")
		if len(frac) > 2 {
			return 0, hint, fmt.Errorf("%q has more than two decimal places", raw)
		}
	}
	for len(frac) < 2 {
		frac += "0"
	}
	if len(whole) > 15 {
		return 0, hint, fmt.Errorf("%q is too large to be a payment", raw)
	}
	var value int64
	for _, r := range whole + frac {
		if r < '0' || r > '9' {
			return 0, hint, fmt.Errorf("%q is not an amount", raw)
		}
		value = value*10 + int64(r-'0')
	}
	if negative {
		value = -value
	}
	return Minor(value), hint, nil
}

func stripCurrency(s string) string {
	lower := strings.ToLower(s)
	for _, prefix := range []string{"inr", "php", "rs.", "rs", "₹", "₱", "p"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(s[len(prefix):])
			// "P" alone is only a peso sign when a digit follows it.
			if prefix == "p" && (rest == "" || rest[0] < '0' || rest[0] > '9') {
				continue
			}
			return rest
		}
	}
	for _, suffix := range []string{"inr", "php"} {
		if strings.HasSuffix(lower, suffix) {
			return strings.TrimSpace(s[:len(s)-len(suffix)])
		}
	}
	return s
}
