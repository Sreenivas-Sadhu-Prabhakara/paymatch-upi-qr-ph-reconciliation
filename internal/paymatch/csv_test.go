package paymatch

import (
	"bytes"
	"strings"
	"testing"
)

// An Indian bank statement: a preamble above the header, separate withdrawal
// and deposit columns, UPI details only in the narration, and footer lines.
const bankStatement = `Account Statement for A/c XXXX1234
Period: 01/12/2026 to 02/12/2026

Date,Narration,Chq./Ref.No.,Value Dt,Withdrawal Amt.,Deposit Amt.,Closing Balance
01/12/26,UPI/CR/412345678901/RAMESH K/SBIN/ramesh@okaxis/tea,,01/12/26,,120.00,"5,120.00"
01/12/26,UPI-SUNITA DEVI-sunita@ybl-HDFC0001234-412345678902-sweets,,01/12/26,,"1,450.00","6,570.00"
02/12/26,UPI/DR/412345678903/MILK SUPPLIER/ICIC/milk@okicici/milk,,02/12/26,800.00,,"5,770.00"
,,,,,,
Opening Balance,,,,,,5000.00
`

func TestReadStatementBank(t *testing.T) {
	rows, rep, err := ReadStatement(strings.NewReader(bankStatement), "hdfc.csv", DMY)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rep.Rows != 3 {
		t.Fatalf("got %d rows, want 3: %+v", len(rows), rows)
	}
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "line 9") {
		t.Errorf("want one warning for the opening balance line 9, got %v", rep.Warnings)
	}
	if rep.Mapping["credit"] != "Deposit Amt." || rep.Mapping["note"] != "Narration" || rep.Mapping["date"] != "Date" {
		t.Errorf("mapping %v", rep.Mapping)
	}
	r := rows[0]
	if r.Amount != 12000 || r.Direction != In || r.Status != Success || r.Ref != "412345678901" || r.Counterparty != "RAMESH K" {
		t.Errorf("row 0 %+v", r)
	}
	if rows[1].Ref != "412345678902" || rows[1].Counterparty != "SUNITA DEVI" || rows[1].Amount != 145000 {
		t.Errorf("row 1 %+v", rows[1])
	}
	if rows[2].Direction != Out || rows[2].Amount != 80000 || rows[2].Counterparty != "MILK SUPPLIER" {
		t.Errorf("row 2 %+v", rows[2])
	}
	if rows[0].Source != "hdfc.csv" || rows[0].At.Day() != 1 || rows[0].At.Month() != 12 {
		t.Errorf("source/date %+v", rows[0])
	}
}

// A Philippine e-wallet export: one signed amount column, a status column, a
// reference column, month-first dates with a 12-hour clock.
const walletExport = "\ufeffDate and Time,Description,Reference No.,Debit,Credit,Status\n" +
	"12/01/2026 9:05 AM,Received money from JUAN D.,1009 234 567,,250.00,Success\n" +
	"12/01/2026 9:30 AM,Received money from ANA R.,1009234568,,150.00,Failed\n" +
	"12/01/2026 11:00 AM,Send money to MAMA,1009234569,500.00,,Completed\n"

func TestReadStatementWallet(t *testing.T) {
	rows, rep, err := ReadStatement(strings.NewReader(walletExport), "gcash", MDY)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || len(rep.Warnings) != 0 {
		t.Fatalf("rows %d warnings %v", len(rows), rep.Warnings)
	}
	if !rows[0].HasTime || rows[0].At.Hour() != 9 || rows[0].At.Day() != 1 || rows[0].At.Month() != 12 {
		t.Errorf("time %v", rows[0].At)
	}
	if rows[1].Status != Failed || rows[1].RawStatus != "Failed" {
		t.Errorf("status %+v", rows[1])
	}
	if rows[2].Direction != Out {
		t.Errorf("send money should be out: %+v", rows[2])
	}
	if normRef(rows[0].Ref) != "1009234567" {
		t.Errorf("ref %q", rows[0].Ref)
	}
}

func TestReadStatementTypeColumnAndSemicolons(t *testing.T) {
	in := "Txn Date;Txn Time;Amount;Dr/Cr;UTR;Payer VPA;Remarks;Status\n" +
		"2026-12-01;10:00;\"1.250,00\";CR;412300000001;a@upi;x;SUCCESS\n"
	// A European decimal comma is not something an Indian or Philippine
	// statement prints; it must be refused, not read as 1.25 or 125000.
	_, rep, err := ReadStatement(strings.NewReader(in), "x", DMY)
	if err == nil || len(rep.Warnings) != 1 {
		t.Fatalf("want refusal, got err=%v warnings=%v", err, rep.Warnings)
	}
	in = "Txn Date;Txn Time;Amount;Dr/Cr;UTR;Payer VPA;Remarks;Status\n" +
		"2026-12-01;10:00;1250.00;CR;412300000001;a@upi;x;SUCCESS\n" +
		"2026-12-01;10:05;-40;;412300000002;b@upi;y;PENDING\n" +
		"2026-12-01;10:06;40;DR;412300000003;c@upi;z;\n"
	rows, _, err := ReadStatement(strings.NewReader(in), "x", DMY)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Direction != In || rows[0].Amount != 125000 || rows[0].Counterparty != "a@upi" {
		t.Errorf("row0 %+v", rows[0])
	}
	if rows[1].Direction != Out || rows[1].Amount != 4000 || rows[1].Status != Pending {
		t.Errorf("row1 %+v", rows[1])
	}
	if rows[2].Direction != Out || rows[2].Status != Success {
		t.Errorf("row2 %+v", rows[2])
	}
}

func TestReadStatementRefusesNoHeader(t *testing.T) {
	if _, _, err := ReadStatement(strings.NewReader("hello,world\n1,2\n"), "x", DMY); err == nil {
		t.Error("want an error for a file with no date and amount header")
	}
	if _, _, err := ReadStatement(strings.NewReader(""), "x", DMY); err == nil {
		t.Error("want an error for an empty file")
	}
}

func TestReadSales(t *testing.T) {
	in := "Date,Time,Total,Payment Mode,Bill No,Item\n" +
		"01/12/2026,09:04,250,GCash,,coffee\n" +
		"01/12/2026,09:10,80,Cash,,bread\n" +
		"01/12/2026,09:20,500,Card,,cake\n" +
		"01/12/2026,09:25,0,UPI,,nothing\n" +
		"01/12/2026,09:30,150,QR Ph,4567,pastry\n"
	sales, rep, err := ReadSales(strings.NewReader(in), MDY)
	if err != nil {
		t.Fatal(err)
	}
	if len(sales) != 3 || len(rep.Warnings) != 2 {
		t.Fatalf("sales %d warnings %v", len(sales), rep.Warnings)
	}
	if sales[0].Method != Digital || sales[1].Method != Cash || sales[2].Ref != "4567" {
		t.Errorf("sales %+v", sales)
	}
	if sales[0].At.Month() != 1 || sales[0].At.Day() != 12 {
		t.Errorf("MDY not applied: %v", sales[0].At)
	}
}

func TestParseMethod(t *testing.T) {
	for in, want := range map[string]Method{"": Digital, "UPI": Digital, "GCash": Digital, "Maya": Digital, "Cash": Cash, "QR Ph": Digital} {
		if got, ok := ParseMethod(in); !ok || got != want {
			t.Errorf("ParseMethod(%q) = %s,%v", in, got, ok)
		}
	}
	for _, in := range []string{"Credit card", "Cheque", "Utang"} {
		if _, ok := ParseMethod(in); ok {
			t.Errorf("ParseMethod(%q) should be refused", in)
		}
	}
}

func TestWriteReportCSVNeutralisesFormulas(t *testing.T) {
	b := New()
	b.MergePayments([]Payment{{At: mustWhen(t, "2026-12-01 10:00"), HasTime: true, Amount: 100, Direction: In, Status: Success, Counterparty: "=HYPERLINK(\"x\")"}})
	var buf bytes.Buffer
	if err := WriteReportCSV(&buf, Reconcile(b, "2026-12-01", "2026-12-01", "2026-12-01")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "'=HYPERLINK") {
		t.Errorf("formula not neutralised:\n%s", buf.String())
	}
	if !strings.HasPrefix(buf.String(), "kind,id,date") {
		t.Errorf("header missing")
	}
}
