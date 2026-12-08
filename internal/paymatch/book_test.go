package paymatch

import "testing"

func TestMergePaymentsIsSafeToRepeat(t *testing.T) {
	b := New()
	at := mustWhen(t, "01/12/2026 10:00")
	first := []Payment{
		{At: at, HasTime: true, Amount: 100, Direction: In, Status: Success, Ref: "A1"},
		{At: at, HasTime: true, Amount: 100, Direction: In, Status: Pending, Ref: "A2"},
		{At: at, HasTime: true, Amount: 300, Direction: In, Status: Success, Counterparty: "No Ref"},
	}
	if r := b.MergePayments(first); r != (MergeResult{Added: 3}) {
		t.Fatalf("first import %+v", r)
	}
	// The next day's statement overlaps: A1 again, A2 now settled, one new row.
	second := []Payment{
		{At: at, HasTime: true, Amount: 100, Direction: In, Status: Success, Ref: "a1 "},
		{At: at, HasTime: true, Amount: 100, Direction: In, Status: Success, Ref: "A2", RawStatus: "SUCCESS"},
		{At: at, HasTime: true, Amount: 300, Direction: In, Status: Success, Counterparty: "no ref"},
		{At: at, HasTime: true, Amount: 400, Direction: In, Status: Success, Ref: "A3"},
	}
	if r := b.MergePayments(second); r != (MergeResult{Added: 1, Updated: 1, Skipped: 2}) {
		t.Fatalf("second import %+v", r)
	}
	if len(b.Payments) != 4 {
		t.Fatalf("payments %d", len(b.Payments))
	}
	for _, p := range b.Payments {
		if p.Ref == "A2" && (p.Status != Success || p.RawStatus != "SUCCESS") {
			t.Errorf("A2 not updated: %+v", p)
		}
	}
	// A statement that really lists A1 twice adds exactly one more.
	if r := b.MergePayments([]Payment{first[0], first[0]}); r.Added != 1 || r.Skipped != 1 {
		t.Errorf("third import %+v", r)
	}
}

func TestPutSaleValidatesAndEdits(t *testing.T) {
	b := New()
	at := mustWhen(t, "01/12/2026 10:00")
	for _, bad := range []Sale{
		{At: at, Amount: 0, Method: Digital},
		{Amount: 100, Method: Digital},
		{At: at, Amount: 100, Method: "card"},
		{ID: "s99", At: at, Amount: 100, Method: Cash},
	} {
		if _, err := b.PutSale(bad); err == nil {
			t.Errorf("PutSale(%+v) should fail", bad)
		}
	}
	s, err := b.PutSale(Sale{At: at, Amount: 100, Method: Digital, Ref: " 1234 "})
	if err != nil || s.ID == "" || s.Ref != "1234" {
		t.Fatalf("%+v %v", s, err)
	}
	s.Amount = 250
	if _, err := b.PutSale(s); err != nil || b.Sales[0].Amount != 250 || len(b.Sales) != 1 {
		t.Errorf("edit failed: %v %+v", err, b.Sales)
	}
	if !b.RemoveSale(s.ID) || b.RemoveSale(s.ID) {
		t.Error("remove should succeed once")
	}
}

func TestRemoveDaysAndPayment(t *testing.T) {
	b := New()
	b.MergePayments([]Payment{
		{At: mustWhen(t, "30/11/2026 10:00"), Amount: 1, Direction: In, Status: Success, Ref: "X0"},
		{At: mustWhen(t, "01/12/2026 10:00"), Amount: 1, Direction: In, Status: Success, Ref: "X1"},
		{At: mustWhen(t, "02/12/2026 10:00"), Amount: 1, Direction: In, Status: Success, Ref: "X2"},
	})
	b.AddSales([]Sale{{At: mustWhen(t, "01/12/2026 10:00"), Amount: 1, Method: Digital}})
	if err := b.SetOverride(b.Payments[1].ID, Personal); err != nil {
		t.Fatal(err)
	}
	p, s := b.RemoveDays("2026-12-01", "2026-12-02")
	if p != 2 || s != 1 || len(b.Payments) != 1 || len(b.Overrides) != 0 {
		t.Errorf("removed %d %d left %+v overrides %v", p, s, b.Payments, b.Overrides)
	}
	if !b.RemovePayment(b.Payments[0].ID) || len(b.Payments) != 0 {
		t.Error("RemovePayment")
	}
}

func TestSettings(t *testing.T) {
	ph := DefaultSettings("ph")
	if ph.Currency != PHP || ph.DateOrder != MDY || ph.Market != "PH" {
		t.Errorf("%+v", ph)
	}
	if err := ph.Validate(); err != nil {
		t.Error(err)
	}
	in := DefaultSettings("IN")
	if in.Currency != INR || in.DateOrder != DMY {
		t.Errorf("%+v", in)
	}
	bad := in
	bad.MatchWindowMinutes = -1
	if bad.Validate() == nil {
		t.Error("negative window accepted")
	}
	bad = in
	bad.Currency = "USD"
	if bad.Validate() == nil {
		t.Error("USD accepted")
	}
	b := &Book{}
	b.Normalise()
	if b.Settings.Market != "IN" || b.Overrides == nil || b.Payments == nil {
		t.Errorf("normalise %+v", b)
	}
}
