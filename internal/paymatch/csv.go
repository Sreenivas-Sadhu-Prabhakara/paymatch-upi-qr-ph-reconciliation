package paymatch

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

// role is what a statement column holds.
type role string

const (
	rDate   role = "date"
	rTime   role = "time"
	rAmount role = "amount"
	rCredit role = "credit"
	rDebit  role = "debit"
	rType   role = "type"
	rStatus role = "status"
	rRef    role = "ref"
	rParty  role = "counterparty"
	rNote   role = "note"
	rMethod role = "method"
)

// synonyms are header names seen on Indian bank and UPI app exports and on
// GCash, Maya and Philippine bank exports, compared with case, spaces and
// punctuation removed. Earlier roles and earlier names win, so "Transaction
// Date" is preferred to "Value Date".
var synonyms = []struct {
	role  role
	names []string
}{
	{rDate, []string{"date", "transactiondate", "txndate", "trandate", "datetime", "dateandtime", "datetimeutc", "timestamp", "createdat", "createdon", "paymentdate", "postingdate", "postdate", "valuedate"}},
	{rTime, []string{"time", "transactiontime", "txntime", "trantime", "paymenttime"}},
	{rCredit, []string{"credit", "creditamount", "creditamt", "credits", "deposit", "deposits", "depositamt", "depositamount", "moneyin", "cr", "amountin", "cashin", "received"}},
	{rDebit, []string{"debit", "debitamount", "debitamt", "debits", "withdrawal", "withdrawals", "withdrawalamt", "withdrawalamount", "moneyout", "dr", "amountout", "cashout", "sent"}},
	{rAmount, []string{"amount", "amt", "transactionamount", "txnamount", "tranamount", "amountinr", "amountrs", "amountphp", "amountpeso", "total", "saleamount", "billamount", "grandtotal", "nettotal"}},
	{rType, []string{"type", "transactiontype", "txntype", "trantype", "drcr", "crdr", "direction", "creditdebit", "debitcredit"}},
	{rStatus, []string{"status", "transactionstatus", "txnstatus", "paymentstatus", "state"}},
	{rRef, []string{"utr", "utrno", "utrnumber", "rrn", "upirefno", "upireference", "upirefid", "upitransactionid", "upitxnid", "referenceno", "refno", "reference", "referencenumber", "refnumber", "referenceid", "transactionid", "txnid", "transactionref", "transactionreference", "chqrefno", "chequerefno", "chqno", "receiptno", "invoiceno", "billno", "orderid"}},
	{rParty, []string{"payer", "payername", "from", "sender", "sendername", "fromname", "name", "customer", "customername", "vpa", "upiid", "payervpa", "fromaccount", "counterparty", "paidby", "receivedfrom", "mobilenumber", "mobileno", "accountname"}},
	{rNote, []string{"note", "notes", "remarks", "remark", "message", "description", "narration", "particulars", "details", "purpose", "item", "items"}},
	{rMethod, []string{"method", "mode", "paymentmode", "paymentmethod", "paymenttype", "tender", "paidvia", "payment"}},
}

func normHeader(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Mapping is which column was read as what, reported back so the owner can
// see that "Narration" went to the note and "UTR No" to the reference.
type Mapping map[string]string

func mapColumns(header []string) (map[role]int, Mapping) {
	cols := map[role]int{}
	taken := map[int]bool{}
	mapping := Mapping{}
	for _, syn := range synonyms {
		for _, name := range syn.names {
			if _, done := cols[syn.role]; done {
				break
			}
			for i, h := range header {
				if !taken[i] && normHeader(h) == name {
					cols[syn.role], taken[i] = i, true
					mapping[string(syn.role)] = strings.TrimSpace(h)
					break
				}
			}
		}
	}
	return cols, mapping
}

// readTable reads CSV, or semicolon- or tab-separated text, finds the header
// row — banks often print the account holder and period above it — and returns
// the column roles and the data rows below it.
func readTable(r io.Reader, required func(map[role]int) bool) (map[role]int, Mapping, []record, error) {
	raw, err := io.ReadAll(bufio.NewReader(r))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("could not read the file: %w", err)
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if strings.TrimSpace(text) == "" {
		return nil, nil, nil, errors.New("the file is empty")
	}
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = sniffDelimiter(text)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	var records []record
	for {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, nil, fmt.Errorf("the file is not readable as CSV: %w", err)
		}
		line, _ := reader.FieldPos(0)
		records = append(records, record{line: line, fields: fields})
	}
	for i, rec := range records {
		if i >= 40 {
			break
		}
		cols, mapping := mapColumns(rec.fields)
		if required(cols) {
			return cols, mapping, records[i+1:], nil
		}
	}
	return nil, nil, nil, errors.New("no header row found: the file needs a date column and an amount column (or credit and debit columns) in its first 40 lines")
}

// record is one row of the file and the line it started on, so a warning can
// name the line the owner will find in their spreadsheet.
type record struct {
	line   int
	fields []string
}

func sniffDelimiter(text string) rune {
	best, bestCount := ',', 0
	lines := strings.SplitN(text, "\n", 41)
	for _, d := range []rune{',', ';', '\t', '|'} {
		count := 0
		for _, line := range lines {
			count += strings.Count(line, string(d))
		}
		if count > bestCount {
			best, bestCount = d, count
		}
	}
	return best
}

func cell(rec []string, cols map[role]int, r role) string {
	i, ok := cols[r]
	if !ok || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

// ImportReport is what a statement or sales import found.
type ImportReport struct {
	Rows     int      `json:"rows"`
	Mapping  Mapping  `json:"mapping"`
	Warnings []string `json:"warnings"`
}

// maxWarnings keeps a statement full of footer lines from burying the useful
// warnings.
const maxWarnings = 25

func (rep *ImportReport) warn(line int, format string, args ...any) {
	if len(rep.Warnings) == maxWarnings {
		rep.Warnings = append(rep.Warnings, "further warnings not shown")
	}
	if len(rep.Warnings) > maxWarnings {
		return
	}
	rep.Warnings = append(rep.Warnings, fmt.Sprintf("line %d: %s", line, fmt.Sprintf(format, args...)))
}

// ReadStatement reads a UPI app, wallet or bank statement export. A row that
// cannot be read — a balance line, a totals footer — is skipped with a
// warning naming its line rather than refusing the whole file.
func ReadStatement(r io.Reader, source string, order DateOrder) ([]Payment, ImportReport, error) {
	cols, mapping, rows, err := readTable(r, func(c map[role]int) bool {
		_, d := c[rDate]
		_, a := c[rAmount]
		_, cr := c[rCredit]
		return d && (a || cr)
	})
	rep := ImportReport{Mapping: mapping, Warnings: []string{}}
	if err != nil {
		return nil, rep, err
	}
	var out []Payment
	for _, row := range rows {
		line, rec := row.line, row.fields
		if blank(rec) {
			continue
		}
		at, hasTime, err := ParseWhen(cell(rec, cols, rDate), cell(rec, cols, rTime), order)
		if err != nil {
			rep.warn(line, "skipped, %v", err)
			continue
		}
		amount, dir, err := rowAmount(rec, cols)
		if err != nil {
			rep.warn(line, "skipped, %v", err)
			continue
		}
		p := Payment{
			At: at, HasTime: hasTime, Amount: amount, Direction: dir,
			RawStatus:    cell(rec, cols, rStatus),
			Ref:          cell(rec, cols, rRef),
			Counterparty: cell(rec, cols, rParty),
			Note:         cell(rec, cols, rNote),
			Source:       source,
		}
		p.Status = ParseStatus(p.RawStatus)
		fillFromNarration(&p)
		if p.Status == Unknown {
			rep.warn(line, "status %q is not one this tool recognises; it is treated as not received until you check it", p.RawStatus)
		}
		out = append(out, p)
	}
	rep.Rows = len(out)
	if len(out) == 0 {
		return nil, rep, errors.New("no payment rows could be read below the header")
	}
	return out, rep, nil
}

func blank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// rowAmount works out the amount and which way it went. Separate credit and
// debit columns settle it; otherwise a type column, then a Cr/Dr on the
// amount, then its sign. An amount with none of those is an inflow: a
// "payments received" export from a UPI or wallet merchant app lists only
// money in.
func rowAmount(rec []string, cols map[role]int) (Minor, Direction, error) {
	if _, ok := cols[rCredit]; ok {
		credit, _, errC := ParseAmount(cell(rec, cols, rCredit))
		debit, _, errD := ParseAmount(cell(rec, cols, rDebit))
		switch {
		case errC == nil && credit != 0:
			return abs(credit), In, nil
		case errD == nil && debit != 0:
			return abs(debit), Out, nil
		case errC != nil && !errors.Is(errC, ErrNoAmount):
			return 0, "", errC
		case errD != nil && !errors.Is(errD, ErrNoAmount):
			return 0, "", errD
		}
		if _, ok := cols[rAmount]; !ok {
			return 0, "", errors.New("no credit or debit amount")
		}
	}
	amount, hint, err := ParseAmount(cell(rec, cols, rAmount))
	if err != nil {
		if errors.Is(err, ErrNoAmount) {
			return 0, "", errors.New("no amount")
		}
		return 0, "", err
	}
	if amount == 0 {
		return 0, "", errors.New("the amount is zero")
	}
	if dir, ok := parseDirection(cell(rec, cols, rType)); ok {
		return abs(amount), dir, nil
	}
	switch {
	case hint == CreditHint:
		return abs(amount), In, nil
	case hint == DebitHint, amount < 0:
		return abs(amount), Out, nil
	}
	return amount, In, nil
}

func abs(m Minor) Minor {
	if m < 0 {
		return -m
	}
	return m
}

func parseDirection(raw string) (Direction, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "":
		return "", false
	case "cr", "c", "in", "+":
		return In, true
	case "dr", "d", "out", "-":
		return Out, true
	}
	for _, w := range []string{"credit", "receiv", "deposit", "incoming", "cash in", "cash-in", "money in", "collect", "refund"} {
		if strings.Contains(s, w) {
			return In, true
		}
	}
	for _, w := range []string{"debit", "sent", "send", "withdraw", "outgoing", "cash out", "cash-out", "money out", "transfer to", "paid to", "purchase", "bills"} {
		if strings.Contains(s, w) {
			return Out, true
		}
	}
	return "", false
}

var twelveDigits = regexp.MustCompile(`^\d{12}$`)

// fillFromNarration recovers the UPI reference and the payer's name from a
// bank narration when the statement has no columns for them, as in
// "UPI/CR/412345678901/RAMESH K/SBIN/ramesh@okaxis/Payment" or
// "UPI-RAMESH K-ramesh@okaxis-SBIN0001234-412345678901-tea".
//
// shortcut: banks lay narrations out differently; this reads the common
// slash and hyphen layouts and the 12-digit UPI reference, and leaves the
// fields empty when it cannot. Add a bank's layout here when one is missed.
func fillFromNarration(p *Payment) {
	if p.Ref != "" && p.Counterparty != "" {
		return
	}
	note := strings.TrimSpace(p.Note)
	if len(note) < 4 || !strings.EqualFold(note[:3], "UPI") {
		return
	}
	sep := "/"
	if !strings.Contains(note, "/") {
		sep = "-"
	}
	tokens := strings.Split(note, sep)
	for _, t := range tokens[1:] {
		t = strings.TrimSpace(t)
		if p.Ref == "" && twelveDigits.MatchString(t) {
			p.Ref = t
		}
	}
	if p.Counterparty != "" {
		return
	}
	for _, t := range tokens[1:] {
		t = strings.TrimSpace(t)
		switch strings.ToUpper(t) {
		case "", "CR", "DR", "P2A", "P2M", "P2P", "REV":
			continue
		}
		if hasLetter(t) && !strings.Contains(t, "@") {
			p.Counterparty = t
			return
		}
	}
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// ReadSales reads the day's sales as a till, a POS or a spreadsheet exports
// them: a date (and time), an amount, and optionally a payment method, a
// reference and a note. With no method column every row is a digital sale.
// A row paid by card or cheque is left out, because it will never appear on
// a UPI or wallet statement.
func ReadSales(r io.Reader, order DateOrder) ([]Sale, ImportReport, error) {
	cols, mapping, rows, err := readTable(r, func(c map[role]int) bool {
		_, d := c[rDate]
		_, a := c[rAmount]
		return d && a
	})
	rep := ImportReport{Mapping: mapping, Warnings: []string{}}
	if err != nil {
		return nil, rep, err
	}
	var out []Sale
	for _, row := range rows {
		line, rec := row.line, row.fields
		if blank(rec) {
			continue
		}
		at, hasTime, err := ParseWhen(cell(rec, cols, rDate), cell(rec, cols, rTime), order)
		if err != nil {
			rep.warn(line, "skipped, %v", err)
			continue
		}
		amount, _, err := ParseAmount(cell(rec, cols, rAmount))
		if err != nil || amount <= 0 {
			rep.warn(line, "skipped, no amount above zero")
			continue
		}
		method, ok := ParseMethod(cell(rec, cols, rMethod))
		if !ok {
			rep.warn(line, "skipped, paid by %q, which is not cash and not UPI or an e-wallet", cell(rec, cols, rMethod))
			continue
		}
		out = append(out, Sale{
			At: at, HasTime: hasTime, Amount: amount, Method: method,
			Ref: cell(rec, cols, rRef), Note: cell(rec, cols, rNote),
		})
	}
	rep.Rows = len(out)
	if len(out) == 0 {
		return nil, rep, errors.New("no sale rows could be read below the header")
	}
	return out, rep, nil
}

// ParseMethod reads a payment method as a till records it.
func ParseMethod(raw string) (Method, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return Digital, true
	}
	if strings.Contains(s, "cash") && !strings.Contains(s, "gcash") {
		return Cash, true
	}
	for _, w := range []string{"card", "cheque", "check", "credit", "utang", "udhar", "voucher"} {
		if strings.Contains(s, w) {
			return "", false
		}
	}
	return Digital, true
}
