package paymatch

import (
	"testing"
	"time"
)

func mustWhen(t *testing.T, s string) time.Time {
	t.Helper()
	at, _, err := ParseWhen(s, "", DMY)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

type fixture struct {
	t *testing.T
	b *Book
}

func newFixture(t *testing.T) *fixture { return &fixture{t: t, b: New()} }

func (f *fixture) pay(when string, amount Minor, status Status, ref, party, note string) {
	f.payDir(when, amount, In, status, ref, party, note)
}

func (f *fixture) payDir(when string, amount Minor, dir Direction, status Status, ref, party, note string) {
	at, hasTime, err := ParseWhen(when, "", DMY)
	if err != nil {
		f.t.Fatal(err)
	}
	f.b.MergePayments([]Payment{{At: at, HasTime: hasTime, Amount: amount, Direction: dir, Status: status, RawStatus: string(status), Ref: ref, Counterparty: party, Note: note}})
}

func (f *fixture) sale(when string, amount Minor, method Method, ref string) string {
	at, hasTime, err := ParseWhen(when, "", DMY)
	if err != nil {
		f.t.Fatal(err)
	}
	s, err := f.b.PutSale(Sale{At: at, HasTime: hasTime, Amount: amount, Method: method, Ref: ref})
	if err != nil {
		f.t.Fatal(err)
	}
	return s.ID
}

func (f *fixture) run() Report {
	return Reconcile(f.b, "2026-12-01", "2026-12-01", "2026-12-01")
}

func paymentByRef(t *testing.T, rep Report, ref string) PaymentLine {
	t.Helper()
	for _, p := range rep.Payments {
		if p.Ref == ref {
			return p
		}
	}
	t.Fatalf("no payment %s", ref)
	return PaymentLine{}
}

func saleByID(t *testing.T, rep Report, id string) SaleLine {
	t.Helper()
	for _, s := range rep.Sales {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no sale %s", id)
	return SaleLine{}
}

func exceptionsOf(rep Report, kind Flag) []Exception {
	var out []Exception
	for _, e := range rep.Exceptions {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// A morning at a tea stall: the worked example in the README.
func TestReconcileWorkedExample(t *testing.T) {
	f := newFixture(t)
	f.b.Settings.PersonalPayers = []string{"sunita"}
	s1 := f.sale("01/12/2026 08:02", 12000, Digital, "")
	s2 := f.sale("01/12/2026 08:15", 4000, Digital, "")
	s3 := f.sale("01/12/2026 08:40", 25000, Digital, "8811") // customer showed a screen; ref noted
	s4 := f.sale("01/12/2026 09:10", 6000, Digital, "")
	s5 := f.sale("01/12/2026 09:30", 3000, Cash, "")

	f.pay("01/12/2026 08:03", 12000, Success, "412300000001", "RAMESH K", "")
	f.pay("01/12/2026 08:16", 4000, Success, "412300000002", "AMIT", "")
	f.pay("01/12/2026 08:17", 4000, Success, "412300000003", "AMIT", "") // tapped twice
	f.pay("01/12/2026 08:41", 25000, Failed, "412300008811", "PRIYA", "")
	f.pay("01/12/2026 10:00", 200000, Success, "412300000005", "SUNITA DEVI", "for home")
	f.pay("01/12/2026 11:00", 15000, Success, "412300000006", "UNKNOWN", "")

	rep := f.run()
	if got := saleByID(t, rep, s1); got.PaymentID == "" || got.MatchedBy != "amount and time" || got.MinutesApart != 1 {
		t.Errorf("s1 %+v", got)
	}
	if got := saleByID(t, rep, s2); got.PaymentID == "" {
		t.Errorf("s2 unmatched")
	}
	if got := saleByID(t, rep, s3); got.PaymentID != "" || !hasFlag(got.Flags, FlagFailedAttempt) {
		t.Errorf("s3 should be a failed attempt: %+v", got)
	}
	if got := saleByID(t, rep, s4); !hasFlag(got.Flags, FlagNoPayment) {
		t.Errorf("s4 should have no payment: %+v", got)
	}
	_ = s5

	if p := paymentByRef(t, rep, "412300000003"); p.Class != Unexplained || !hasFlag(p.Flags, FlagDoublePay) {
		t.Errorf("second tap %+v", p)
	}
	if p := paymentByRef(t, rep, "412300000005"); p.Class != Personal {
		t.Errorf("sunita %+v", p)
	}
	if p := paymentByRef(t, rep, "412300000006"); p.Class != Unexplained {
		t.Errorf("unknown %+v", p)
	}

	tot := rep.Totals
	want := Totals{
		CashSales: 3000, ExpectedCashInHand: 3000,
		DigitalSales: 47000, DigitalSalesCount: 4,
		MatchedSales: 16000, MatchedCount: 2,
		UnpaidSales: 31000, UnpaidCount: 2,
		ShopReceived: 16000, Personal: 200000, Unexplained: 19000,
		Failed: 25000,
	}
	if tot != want {
		t.Errorf("totals\n got %+v\nwant %+v", tot, want)
	}
	if len(rep.Days) != 1 || rep.Days[0].DigitalSales != 47000 || rep.Days[0].CashSales != 3000 {
		t.Errorf("days %+v", rep.Days)
	}
	if rep.Exceptions[0].Severity != Bad {
		t.Errorf("bad exceptions should sort first: %+v", rep.Exceptions[0])
	}
	if len(exceptionsOf(rep, FlagFailed)) != 0 {
		t.Error("a failed payment already explained by a sale should not be listed twice")
	}
}

func TestPendingThenSuccessIsOnePayment(t *testing.T) {
	f := newFixture(t)
	s := f.sale("01/12/2026 10:00", 50000, Digital, "")
	// One wallet export listing both the pending and the settled row.
	f.b.MergePayments([]Payment{
		{At: mustWhen(t, "01/12/2026 10:01"), HasTime: true, Amount: 50000, Direction: In, Status: Pending, Ref: "R1"},
		{At: mustWhen(t, "01/12/2026 10:03"), HasTime: true, Amount: 50000, Direction: In, Status: Success, Ref: "R1"},
	})
	rep := f.run()
	if got := saleByID(t, rep, s); got.PaymentID == "" {
		t.Fatal("sale should match the settled row")
	}
	if rep.Totals.ShopReceived != 50000 || rep.Totals.Pending != 0 {
		t.Errorf("totals %+v", rep.Totals)
	}
	superseded := 0
	for _, p := range rep.Payments {
		if hasFlag(p.Flags, FlagSuperseded) {
			superseded++
		}
	}
	if superseded != 1 || len(rep.Exceptions) != 0 {
		t.Errorf("superseded %d exceptions %+v", superseded, rep.Exceptions)
	}
}

func TestDuplicateSettlementCountedOnce(t *testing.T) {
	f := newFixture(t)
	f.sale("01/12/2026 10:00", 50000, Digital, "")
	f.b.MergePayments([]Payment{
		{At: mustWhen(t, "01/12/2026 10:01"), HasTime: true, Amount: 50000, Direction: In, Status: Success, Ref: "R9"},
		{At: mustWhen(t, "01/12/2026 10:01"), HasTime: true, Amount: 50000, Direction: In, Status: Success, Ref: "R9"},
	})
	rep := f.run()
	if rep.Totals.ShopReceived != 50000 || rep.Totals.DuplicateCredits != 50000 || rep.Totals.Unexplained != 0 {
		t.Errorf("totals %+v", rep.Totals)
	}
	if len(exceptionsOf(rep, FlagDuplicate)) != 1 {
		t.Errorf("exceptions %+v", rep.Exceptions)
	}
}

func TestReversalByStatusAndByDebit(t *testing.T) {
	f := newFixture(t)
	s := f.sale("01/12/2026 10:00", 7000, Digital, "")
	f.pay("01/12/2026 10:01", 7000, Success, "RV1", "A", "")
	// The bank sends it back the next day under the same reference.
	f.payDir("02/12/2026 09:00", 7000, Out, Success, "RV1", "A", "reversal")
	f.pay("01/12/2026 12:00", 9000, Reversed, "RV2", "B", "")

	rep := f.run()
	if got := saleByID(t, rep, s); got.PaymentID != "" {
		t.Errorf("a reversed payment must not pay for a sale: %+v", got)
	}
	if rep.Totals.Reversed != 16000 || rep.Totals.ShopReceived != 0 {
		t.Errorf("totals %+v", rep.Totals)
	}
	two := Reconcile(f.b, "2026-12-02", "2026-12-02", "2026-12-02")
	if two.Totals.Outflows != 0 {
		t.Errorf("the reversal debit is not a business outflow: %+v", two.Totals)
	}
}

func TestDuplicateThenReversalLeavesOne(t *testing.T) {
	f := newFixture(t)
	f.b.MergePayments([]Payment{
		{At: mustWhen(t, "01/12/2026 10:01"), HasTime: true, Amount: 50000, Direction: In, Status: Success, Ref: "D1"},
		{At: mustWhen(t, "01/12/2026 10:01"), HasTime: true, Amount: 50000, Direction: In, Status: Success, Ref: "D1"},
		{At: mustWhen(t, "01/12/2026 15:00"), HasTime: true, Amount: 50000, Direction: Out, Status: Success, Ref: "D1"},
	})
	rep := f.run()
	if rep.Totals.Unexplained != 50000 || rep.Totals.Reversed != 50000 || rep.Totals.DuplicateCredits != 0 {
		t.Errorf("totals %+v", rep.Totals)
	}
}

func TestDisputedIsReceivedButFlagged(t *testing.T) {
	f := newFixture(t)
	s := f.sale("01/12/2026 10:00", 30000, Digital, "")
	f.pay("01/12/2026 10:02", 30000, Success, "DS1", "C", "")
	f.pay("03/12/2026 10:00", 30000, Disputed, "DS1", "C", "")
	rep := f.run()
	if got := saleByID(t, rep, s); got.PaymentID == "" {
		t.Error("disputed money still paid for the sale")
	}
	if rep.Totals.Disputed != 30000 || rep.Totals.ShopReceived != 30000 {
		t.Errorf("totals %+v", rep.Totals)
	}
	if len(exceptionsOf(rep, FlagDisputed)) != 1 {
		t.Errorf("exceptions %+v", rep.Exceptions)
	}
}

func TestPendingOverdue(t *testing.T) {
	f := newFixture(t)
	f.pay("01/12/2026 10:00", 1000, Pending, "PD1", "A", "")
	if rep := Reconcile(f.b, "2026-12-01", "2026-12-01", "2026-12-02"); len(exceptionsOf(rep, FlagPendingStuck)) != 0 || len(exceptionsOf(rep, FlagPending)) != 1 {
		t.Errorf("one day pending is within a 1-day follow-up: %+v", rep.Exceptions)
	}
	rep := Reconcile(f.b, "2026-12-01", "2026-12-01", "2026-12-03")
	if len(exceptionsOf(rep, FlagPendingStuck)) != 1 || len(exceptionsOf(rep, FlagPending)) != 0 {
		t.Errorf("two days pending is overdue: %+v", rep.Exceptions)
	}
	if rep.Totals.Pending != 1000 {
		t.Errorf("totals %+v", rep.Totals)
	}
}

func TestReferenceMatchBeatsAmountAndReportsDifference(t *testing.T) {
	f := newFixture(t)
	// Two sales of the same amount; the reference decides which is which.
	a := f.sale("01/12/2026 10:00", 10000, Digital, "")
	b := f.sale("01/12/2026 10:01", 10000, Digital, "0042")
	f.pay("01/12/2026 10:00", 10000, Success, "412300000042", "X", "")
	f.pay("01/12/2026 10:02", 10000, Success, "412300000043", "Y", "")
	// And one paid short.
	c := f.sale("01/12/2026 12:00", 50000, Digital, "7777")
	f.pay("01/12/2026 12:05", 45000, Success, "412300007777", "Z", "")

	rep := f.run()
	if got := saleByID(t, rep, b); got.MatchedBy != "reference" || got.PaymentID != paymentByRef(t, rep, "412300000042").ID {
		t.Errorf("b %+v", got)
	}
	if got := saleByID(t, rep, a); got.PaymentID != paymentByRef(t, rep, "412300000043").ID {
		t.Errorf("a %+v", got)
	}
	got := saleByID(t, rep, c)
	if got.Difference != 5000 || !hasFlag(got.Flags, FlagAmountDiffers) {
		t.Errorf("c %+v", got)
	}
	if ex := exceptionsOf(rep, FlagAmountDiffers); len(ex) != 1 || ex[0].Severity != Warn || ex[0].Amount != 5000 {
		t.Errorf("exceptions %+v", ex)
	}
}

func TestNearestInTimeWinsAndWindowHolds(t *testing.T) {
	f := newFixture(t)
	f.b.Settings.MatchWindowMinutes = 15
	early := f.sale("01/12/2026 10:00", 5000, Digital, "")
	late := f.sale("01/12/2026 10:20", 5000, Digital, "")
	f.pay("01/12/2026 10:18", 5000, Success, "N1", "", "")
	f.pay("01/12/2026 10:50", 5000, Success, "N2", "", "")
	rep := f.run()
	if got := saleByID(t, rep, late); got.PaymentID != paymentByRef(t, rep, "N1").ID || got.MinutesApart != 2 {
		t.Errorf("late %+v", got)
	}
	if got := saleByID(t, rep, early); got.PaymentID != "" {
		t.Errorf("early is 18 min from N1 and N1 is taken; N2 is outside 15 min: %+v", got)
	}
	if p := paymentByRef(t, rep, "N2"); p.Class != Unexplained {
		t.Errorf("N2 %+v", p)
	}
}

func TestUntimedRowsMatchSameDayOnly(t *testing.T) {
	f := newFixture(t)
	s := f.sale("01/12/2026", 9900, Digital, "")
	f.pay("02/12/2026", 9900, Success, "U2", "", "")
	f.pay("01/12/2026", 9900, Success, "U1", "", "")
	rep := Reconcile(f.b, "2026-12-01", "2026-12-02", "2026-12-02")
	if got := saleByID(t, rep, s); got.PaymentID != paymentByRef(t, rep, "U1").ID || got.MatchedBy != "amount, same day" || got.MinutesApart != -1 {
		t.Errorf("sale %+v", got)
	}
	if len(rep.Days) != 2 {
		t.Errorf("days %+v", rep.Days)
	}
}

func TestOverridesAndKeywords(t *testing.T) {
	f := newFixture(t)
	s := f.sale("01/12/2026 10:00", 20000, Digital, "")
	f.pay("01/12/2026 10:00", 20000, Success, "O1", "SON", "")
	f.pay("01/12/2026 13:00", 30000, Success, "O2", "BROTHER", "Loan repayment")
	f.pay("01/12/2026 14:00", 80000, Success, "O3", "CATERING CLIENT", "")
	f.pay("01/12/2026 10:01", 20000, Success, "O4", "WALK-IN", "")

	o1 := paymentByRef(t, f.run(), "O1").ID
	o3 := paymentByRef(t, f.run(), "O3").ID
	if err := f.b.SetOverride(o1, Personal); err != nil {
		t.Fatal(err)
	}
	if err := f.b.SetOverride(o3, Shop); err != nil {
		t.Fatal(err)
	}
	rep := f.run()
	if got := saleByID(t, rep, s); got.PaymentID != paymentByRef(t, rep, "O4").ID {
		t.Errorf("marking O1 personal should free the sale for O4: %+v", got)
	}
	if p := paymentByRef(t, rep, "O1"); p.Class != Personal || p.Reason != "marked personal by you" {
		t.Errorf("O1 %+v", p)
	}
	if p := paymentByRef(t, rep, "O2"); p.Class != Personal {
		t.Errorf("O2 keyword %+v", p)
	}
	if p := paymentByRef(t, rep, "O3"); p.Class != Shop {
		t.Errorf("O3 %+v", p)
	}
	if rep.Totals.ShopReceived != 100000 || rep.Totals.Personal != 50000 || rep.Totals.Unexplained != 0 {
		t.Errorf("totals %+v", rep.Totals)
	}
	if err := f.b.SetOverride(o1, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.b.Overrides[o1]; ok {
		t.Error("clearing should remove the override")
	}
	if err := f.b.SetOverride(o1, Unexplained); err == nil {
		t.Error("only shop or personal may be set by hand")
	}
	if err := f.b.SetOverride("p999", Shop); err == nil {
		t.Error("unknown payment should fail")
	}
}

func TestDoublePaymentNotFlaggedWhenBothPaySales(t *testing.T) {
	f := newFixture(t)
	f.sale("01/12/2026 10:00", 5000, Digital, "")
	f.sale("01/12/2026 10:02", 5000, Digital, "")
	f.pay("01/12/2026 10:00", 5000, Success, "DP1", "REGULAR", "")
	f.pay("01/12/2026 10:02", 5000, Success, "DP2", "REGULAR", "")
	rep := f.run()
	if len(exceptionsOf(rep, FlagDoublePay)) != 0 || rep.Totals.MatchedCount != 2 {
		t.Errorf("two sales, two payments is not a double payment: %+v", rep.Exceptions)
	}
}

func TestOutflowsAndPeriodBounds(t *testing.T) {
	f := newFixture(t)
	f.payDir("01/12/2026 18:00", 80000, Out, Success, "W1", "MILK", "")
	f.payDir("01/12/2026 18:05", 1000, Out, Failed, "W2", "MILK", "")
	f.pay("30/11/2026 10:00", 5000, Success, "W3", "", "")
	rep := f.run()
	if rep.Totals.Outflows != 80000 || len(rep.Payments) != 0 {
		t.Errorf("outflows %+v payments %d", rep.Totals, len(rep.Payments))
	}
	if r := Reconcile(f.b, "2026-12-01", "2026-11-30", "2026-12-01"); r.From != "2026-11-30" {
		t.Errorf("reversed bounds should be swapped: %s", r.From)
	}
}

func TestUnknownStatusNotCounted(t *testing.T) {
	f := newFixture(t)
	f.b.MergePayments([]Payment{{At: mustWhen(t, "01/12/2026 10:00"), HasTime: true, Amount: 777, Direction: In, Status: Unknown, RawStatus: "ZQ"}})
	rep := f.run()
	if rep.Totals.ShopReceived+rep.Totals.Unexplained != 0 || len(exceptionsOf(rep, FlagUnknownStatus)) != 1 {
		t.Errorf("%+v %+v", rep.Totals, rep.Exceptions)
	}
}
