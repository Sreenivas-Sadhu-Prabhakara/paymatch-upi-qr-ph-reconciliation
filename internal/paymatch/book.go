package paymatch

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Status is what the statement says happened to a payment.
type Status string

const (
	Success  Status = "success"  // the money is in the account
	Pending  Status = "pending"  // initiated or processing, not yet final
	Failed   Status = "failed"   // declined, expired or cancelled; no money moved
	Reversed Status = "reversed" // came in, then went back: refund or auto-reversal
	Disputed Status = "disputed" // under complaint or chargeback; may be taken back
	Unknown  Status = "unknown"  // a word this tool does not recognise
)

// ParseStatus maps the many words wallets and banks use onto the six above.
// An empty cell is a success: a plain bank statement lists only posted
// entries and carries no status column at all.
func ParseStatus(raw string) Status {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "ok", "s", "y", "processed", "debited":
		return Success
	case "f", "n":
		return Failed
	case "p":
		return Pending
	}
	for _, rule := range []struct {
		status Status
		words  []string
	}{
		// Order matters: "refund failed" is a failure, "reversal pending" is pending.
		{Failed, []string{"fail", "declin", "reject", "expired", "cancel", "timed out", "timeout", "unsuccessful"}},
		{Pending, []string{"pending", "process", "progress", "initiated", "awaiting", "deemed", "hold", "submitted"}},
		{Disputed, []string{"disput", "chargeback", "charge back", "complaint", "contest"}},
		{Reversed, []string{"revers", "refund", "returned", "reverted", "rollback"}},
		{Success, []string{"success", "complete", "paid", "credited", "received", "settled", "posted", "approved", "done"}},
	} {
		for _, w := range rule.words {
			if strings.Contains(s, w) {
				return rule.status
			}
		}
	}
	return Unknown
}

// Direction is whether money came in to the account or went out of it.
type Direction string

const (
	In  Direction = "in"
	Out Direction = "out"
)

// Payment is one line of an imported UPI, GCash, Maya or bank statement.
type Payment struct {
	ID           string    `json:"id"`
	At           time.Time `json:"at"`
	HasTime      bool      `json:"hasTime"`
	Amount       Minor     `json:"amount"` // always positive; Direction carries the sign
	Direction    Direction `json:"direction"`
	Status       Status    `json:"status"`
	RawStatus    string    `json:"rawStatus,omitempty"`
	Ref          string    `json:"ref,omitempty"` // UTR, RRN or wallet reference number
	Counterparty string    `json:"counterparty,omitempty"`
	Note         string    `json:"note,omitempty"`
	Source       string    `json:"source,omitempty"` // which statement it came from
}

// identity is what makes two statement rows the same transaction, so that
// importing an overlapping statement twice does not double-count it. A
// reference number is the transaction's own identity; without one, the time,
// amount and counterparty have to do.
func (p Payment) identity() string {
	ref := normRef(p.Ref)
	if ref != "" {
		return fmt.Sprintf("r|%s|%s|%d", ref, p.Direction, p.Amount)
	}
	return fmt.Sprintf("t|%s|%s|%d|%s", p.At.Format(time.RFC3339), p.Direction, p.Amount, strings.ToLower(strings.TrimSpace(p.Counterparty)))
}

func normRef(ref string) string {
	return strings.ToUpper(strings.Join(strings.Fields(ref), ""))
}

// Method is how a sale was paid for, as the shop recorded it.
type Method string

const (
	Digital Method = "digital"
	Cash    Method = "cash"
)

// Sale is one sale the shop recorded: from the till, the POS, or the
// notebook. Only digital sales are expected on the statement.
type Sale struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	HasTime bool      `json:"hasTime"`
	Amount  Minor     `json:"amount"`
	Method  Method    `json:"method"`
	Ref     string    `json:"ref,omitempty"` // the reference the customer showed, if noted; the last few digits are enough
	Note    string    `json:"note,omitempty"`
}

// Class is which pile an inflow belongs in.
type Class string

const (
	Shop        Class = "shop"
	Personal    Class = "personal"
	Unexplained Class = "unexplained" // came in, matched no sale, and no rule says personal
	NotReceived Class = "not-received"
)

// Settings are the owner's own parameters. Every one of them is editable;
// none is a regulatory figure.
type Settings struct {
	Business  string    `json:"business"`
	Market    string    `json:"market"` // IN or PH
	Currency  Currency  `json:"currency"`
	DateOrder DateOrder `json:"dateOrder"`
	// MatchWindowMinutes is how far apart a sale and a payment of the same
	// amount may be and still be paired.
	MatchWindowMinutes int `json:"matchWindowMinutes"`
	// DoublePayMinutes is how close two equal payments from the same payer
	// must be to look like a customer paying twice.
	DoublePayMinutes int `json:"doublePayMinutes"`
	// PendingFollowUpDays is how long a pending payment may sit before the
	// tool tells you to chase it. Set it from your provider's published
	// turnaround time; check current rules.
	PendingFollowUpDays int `json:"pendingFollowUpDays"`
	// PersonalPayers are names, UPI IDs, phone numbers or account numbers
	// whose money is the owner's own: family, a second account, a salary.
	PersonalPayers []string `json:"personalPayers"`
	// PersonalKeywords mark an inflow personal when its note contains them.
	PersonalKeywords []string `json:"personalKeywords"`
}

// Defaults for a market. The windows are this tool's conventions.
func DefaultSettings(market string) Settings {
	s := Settings{
		Market:              "IN",
		Currency:            INR,
		DateOrder:           DMY,
		MatchWindowMinutes:  30,
		DoublePayMinutes:    10,
		PendingFollowUpDays: 1,
		PersonalPayers:      []string{},
		PersonalKeywords:    []string{"self transfer", "own account", "salary", "loan", "rent", "family"},
	}
	if strings.EqualFold(market, "PH") {
		s.Market, s.Currency, s.DateOrder = "PH", PHP, MDY
		s.PersonalKeywords = append(s.PersonalKeywords, "padala", "allowance")
	}
	return s
}

// Validate refuses settings the matcher cannot work with.
func (s Settings) Validate() error {
	switch {
	case s.Market != "IN" && s.Market != "PH":
		return errors.New("market must be IN or PH")
	case s.Currency != INR && s.Currency != PHP:
		return errors.New("currency must be INR or PHP")
	case s.DateOrder != DMY && s.DateOrder != MDY:
		return errors.New("date order must be DMY or MDY")
	case s.MatchWindowMinutes < 0 || s.MatchWindowMinutes > 24*60:
		return errors.New("the match window must be between 0 and 1440 minutes")
	case s.DoublePayMinutes < 0 || s.DoublePayMinutes > 24*60:
		return errors.New("the double-payment window must be between 0 and 1440 minutes")
	case s.PendingFollowUpDays < 0 || s.PendingFollowUpDays > 365:
		return errors.New("the pending follow-up must be between 0 and 365 days")
	}
	return nil
}

// Book is everything the tool keeps: the statements, the sales, the owner's
// decisions about individual inflows, and the settings.
type Book struct {
	Settings  Settings         `json:"settings"`
	Payments  []Payment        `json:"payments"`
	Sales     []Sale           `json:"sales"`
	Overrides map[string]Class `json:"overrides"` // payment ID -> shop or personal, set by hand
	NextID    int              `json:"nextId"`
}

// New is an empty book for India; the owner switches market in settings.
func New() *Book {
	b := &Book{Settings: DefaultSettings("IN")}
	b.Normalise()
	return b
}

// Normalise fills anything a hand-edited or older data file left empty.
func (b *Book) Normalise() {
	if b.Settings.Market == "" {
		b.Settings = DefaultSettings("IN")
	}
	if b.Settings.PersonalPayers == nil {
		b.Settings.PersonalPayers = []string{}
	}
	if b.Settings.PersonalKeywords == nil {
		b.Settings.PersonalKeywords = []string{}
	}
	if b.Payments == nil {
		b.Payments = []Payment{}
	}
	if b.Sales == nil {
		b.Sales = []Sale{}
	}
	if b.Overrides == nil {
		b.Overrides = map[string]Class{}
	}
	sort.SliceStable(b.Payments, func(i, j int) bool { return b.Payments[i].At.Before(b.Payments[j].At) })
	sort.SliceStable(b.Sales, func(i, j int) bool { return b.Sales[i].At.Before(b.Sales[j].At) })
}

func (b *Book) newID(prefix string) string {
	b.NextID++
	return fmt.Sprintf("%s%d", prefix, b.NextID)
}

// MergeResult says what an import did.
type MergeResult struct {
	Added   int `json:"added"`
	Updated int `json:"updated"` // same transaction, status moved on (pending -> success)
	Skipped int `json:"skipped"` // already imported
}

// MergePayments adds statement rows, recognising ones already imported.
//
// Rows are compared as a multiset by identity: if the book already holds two
// rows for a reference and the new statement holds two, nothing is added; if
// the new statement holds three, one is. That keeps a real duplicate credit —
// the same reference settled twice in one statement — while making a second
// import of an overlapping statement harmless. Where the same transaction now
// shows a different status, the newer statement wins: a payment that was
// pending yesterday and succeeded today is updated, not added again.
func (b *Book) MergePayments(rows []Payment) MergeResult {
	var out MergeResult
	existing := map[string][]int{}
	for i, p := range b.Payments {
		existing[p.identity()] = append(existing[p.identity()], i)
	}
	used := map[string]int{}
	for _, row := range rows {
		key := row.identity()
		n := used[key]
		used[key] = n + 1
		if n < len(existing[key]) {
			current := &b.Payments[existing[key][n]]
			if current.Status != row.Status {
				current.Status, current.RawStatus = row.Status, row.RawStatus
				if row.HasTime && !current.HasTime {
					current.At, current.HasTime = row.At, true
				}
				out.Updated++
			} else {
				out.Skipped++
			}
			continue
		}
		row.ID = b.newID("p")
		b.Payments = append(b.Payments, row)
		out.Added++
	}
	b.Normalise()
	return out
}

// PutSale adds a sale, or replaces the one with the same ID.
func (b *Book) PutSale(s Sale) (Sale, error) {
	if s.Amount <= 0 {
		return Sale{}, errors.New("a sale needs an amount above zero")
	}
	if s.At.IsZero() {
		return Sale{}, errors.New("a sale needs a date")
	}
	if s.Method != Digital && s.Method != Cash {
		return Sale{}, errors.New("a sale is paid digital or cash")
	}
	s.Ref = strings.TrimSpace(s.Ref)
	s.Note = strings.TrimSpace(s.Note)
	if s.ID == "" {
		s.ID = b.newID("s")
		b.Sales = append(b.Sales, s)
		b.Normalise()
		return s, nil
	}
	for i := range b.Sales {
		if b.Sales[i].ID == s.ID {
			b.Sales[i] = s
			b.Normalise()
			return s, nil
		}
	}
	return Sale{}, fmt.Errorf("no sale %s", s.ID)
}

// AddSales appends imported sales. Sales carry no reliable identity, so an
// import of the same sales twice adds them twice; the interface says so.
func (b *Book) AddSales(rows []Sale) int {
	for _, s := range rows {
		s.ID = b.newID("s")
		b.Sales = append(b.Sales, s)
	}
	b.Normalise()
	return len(rows)
}

// RemoveSale deletes one sale.
func (b *Book) RemoveSale(id string) bool {
	for i := range b.Sales {
		if b.Sales[i].ID == id {
			b.Sales = append(b.Sales[:i], b.Sales[i+1:]...)
			return true
		}
	}
	return false
}

// RemovePayment deletes one statement row and any decision about it.
func (b *Book) RemovePayment(id string) bool {
	for i := range b.Payments {
		if b.Payments[i].ID == id {
			b.Payments = append(b.Payments[:i], b.Payments[i+1:]...)
			delete(b.Overrides, id)
			return true
		}
	}
	return false
}

// RemoveDays deletes every payment and sale dated in [from, to], to start a
// period again from fresh statements.
func (b *Book) RemoveDays(from, to Day) (payments, sales int) {
	keepP := b.Payments[:0]
	for _, p := range b.Payments {
		if d := DayOf(p.At); d >= from && d <= to {
			delete(b.Overrides, p.ID)
			payments++
			continue
		}
		keepP = append(keepP, p)
	}
	b.Payments = keepP
	keepS := b.Sales[:0]
	for _, s := range b.Sales {
		if d := DayOf(s.At); d >= from && d <= to {
			sales++
			continue
		}
		keepS = append(keepS, s)
	}
	b.Sales = keepS
	return payments, sales
}

// SetOverride records the owner's own call on one inflow. An empty class
// clears it and hands the inflow back to the rules.
func (b *Book) SetOverride(paymentID string, c Class) error {
	found := false
	for _, p := range b.Payments {
		if p.ID == paymentID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("no payment %s", paymentID)
	}
	switch c {
	case "":
		delete(b.Overrides, paymentID)
	case Shop, Personal:
		b.Overrides[paymentID] = c
	default:
		return fmt.Errorf("an inflow can be marked shop or personal, not %q", c)
	}
	return nil
}
