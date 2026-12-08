package paymatch

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Flag is one thing the reconciliation found about a payment or a sale.
type Flag string

const (
	FlagFailed        Flag = "failed"                  // no money moved
	FlagPending       Flag = "pending"                 // not final yet
	FlagPendingStuck  Flag = "pending-overdue"         // pending past your follow-up days
	FlagUnknownStatus Flag = "unknown-status"          // a status word the tool did not recognise
	FlagSuperseded    Flag = "superseded"              // an earlier pending or failed row of a payment that later settled
	FlagDuplicate     Flag = "duplicate-settlement"    // the same reference credited more than once
	FlagReversed      Flag = "reversed"                // came in, then went back
	FlagDisputed      Flag = "disputed"                // received, but under complaint or chargeback
	FlagDoublePay     Flag = "possible-double-payment" // same payer, same amount, minutes apart, no second sale
	FlagAmountDiffers Flag = "amount-differs"          // matched by reference, but the amounts disagree
	FlagNoPayment     Flag = "no-payment"              // a digital sale with nothing on the statement
	FlagFailedAttempt Flag = "failed-attempt"          // a digital sale whose only payment failed or is pending
	FlagUnexplained   Flag = "unexplained"             // money in with no sale and no rule
)

// Severity orders the exceptions list: money missing first.
type Severity string

const (
	Bad  Severity = "bad"
	Warn Severity = "warn"
	Info Severity = "info"
)

// PaymentLine is one inbound statement row with the tool's reading of it.
type PaymentLine struct {
	Payment
	Received bool   `json:"received"` // counts as money in the account
	Class    Class  `json:"class"`
	Reason   string `json:"reason"`
	Flags    []Flag `json:"flags"`
	SaleID   string `json:"saleId,omitempty"`
}

// SaleLine is one digital sale with the payment it was paired with, if any.
type SaleLine struct {
	Sale
	PaymentID    string `json:"paymentId,omitempty"`
	MatchedBy    string `json:"matchedBy,omitempty"` // "reference", "amount and time" or "amount, same day"
	MinutesApart int    `json:"minutesApart"`        // -1 when either side had no time of day
	Difference   Minor  `json:"difference"`          // sale minus payment, when matched by reference
	AttemptID    string `json:"attemptId,omitempty"` // the failed or pending payment that looks like this sale's
	Flags        []Flag `json:"flags"`
}

// Exception is one line on the list the owner works through.
type Exception struct {
	Severity  Severity `json:"severity"`
	Kind      Flag     `json:"kind"`
	At        string   `json:"at"`
	Amount    Minor    `json:"amount"`
	PaymentID string   `json:"paymentId,omitempty"`
	SaleID    string   `json:"saleId,omitempty"`
	Message   string   `json:"message"`
}

// Totals are the period's headline figures, all in minor units.
type Totals struct {
	CashSales          Minor `json:"cashSales"`
	DigitalSales       Minor `json:"digitalSales"`
	DigitalSalesCount  int   `json:"digitalSalesCount"`
	MatchedSales       Minor `json:"matchedSales"`
	MatchedCount       int   `json:"matchedCount"`
	UnpaidSales        Minor `json:"unpaidSales"` // digital sales with no settled payment
	UnpaidCount        int   `json:"unpaidCount"`
	ShopReceived       Minor `json:"shopReceived"` // settled inflows that are the shop's
	Personal           Minor `json:"personal"`
	Unexplained        Minor `json:"unexplained"`
	Failed             Minor `json:"failed"`
	Pending            Minor `json:"pending"`
	Reversed           Minor `json:"reversed"`
	Disputed           Minor `json:"disputed"`
	DuplicateCredits   Minor `json:"duplicateCredits"`
	Outflows           Minor `json:"outflows"`
	ExpectedCashInHand Minor `json:"expectedCashInHand"` // cash sales: what the drawer should hold
}

// DayTotals is one day's line in the period summary.
type DayTotals struct {
	Day          Day   `json:"day"`
	DigitalSales Minor `json:"digitalSales"`
	CashSales    Minor `json:"cashSales"`
	ShopReceived Minor `json:"shopReceived"`
	Personal     Minor `json:"personal"`
	Unexplained  Minor `json:"unexplained"`
	UnpaidSales  Minor `json:"unpaidSales"`
	Exceptions   int   `json:"exceptions"`
}

// Report is the whole reconciliation of a period.
type Report struct {
	From       Day           `json:"from"`
	To         Day           `json:"to"`
	AsOf       Day           `json:"asOf"`
	Currency   Currency      `json:"currency"`
	Totals     Totals        `json:"totals"`
	Days       []DayTotals   `json:"days"`
	Payments   []PaymentLine `json:"payments"`
	Sales      []SaleLine    `json:"sales"`
	Exceptions []Exception   `json:"exceptions"`
}

// Reconcile works through the period from..to inclusive, as it stands on
// asOf (which only matters for how long a pending payment has waited).
//
// The order of the work is the order of the questions:
//  1. Which inflows actually settled? Rows sharing a reference are read as one
//     transaction's history: a pending row and a success row for the same
//     reference are one payment, not two; a reversal takes it back; a second
//     success is a duplicate settlement, not a second sale.
//  2. Which settled inflow pays for which digital sale? First by the reference
//     the shop noted, then by equal amount nearest in time.
//  3. What is everything else? A settled inflow with no sale is personal if a
//     rule or the owner says so, and otherwise unexplained. A sale with no
//     settled payment is either a failed attempt or simply unpaid.
func Reconcile(b *Book, from, to, asOf Day) Report {
	if to < from {
		from, to = to, from
	}
	st := b.Settings
	rep := Report{From: from, To: to, AsOf: asOf, Currency: st.Currency,
		Payments: []PaymentLine{}, Sales: []SaleLine{}, Exceptions: []Exception{}, Days: []DayTotals{}}
	inRange := func(t time.Time) bool { d := DayOf(t); return d >= from && d <= to }

	// Reference groups are built over the whole book, so a reversal posted the
	// day after the period still undoes a payment inside it.
	groups := map[string][]Payment{}
	for _, p := range b.Payments {
		if r := normRef(p.Ref); r != "" {
			groups[r] = append(groups[r], p)
		}
	}

	// ---- 1. which inflows settled ----
	lines := []PaymentLine{}
	successSeen := map[string]int{}
	for _, p := range b.Payments {
		if !inRange(p.At) {
			continue
		}
		if p.Direction == Out {
			if p.Status == Success && !reversesAnInflow(p, groups) {
				rep.Totals.Outflows += p.Amount
			}
			continue
		}
		line := PaymentLine{Payment: p, Flags: []Flag{}}
		ref := normRef(p.Ref)
		group := groups[ref]
		if ref == "" {
			group = []Payment{p}
		}
		o := groupOutcome(group)

		switch p.Status {
		case Success, Disputed:
			if p.Status == Disputed && o.successes > 0 {
				// The dispute is news about the success row, not a second payment.
				line.Flags = append(line.Flags, FlagSuperseded)
				line.Reason = "a later status of a payment listed separately"
				break
			}
			n := successSeen[ref]
			if ref != "" {
				successSeen[ref] = n + 1
			}
			// Of a reference's credits, the reversals cancel the last ones;
			// the first that survives is the payment and any other is a
			// duplicate settlement.
			keep := max(o.successes, 1) - o.reversals
			switch {
			case n >= keep:
				line.Flags = append(line.Flags, FlagReversed)
				line.Reason = "the payment was reversed or refunded; the money went back"
			case n > 0:
				line.Flags = append(line.Flags, FlagDuplicate)
				line.Reason = fmt.Sprintf("reference %s is credited more than once on the statement", p.Ref)
			default:
				line.Received = true
				if o.disputed {
					line.Flags = append(line.Flags, FlagDisputed)
				}
			}
		case Reversed:
			if o.successes > 0 {
				line.Flags = append(line.Flags, FlagSuperseded)
				line.Reason = "the reversal of a payment listed separately"
				break
			}
			line.Flags = append(line.Flags, FlagReversed)
			line.Reason = "the payment was reversed or refunded; the money went back"
		case Failed, Pending, Unknown:
			if o.successes > 0 || o.reversals > 0 || o.disputed {
				line.Flags = append(line.Flags, FlagSuperseded)
				line.Reason = "an earlier status of a payment that settled later"
				break
			}
			switch p.Status {
			case Failed:
				line.Flags = append(line.Flags, FlagFailed)
				line.Reason = "the payment failed; no money arrived"
			case Pending:
				line.Flags = append(line.Flags, FlagPending)
				line.Reason = "the payment is still pending"
				if daysBetween(DayOf(p.At), asOf) > st.PendingFollowUpDays {
					line.Flags = append(line.Flags, FlagPendingStuck)
				}
			default:
				line.Flags = append(line.Flags, FlagUnknownStatus)
				line.Reason = fmt.Sprintf("status %q was not recognised; treated as not received", p.RawStatus)
			}
		}
		if !line.Received {
			line.Class = NotReceived
		}
		lines = append(lines, line)
	}

	// ---- 2. match digital sales to settled inflows ----
	var sales []SaleLine
	for _, s := range b.Sales {
		if !inRange(s.At) {
			continue
		}
		if s.Method == Cash {
			rep.Totals.CashSales += s.Amount
			continue
		}
		sales = append(sales, SaleLine{Sale: s, MinutesApart: -1, Flags: []Flag{}})
	}
	candidate := func(i int) bool {
		l := lines[i]
		return l.Received && l.SaleID == "" && b.Overrides[l.ID] != Personal
	}
	pair := func(si, pi int, by string) {
		sales[si].PaymentID, sales[si].MatchedBy = lines[pi].ID, by
		sales[si].MinutesApart = minutesApart(sales[si].Sale, lines[pi].Payment)
		lines[pi].SaleID = sales[si].ID
	}

	// 2a. by the reference the shop noted (the last few digits are enough).
	for si := range sales {
		want := normRef(sales[si].Ref)
		if len(want) < 4 {
			continue
		}
		best, attempt := -1, -1
		for pi := range lines {
			if !strings.HasSuffix(normRef(lines[pi].Ref), want) {
				continue
			}
			if !candidate(pi) {
				if lines[pi].Class == NotReceived && attempt < 0 && !hasFlag(lines[pi].Flags, FlagSuperseded) {
					attempt = pi
				}
				continue
			}
			if best < 0 || betterRefMatch(sales[si].Sale, lines[pi].Payment, lines[best].Payment) {
				best = pi
			}
		}
		if best >= 0 {
			pair(si, best, "reference")
			if d := sales[si].Amount - lines[best].Amount; d != 0 {
				sales[si].Difference = d
				sales[si].Flags = append(sales[si].Flags, FlagAmountDiffers)
			}
		} else if attempt >= 0 {
			sales[si].AttemptID = lines[attempt].ID
		}
	}

	// 2b. by equal amount, nearest in time first.
	window := time.Duration(st.MatchWindowMinutes) * time.Minute
	type cand struct {
		si, pi int
		timed  bool
		gap    time.Duration
	}
	var cands []cand
	for si := range sales {
		if sales[si].PaymentID != "" || sales[si].AttemptID != "" {
			continue
		}
		for pi := range lines {
			if !candidate(pi) || lines[pi].Amount != sales[si].Amount {
				continue
			}
			s, p := sales[si].Sale, lines[pi].Payment
			if s.HasTime && p.HasTime {
				gap := absDuration(p.At.Sub(s.At))
				if gap <= window {
					cands = append(cands, cand{si, pi, true, gap})
				}
			} else if DayOf(s.At) == DayOf(p.At) {
				cands = append(cands, cand{si, pi, false, 0})
			}
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, c := cands[i], cands[j]
		if a.timed != c.timed {
			return a.timed
		}
		if a.gap != c.gap {
			return a.gap < c.gap
		}
		if !sales[a.si].At.Equal(sales[c.si].At) {
			return sales[a.si].At.Before(sales[c.si].At)
		}
		return lines[a.pi].At.Before(lines[c.pi].At)
	})
	for _, c := range cands {
		if sales[c.si].PaymentID != "" || lines[c.pi].SaleID != "" {
			continue
		}
		by := "amount and time"
		if !c.timed {
			by = "amount, same day"
		}
		pair(c.si, c.pi, by)
	}

	// 2c. an unpaid sale that looks like a failed or pending attempt.
	for si := range sales {
		if sales[si].PaymentID != "" {
			continue
		}
		if sales[si].AttemptID == "" {
			for pi := range lines {
				l := lines[pi]
				if l.Class != NotReceived || l.Amount != sales[si].Amount || hasFlag(l.Flags, FlagSuperseded) || attemptTaken(sales, l.ID) {
					continue
				}
				if (l.HasTime && sales[si].HasTime && absDuration(l.At.Sub(sales[si].At)) <= window) ||
					((!l.HasTime || !sales[si].HasTime) && DayOf(l.At) == DayOf(sales[si].At)) {
					sales[si].AttemptID = l.ID
					break
				}
			}
		}
		if sales[si].AttemptID != "" {
			sales[si].Flags = append(sales[si].Flags, FlagFailedAttempt)
		} else {
			sales[si].Flags = append(sales[si].Flags, FlagNoPayment)
		}
	}

	// ---- 3. classify what settled ----
	for i := range lines {
		l := &lines[i]
		if !l.Received {
			continue
		}
		switch {
		case b.Overrides[l.ID] == Personal:
			l.Class, l.Reason = Personal, "marked personal by you"
		case l.SaleID != "":
			l.Class, l.Reason = Shop, "pays for sale "+l.SaleID
		case b.Overrides[l.ID] == Shop:
			l.Class, l.Reason = Shop, "marked shop by you"
		default:
			if why, ok := personalByRule(l.Payment, st); ok {
				l.Class, l.Reason = Personal, why
			} else {
				l.Class, l.Reason = Unexplained, "settled, but matches no sale and no personal rule"
				l.Flags = append(l.Flags, FlagUnexplained)
			}
		}
	}
	flagDoublePayments(lines, time.Duration(st.DoublePayMinutes)*time.Minute)

	// ---- totals, days, exceptions ----
	byID := map[string]int{}
	for i, l := range lines {
		byID[l.ID] = i
	}
	days := map[Day]*DayTotals{}
	day := func(t time.Time) *DayTotals {
		d := DayOf(t)
		if days[d] == nil {
			days[d] = &DayTotals{Day: d}
		}
		return days[d]
	}
	for _, s := range b.Sales {
		if inRange(s.At) && s.Method == Cash {
			day(s.At).CashSales += s.Amount
		}
	}
	t := &rep.Totals
	t.ExpectedCashInHand = t.CashSales
	for _, s := range sales {
		d := day(s.At)
		t.DigitalSales += s.Amount
		t.DigitalSalesCount++
		d.DigitalSales += s.Amount
		if s.PaymentID != "" {
			t.MatchedSales += s.Amount
			t.MatchedCount++
		} else {
			t.UnpaidSales += s.Amount
			t.UnpaidCount++
			d.UnpaidSales += s.Amount
		}
		for _, e := range saleExceptions(s, lines, byID, st.Currency) {
			rep.Exceptions = append(rep.Exceptions, e)
			d.Exceptions++
		}
	}
	for _, l := range lines {
		d := day(l.At)
		switch l.Class {
		case Shop:
			t.ShopReceived += l.Amount
			d.ShopReceived += l.Amount
		case Personal:
			t.Personal += l.Amount
			d.Personal += l.Amount
		case Unexplained:
			t.Unexplained += l.Amount
			d.Unexplained += l.Amount
		}
		switch {
		case hasFlag(l.Flags, FlagSuperseded):
		case hasFlag(l.Flags, FlagFailed):
			t.Failed += l.Amount
		case hasFlag(l.Flags, FlagPending):
			t.Pending += l.Amount
		case hasFlag(l.Flags, FlagReversed):
			t.Reversed += l.Amount
		case hasFlag(l.Flags, FlagDuplicate):
			t.DuplicateCredits += l.Amount
		}
		if hasFlag(l.Flags, FlagDisputed) {
			t.Disputed += l.Amount
		}
		for _, e := range paymentExceptions(l, st, sales) {
			rep.Exceptions = append(rep.Exceptions, e)
			d.Exceptions++
		}
	}
	for _, d := range days {
		rep.Days = append(rep.Days, *d)
	}
	sort.Slice(rep.Days, func(i, j int) bool { return rep.Days[i].Day < rep.Days[j].Day })
	rank := map[Severity]int{Bad: 0, Warn: 1, Info: 2}
	sort.SliceStable(rep.Exceptions, func(i, j int) bool {
		a, c := rep.Exceptions[i], rep.Exceptions[j]
		if rank[a.Severity] != rank[c.Severity] {
			return rank[a.Severity] < rank[c.Severity]
		}
		return a.At < c.At
	})
	rep.Payments = lines
	if sales != nil {
		rep.Sales = sales
	}
	return rep
}

type outcome struct {
	successes int  // credits that say success
	reversals int  // reversed or refunded rows, and debits sending a credit back
	disputed  bool // any row says disputed
}

// groupOutcome reads a reference's rows as one transaction's history.
func groupOutcome(group []Payment) outcome {
	var o outcome
	var credits []Minor
	for _, p := range group {
		if p.Direction == In && (p.Status == Success || p.Status == Reversed || p.Status == Disputed) {
			credits = append(credits, p.Amount)
		}
	}
	for _, p := range group {
		switch {
		case p.Direction == In && p.Status == Success:
			o.successes++
		case p.Status == Reversed:
			o.reversals++
		case p.Status == Disputed:
			o.disputed = true
		case p.Direction == Out && p.Status == Success:
			// A debit carrying a credit's reference and amount is that credit
			// being sent back: a bank's auto-reversal posts this way.
			for _, amount := range credits {
				if amount == p.Amount {
					o.reversals++
					break
				}
			}
		}
	}
	return o
}

func reversesAnInflow(out Payment, groups map[string][]Payment) bool {
	for _, p := range groups[normRef(out.Ref)] {
		if p.Direction == In && p.Amount == out.Amount {
			return true
		}
	}
	return false
}

func hasFlag(flags []Flag, f Flag) bool {
	for _, x := range flags {
		if x == f {
			return true
		}
	}
	return false
}

func attemptTaken(sales []SaleLine, paymentID string) bool {
	for _, s := range sales {
		if s.AttemptID == paymentID {
			return true
		}
	}
	return false
}

// betterRefMatch prefers, among payments whose reference ends with the one the
// shop noted, the one with the same amount, then the one nearest in time.
func betterRefMatch(s Sale, a, b Payment) bool {
	if (a.Amount == s.Amount) != (b.Amount == s.Amount) {
		return a.Amount == s.Amount
	}
	return absDuration(a.At.Sub(s.At)) < absDuration(b.At.Sub(s.At))
}

func minutesApart(s Sale, p Payment) int {
	if !s.HasTime || !p.HasTime {
		return -1
	}
	return int(absDuration(p.At.Sub(s.At)) / time.Minute)
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func daysBetween(a, b Day) int {
	return int(b.Time().Sub(a.Time()).Hours() / 24)
}

// personalByRule applies the owner's personal-money rules to an inflow that
// paid for no sale. A match on the payer list is checked against the payer's
// name or ID; a keyword is checked against the note and the payer.
func personalByRule(p Payment, st Settings) (string, bool) {
	party := strings.ToLower(p.Counterparty)
	for _, who := range st.PersonalPayers {
		w := strings.ToLower(strings.TrimSpace(who))
		if w != "" && strings.Contains(party, w) {
			return fmt.Sprintf("payer matches %q on your personal list", who), true
		}
	}
	text := strings.ToLower(p.Note + " " + p.Counterparty)
	for _, kw := range st.PersonalKeywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k != "" && strings.Contains(text, k) {
			return fmt.Sprintf("note contains %q, one of your personal keywords", kw), true
		}
	}
	return "", false
}

// flagDoublePayments marks a settled inflow that repeats one from the same
// payer for the same amount within minutes, when the two did not both pay
// for a sale. That is a customer who tapped twice, and is owed a refund.
func flagDoublePayments(lines []PaymentLine, within time.Duration) {
	last := map[string]int{}
	for i := range lines {
		l := &lines[i]
		party := strings.ToLower(strings.TrimSpace(l.Counterparty))
		if !l.Received || party == "" || !l.HasTime {
			continue
		}
		key := fmt.Sprintf("%s|%d", party, l.Amount)
		if j, ok := last[key]; ok {
			prev := lines[j]
			if l.At.Sub(prev.At) <= within && (l.SaleID == "" || prev.SaleID == "") && normRef(l.Ref) != normRef(prev.Ref) {
				target := l
				if l.SaleID != "" {
					target = &lines[j]
				}
				if !hasFlag(target.Flags, FlagDoublePay) {
					target.Flags = append(target.Flags, FlagDoublePay)
				}
			}
		}
		last[key] = i
	}
}

func saleExceptions(s SaleLine, lines []PaymentLine, byID map[string]int, c Currency) []Exception {
	at := s.At.Format("2006-01-02 15:04")
	if !s.HasTime {
		at = string(DayOf(s.At))
	}
	var out []Exception
	if hasFlag(s.Flags, FlagFailedAttempt) {
		a := lines[byID[s.AttemptID]]
		state := "failed"
		switch {
		case hasFlag(a.Flags, FlagPending):
			state = "is still pending"
		case hasFlag(a.Flags, FlagReversed):
			state = "was reversed"
		case hasFlag(a.Flags, FlagDuplicate):
			state = "repeats a reference already counted"
		case hasFlag(a.Flags, FlagUnknownStatus):
			state = "has a status this tool does not recognise"
		}
		out = append(out, Exception{Severity: Bad, Kind: FlagFailedAttempt, At: at, Amount: s.Amount, SaleID: s.ID, PaymentID: a.ID,
			Message: fmt.Sprintf("Sale of %s: the only payment that fits it %s (%s). The money has not arrived — ask the customer to pay again, or wait for it to settle.", Format(s.Amount, c), state, describe(a.Payment))})
	}
	if hasFlag(s.Flags, FlagNoPayment) {
		out = append(out, Exception{Severity: Bad, Kind: FlagNoPayment, At: at, Amount: s.Amount, SaleID: s.ID,
			Message: fmt.Sprintf("Sale of %s recorded as digital, but no settled payment on the statement fits it. Check the statement covers this day; a screenshot shown at the counter is not a settled payment.", Format(s.Amount, c))})
	}
	if hasFlag(s.Flags, FlagAmountDiffers) {
		sev, what := Warn, "short"
		if s.Difference < 0 {
			sev, what = Info, "over"
		}
		d := s.Difference
		if d < 0 {
			d = -d
		}
		out = append(out, Exception{Severity: sev, Kind: FlagAmountDiffers, At: at, Amount: d, SaleID: s.ID, PaymentID: s.PaymentID,
			Message: fmt.Sprintf("Sale of %s matched by reference to a payment %s by %s.", Format(s.Amount, c), what, Format(d, c))})
	}
	return out
}

func paymentExceptions(l PaymentLine, st Settings, sales []SaleLine) []Exception {
	c := st.Currency
	at := l.At.Format("2006-01-02 15:04")
	if !l.HasTime {
		at = string(DayOf(l.At))
	}
	ex := func(sev Severity, kind Flag, msg string) Exception {
		return Exception{Severity: sev, Kind: kind, At: at, Amount: l.Amount, PaymentID: l.ID, Message: msg}
	}
	who := describe(l.Payment)
	var out []Exception
	for _, f := range l.Flags {
		switch f {
		case FlagPendingStuck:
			out = append(out, ex(Bad, f, fmt.Sprintf("%s from %s has been pending for more than %d day(s). Raise it with your bank or wallet provider, quoting the reference.", Format(l.Amount, c), who, st.PendingFollowUpDays)))
		case FlagPending:
			if !hasFlag(l.Flags, FlagPendingStuck) {
				out = append(out, ex(Warn, f, fmt.Sprintf("%s from %s is still pending. Do not count it until it settles.", Format(l.Amount, c), who)))
			}
		case FlagFailed:
			if !attemptTaken(sales, l.ID) {
				out = append(out, ex(Info, f, fmt.Sprintf("%s from %s failed; no money arrived and no sale was waiting on it.", Format(l.Amount, c), who)))
			}
		case FlagUnknownStatus:
			out = append(out, ex(Warn, f, fmt.Sprintf("%s from %s has status %q, which this tool does not recognise. It is not counted as received.", Format(l.Amount, c), who, l.RawStatus)))
		case FlagDuplicate:
			out = append(out, ex(Warn, f, fmt.Sprintf("%s from %s repeats reference %s already credited. Counted once. If the bank really credited it twice, expect the extra to be reversed; if the export repeated a row, ignore this.", Format(l.Amount, c), who, l.Ref)))
		case FlagReversed:
			out = append(out, ex(Warn, f, fmt.Sprintf("%s from %s came in and went back (reversal or refund). It is not counted as received.", Format(l.Amount, c), who)))
		case FlagDisputed:
			out = append(out, ex(Warn, f, fmt.Sprintf("%s from %s is under dispute. It is counted as received, but it may be taken back.", Format(l.Amount, c), who)))
		case FlagDoublePay:
			out = append(out, ex(Warn, f, fmt.Sprintf("%s from %s repeats a payment of the same amount from the same payer minutes earlier, with only one sale to show for it. The customer may have paid twice and be owed a refund.", Format(l.Amount, c), who)))
		case FlagUnexplained:
			if hasFlag(l.Flags, FlagDoublePay) {
				continue // the double-payment line already says what this is
			}
			out = append(out, ex(Warn, f, fmt.Sprintf("%s from %s settled but matches no sale. Record the sale, or mark it personal so it stays out of the shop's takings.", Format(l.Amount, c), who)))
		}
	}
	return out
}

func describe(p Payment) string {
	who := p.Counterparty
	if who == "" {
		who = "an unnamed payer"
	}
	if p.Ref != "" {
		who += ", ref " + p.Ref
	}
	return who
}
