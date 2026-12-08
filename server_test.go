package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sreenivas-sadhu-prabhakara/paymatch-upi-qr-ph-reconciliation/internal/paymatch"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	srv := NewServer(store, ui)
	srv.today = func() paymatch.Day { return "2026-12-01" }
	return srv, path
}

func do(t *testing.T, srv *Server, method, target, contentType string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func doJSON(t *testing.T, srv *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return do(t, srv, method, target, "application/json", string(raw))
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
	return out
}

func readExample(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("web", "examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The examples shipped with the interface go through the real import and
// reconcile end to end, so the figures the docs quote are the figures the
// tool produces.
func TestExamplesEndToEnd(t *testing.T) {
	for _, market := range []string{"IN", "PH"} {
		t.Run(market, func(t *testing.T) {
			srv, path := newTestServer(t)
			settings := paymatch.DefaultSettings(market)
			if market == "IN" {
				settings.PersonalPayers = []string{"SUNITA"}
			} else {
				settings.PersonalPayers = []string{"MAMA"}
			}
			if rec := doJSON(t, srv, http.MethodPut, "/api/settings", settings); rec.Code != http.StatusOK {
				t.Fatalf("settings %d %s", rec.Code, rec.Body)
			}
			lower := strings.ToLower(market)
			rec := do(t, srv, http.MethodPost, "/api/statement?source=example", "text/csv", readExample(t, "statement-"+lower+".csv"))
			if rec.Code != http.StatusOK {
				t.Fatalf("statement %d %s", rec.Code, rec.Body)
			}
			imp := decode[importResponse](t, rec)
			if imp.Added == 0 {
				t.Fatalf("nothing imported: %+v", imp)
			}
			// Importing the same statement again changes nothing.
			again := decode[importResponse](t, do(t, srv, http.MethodPost, "/api/statement?source=example", "text/csv", readExample(t, "statement-"+lower+".csv")))
			if again.Added != 0 || again.Merge.Skipped != imp.Added {
				t.Errorf("re-import %+v", again)
			}
			rec = do(t, srv, http.MethodPost, "/api/sales", "text/csv", readExample(t, "sales-"+lower+".csv"))
			if rec.Code != http.StatusOK {
				t.Fatalf("sales %d %s", rec.Code, rec.Body)
			}

			rep := decode[paymatch.Report](t, do(t, srv, http.MethodGet, "/api/reconcile?from=2026-12-01&to=2026-12-01&asOf=2026-12-03", "", ""))
			tot := rep.Totals
			if tot.MatchedCount < 5 || tot.UnpaidCount < 1 || tot.Personal == 0 || tot.Failed == 0 || tot.Pending == 0 || tot.DuplicateCredits == 0 {
				t.Errorf("the example should exercise every kind of finding: %+v", tot)
			}
			kinds := map[paymatch.Flag]bool{}
			for _, e := range rep.Exceptions {
				kinds[e.Kind] = true
			}
			for _, k := range []paymatch.Flag{paymatch.FlagFailedAttempt, paymatch.FlagNoPayment, paymatch.FlagDoublePay, paymatch.FlagPendingStuck, paymatch.FlagUnexplained, paymatch.FlagDuplicate} {
				if !kinds[k] {
					t.Errorf("example has no %s exception: %+v", k, rep.Exceptions)
				}
			}
			if _, err := os.Stat(path); err != nil {
				t.Errorf("data file not written: %v", err)
			}
		})
	}
}

func TestSaleLifecycleAndOverride(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := doJSON(t, srv, http.MethodPut, "/api/sale", map[string]string{"date": "2026-12-01", "time": "10:00", "amount": "₹1,250.50", "method": "digital", "ref": "4321"})
	if rec.Code != http.StatusOK {
		t.Fatalf("put sale %d %s", rec.Code, rec.Body)
	}
	sale := decode[paymatch.Sale](t, rec)
	if sale.Amount != 125050 || !sale.HasTime {
		t.Errorf("sale %+v", sale)
	}
	for _, bad := range []map[string]string{
		{"date": "2026-12-01", "amount": "12.345", "method": "digital"},
		{"date": "01/12/2026", "amount": "10", "method": "digital"},
		{"date": "2026-12-01", "amount": "10", "method": "card"},
		{"date": "2026-12-01", "time": "25:00", "amount": "10", "method": "cash"},
	} {
		if rec := doJSON(t, srv, http.MethodPut, "/api/sale", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%v accepted: %d", bad, rec.Code)
		}
	}
	if rec := doJSON(t, srv, http.MethodPut, "/api/sale", map[string]any{"date": "2026-12-01", "amount": "1", "method": "cash", "extra": 1}); rec.Code != http.StatusBadRequest {
		t.Error("unknown fields must be refused")
	}

	stmt := "Date,Amount,UTR,Payer,Status\n2026-12-01 10:02,1250.50,412300004321,KAREN,SUCCESS\n2026-12-01 11:00,300,412300009999,KUYA,SUCCESS\n"
	if rec := do(t, srv, http.MethodPost, "/api/statement", "text/csv", stmt); rec.Code != http.StatusOK {
		t.Fatalf("statement %d %s", rec.Code, rec.Body)
	}
	rep := decode[paymatch.Report](t, do(t, srv, http.MethodGet, "/api/reconcile", "", ""))
	if rep.From != "2026-12-01" || rep.Totals.MatchedCount != 1 || rep.Totals.Unexplained != 30000 {
		t.Fatalf("report %+v", rep.Totals)
	}
	var kuya string
	for _, p := range rep.Payments {
		if p.Counterparty == "KUYA" {
			kuya = p.ID
		}
	}
	if rec := doJSON(t, srv, http.MethodPut, "/api/override", map[string]string{"paymentId": kuya, "class": "personal"}); rec.Code != http.StatusOK {
		t.Fatalf("override %d %s", rec.Code, rec.Body)
	}
	rep = decode[paymatch.Report](t, do(t, srv, http.MethodGet, "/api/reconcile?from=2026-12-01", "", ""))
	if rep.Totals.Personal != 30000 || rep.Totals.Unexplained != 0 {
		t.Errorf("after override %+v", rep.Totals)
	}
	if rec := doJSON(t, srv, http.MethodPut, "/api/override", map[string]string{"paymentId": "nope", "class": "shop"}); rec.Code != http.StatusBadRequest {
		t.Error("override of unknown payment accepted")
	}

	csvRec := do(t, srv, http.MethodGet, "/api/reconcile.csv?from=2026-12-01&to=2026-12-01", "", "")
	if !strings.Contains(csvRec.Header().Get("Content-Disposition"), "reconciliation-2026-12-01-to-2026-12-01.csv") ||
		!strings.Contains(csvRec.Body.String(), "KUYA") {
		t.Errorf("csv %v %s", csvRec.Header(), csvRec.Body)
	}

	sales := decode[[]paymatch.Sale](t, do(t, srv, http.MethodGet, "/api/sales?from=2026-12-01", "", ""))
	if len(sales) != 1 {
		t.Fatalf("sales %+v", sales)
	}
	if rec := do(t, srv, http.MethodDelete, "/api/sale?id="+sales[0].ID, "", ""); rec.Code != http.StatusOK {
		t.Errorf("delete sale %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodDelete, "/api/sale?id="+sales[0].ID, "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("second delete %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodDelete, "/api/payment?id="+kuya, "", ""); rec.Code != http.StatusOK {
		t.Errorf("delete payment %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodDelete, "/api/days?from=2026-12-01", "", ""); rec.Code != http.StatusBadRequest {
		t.Error("deleting days needs both ends")
	}
	gone := decode[map[string]int](t, do(t, srv, http.MethodDelete, "/api/days?from=2026-12-01&to=2026-12-01", "", ""))
	if gone["payments"] != 1 {
		t.Errorf("days %+v", gone)
	}
}

func TestStateAndSettingsValidation(t *testing.T) {
	srv, _ := newTestServer(t)
	st := decode[stateResponse](t, do(t, srv, http.MethodGet, "/api/state", "", ""))
	if st.Today != "2026-12-01" || st.Settings.Currency != paymatch.INR || st.Payments != 0 {
		t.Errorf("state %+v", st)
	}
	bad := paymatch.DefaultSettings("PH")
	bad.DateOrder = "YMD"
	if rec := doJSON(t, srv, http.MethodPut, "/api/settings", bad); rec.Code != http.StatusBadRequest {
		t.Error("bad date order accepted")
	}
	good := paymatch.DefaultSettings("PH")
	good.PersonalPayers = []string{"  ", "Mama "}
	st = decode[stateResponse](t, doJSON(t, srv, http.MethodPut, "/api/settings", good))
	if st.Settings.Currency != paymatch.PHP || len(st.Settings.PersonalPayers) != 1 || st.Settings.PersonalPayers[0] != "Mama" {
		t.Errorf("settings %+v", st.Settings)
	}
}

func TestImportErrorsAndGuards(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, http.MethodPost, "/api/statement", "text/csv", "just,words\n1,2\n")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no header row") {
		t.Errorf("bad statement %d %s", rec.Code, rec.Body)
	}
	// A cross-site form post arrives as form-encoded or plain text.
	if rec := do(t, srv, http.MethodPost, "/api/statement", "text/plain", "Date,Amount\n2026-12-01,1\n"); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain post accepted: %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/reconcile?from=2025-01-01&to=2026-12-01", "", ""); rec.Code != http.StatusBadRequest {
		t.Error("more than a year accepted")
	}
	if rec := do(t, srv, http.MethodGet, "/api/reconcile?from=yesterday", "", ""); rec.Code != http.StatusBadRequest {
		t.Error("bad date accepted")
	}
	big := bytes.Repeat([]byte("x"), maxBodyBytes+10)
	if rec := do(t, srv, http.MethodPost, "/api/sales", "text/csv", string(big)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize body %d", rec.Code)
	}
	rec = do(t, srv, http.MethodGet, "/", "", "")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("index %d %v", rec.Code, rec.Header())
	}
}

func TestStoreReloadsAndIsPrivate(t *testing.T) {
	srv, path := newTestServer(t)
	doJSON(t, srv, http.MethodPut, "/api/sale", map[string]string{"date": "2026-12-01", "amount": "5", "method": "cash"})
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("data file mode %v, want 0600", info.Mode().Perm())
	}
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	store.Read(func(b *paymatch.Book) { n = len(b.Sales) })
	if n != 1 {
		t.Errorf("reloaded %d sales", n)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Error("corrupt file should be refused, not silently replaced")
	}
	matches, _ := filepath.Glob(path + ".tmp-*")
	if len(matches) != 0 {
		t.Errorf("temp files left behind: %v", matches)
	}
}
