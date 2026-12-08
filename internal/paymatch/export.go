package paymatch

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// Decimal prints an amount as a plain decimal with no sign or grouping, for a
// spreadsheet to read back exactly.
func Decimal(m Minor) string {
	sign := ""
	if m < 0 {
		sign, m = "-", -m
	}
	return fmt.Sprintf("%s%d.%02d", sign, int64(m)/100, int64(m)%100)
}

// WriteReportCSV writes the reconciliation as one sheet: every digital sale
// and every inbound payment of the period, each with what the tool made of it.
func WriteReportCSV(w io.Writer, rep Report) error {
	out := csv.NewWriter(w)
	rows := [][]string{{"kind", "id", "date", "time", "amount", "status", "reference", "counterparty", "class", "paired_with", "matched_by", "flags", "reason_or_note"}}
	clock := func(hasTime bool, s string) string {
		if !hasTime {
			return ""
		}
		return s
	}
	for _, s := range rep.Sales {
		rows = append(rows, []string{"sale", s.ID, string(DayOf(s.At)), clock(s.HasTime, s.At.Format("15:04")), Decimal(s.Amount),
			"", s.Ref, "", "", s.PaymentID, s.MatchedBy, joinFlags(s.Flags), s.Note})
	}
	for _, p := range rep.Payments {
		rows = append(rows, []string{"payment", p.ID, string(DayOf(p.At)), clock(p.HasTime, p.At.Format("15:04")), Decimal(p.Amount),
			string(p.Status), p.Ref, p.Counterparty, string(p.Class), p.SaleID, "", joinFlags(p.Flags), p.Reason})
	}
	for _, r := range rows {
		for i := range r {
			r[i] = safeCell(r[i])
		}
	}
	if err := out.WriteAll(rows); err != nil {
		return err
	}
	return out.Error()
}

func joinFlags(flags []Flag) string {
	parts := make([]string, len(flags))
	for i, f := range flags {
		parts[i] = string(f)
	}
	return strings.Join(parts, " ")
}

// safeCell stops a payer name such as "=HYPERLINK(...)" from running as a
// formula when the export is opened in a spreadsheet.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		if _, _, err := ParseAmount(s); err == nil && s[0] == '-' {
			return s // a negative number is a number
		}
		return "'" + s
	}
	return s
}
