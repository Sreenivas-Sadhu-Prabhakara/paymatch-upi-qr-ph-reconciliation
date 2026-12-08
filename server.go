package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/paymatch-upi-qr-ph-reconciliation/internal/paymatch"
)

// maxBodyBytes caps every request body. A month of statement rows from a
// busy counter is well inside this.
const maxBodyBytes = 8 << 20 // 8 MiB

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no other origin involved and
// no outbound request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	today func() paymatch.Day
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(),
		today: func() paymatch.Day { return paymatch.DayOf(time.Now()) }}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A local tool still sets the headers that stop a stray page in another
	// tab from reading somebody's payer list.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// Writes must come from this tool's own page: a form on another site can
	// post to localhost, but it cannot set a JSON or CSV content type without
	// a preflight this server never answers.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "application/json") && !strings.HasPrefix(ct, "text/csv") && r.Method != http.MethodDelete {
			writeError(w, http.StatusUnsupportedMediaType, errors.New("send JSON or CSV"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/reconcile", s.handleReconcile)
	s.mux.HandleFunc("GET /api/reconcile.csv", s.handleReconcileCSV)
	s.mux.HandleFunc("GET /api/sales", s.handleSales)

	s.mux.HandleFunc("POST /api/statement", s.handleImportStatement)
	s.mux.HandleFunc("POST /api/sales", s.handleImportSales)
	s.mux.HandleFunc("PUT /api/sale", s.handlePutSale)
	s.mux.HandleFunc("DELETE /api/sale", s.handleDeleteSale)
	s.mux.HandleFunc("DELETE /api/payment", s.handleDeletePayment)
	s.mux.HandleFunc("DELETE /api/days", s.handleDeleteDays)
	s.mux.HandleFunc("PUT /api/override", s.handlePutOverride)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
}

// ---------- reads ----------

type stateResponse struct {
	Today     paymatch.Day      `json:"today"`
	DataFile  string            `json:"dataFile"`
	Settings  paymatch.Settings `json:"settings"`
	Payments  int               `json:"payments"`
	Sales     int               `json:"sales"`
	FirstDay  paymatch.Day      `json:"firstDay"`
	LastDay   paymatch.Day      `json:"lastDay"`
	Sources   []string          `json:"sources"`
	Overrides int               `json:"overrides"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{Today: s.today(), DataFile: s.store.Path(), Sources: []string{}}
	s.store.Read(func(b *paymatch.Book) {
		out.Settings = b.Settings
		out.Payments, out.Sales, out.Overrides = len(b.Payments), len(b.Sales), len(b.Overrides)
		seen := map[string]bool{}
		widen := func(d paymatch.Day) {
			if out.FirstDay == "" || d < out.FirstDay {
				out.FirstDay = d
			}
			if d > out.LastDay {
				out.LastDay = d
			}
		}
		for _, p := range b.Payments {
			widen(paymatch.DayOf(p.At))
			if p.Source != "" && !seen[p.Source] {
				seen[p.Source] = true
				out.Sources = append(out.Sources, p.Source)
			}
		}
		for _, sale := range b.Sales {
			widen(paymatch.DayOf(sale.At))
		}
	})
	writeJSON(w, http.StatusOK, out)
}

// period reads from, to and asOf. A missing from or to means today; asOf
// defaults to today too.
func (s *Server) period(r *http.Request) (from, to, asOf paymatch.Day, err error) {
	q := r.URL.Query()
	read := func(name string) (paymatch.Day, error) {
		raw := strings.TrimSpace(q.Get(name))
		if raw == "" {
			return s.today(), nil
		}
		return paymatch.ParseDay(raw)
	}
	if from, err = read("from"); err != nil {
		return
	}
	if q.Get("to") == "" {
		to = from
	} else if to, err = read("to"); err != nil {
		return
	}
	if asOf, err = read("asOf"); err != nil {
		return
	}
	if to < from {
		from, to = to, from
	}
	if to.Time().Sub(from.Time()) > 366*24*time.Hour {
		err = errors.New("reconcile at most a year at a time")
	}
	return
}

func (s *Server) report(r *http.Request) (paymatch.Report, error) {
	from, to, asOf, err := s.period(r)
	if err != nil {
		return paymatch.Report{}, err
	}
	var rep paymatch.Report
	s.store.Read(func(b *paymatch.Book) { rep = paymatch.Reconcile(b, from, to, asOf) })
	return rep, nil
}

func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	rep, err := s.report(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleReconcileCSV(w http.ResponseWriter, r *http.Request) {
	rep, err := s.report(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="reconciliation-%s-to-%s.csv"`, rep.From, rep.To))
	// The status line has gone with the first byte; a failed write can only
	// stop, and the owner downloads again. The data file is untouched.
	_ = paymatch.WriteReportCSV(w, rep)
}

func (s *Server) handleSales(w http.ResponseWriter, r *http.Request) {
	from, to, _, err := s.period(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := []paymatch.Sale{}
	s.store.Read(func(b *paymatch.Book) {
		for _, sale := range b.Sales {
			if d := paymatch.DayOf(sale.At); d >= from && d <= to {
				out = append(out, sale)
			}
		}
	})
	writeJSON(w, http.StatusOK, out)
}

// ---------- imports ----------

type importResponse struct {
	paymatch.ImportReport
	Merge *paymatch.MergeResult `json:"merge,omitempty"`
	Added int                   `json:"added"`
}

func readCSVBody(w http.ResponseWriter, r *http.Request) (string, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		return "", fmt.Errorf("that file is too large to import: %w", err)
	}
	return string(body), nil
}

func (s *Server) handleImportStatement(w http.ResponseWriter, r *http.Request) {
	body, err := readCSVBody(w, r)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, err)
		return
	}
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if len(source) > 120 {
		source = source[:120]
	}
	var order paymatch.DateOrder
	s.store.Read(func(b *paymatch.Book) { order = b.Settings.DateOrder })

	rows, rep, err := paymatch.ReadStatement(strings.NewReader(body), source, order)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "mapping": rep.Mapping, "warnings": rep.Warnings})
		return
	}
	out := importResponse{ImportReport: rep}
	if err := s.store.Write(func(b *paymatch.Book) error {
		m := b.MergePayments(rows)
		out.Merge, out.Added = &m, m.Added
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleImportSales(w http.ResponseWriter, r *http.Request) {
	body, err := readCSVBody(w, r)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, err)
		return
	}
	var order paymatch.DateOrder
	s.store.Read(func(b *paymatch.Book) { order = b.Settings.DateOrder })

	rows, rep, err := paymatch.ReadSales(strings.NewReader(body), order)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "mapping": rep.Mapping, "warnings": rep.Warnings})
		return
	}
	out := importResponse{ImportReport: rep}
	if err := s.store.Write(func(b *paymatch.Book) error {
		out.Added = b.AddSales(rows)
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- edits ----------

// saleRequest is a sale as the form sends it: the amount as typed, so it is
// parsed exactly here rather than as a float in the browser.
type saleRequest struct {
	ID     string `json:"id"`
	Date   string `json:"date"`
	Time   string `json:"time"`
	Amount string `json:"amount"`
	Method string `json:"method"`
	Ref    string `json:"ref"`
	Note   string `json:"note"`
}

func (s *Server) handlePutSale(w http.ResponseWriter, r *http.Request) {
	var in saleRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	day, err := paymatch.ParseDay(in.Date)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	at, hasTime, err := paymatch.ParseWhen(string(day), in.Time, paymatch.DMY)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	amount, _, err := paymatch.ParseAmount(in.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("amount: %w", err))
		return
	}
	if len(in.Ref) > 64 || len(in.Note) > 300 {
		writeError(w, http.StatusBadRequest, errors.New("the reference or note is too long"))
		return
	}
	sale := paymatch.Sale{ID: in.ID, At: at, HasTime: hasTime, Amount: amount,
		Method: paymatch.Method(in.Method), Ref: in.Ref, Note: in.Note}
	var saved paymatch.Sale
	if err := s.store.Write(func(b *paymatch.Book) error {
		var err error
		saved, err = b.PutSale(sale)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteSale(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if err := s.store.Write(func(b *paymatch.Book) error {
		if !b.RemoveSale(id) {
			return fmt.Errorf("no sale %q", id)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

func (s *Server) handleDeletePayment(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if err := s.store.Write(func(b *paymatch.Book) error {
		if !b.RemovePayment(id) {
			return fmt.Errorf("no payment %q", id)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

func (s *Server) handleDeleteDays(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("from") == "" || q.Get("to") == "" {
		writeError(w, http.StatusBadRequest, errors.New("give both from and to"))
		return
	}
	from, to, _, err := s.period(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var payments, sales int
	if err := s.store.Write(func(b *paymatch.Book) error {
		payments, sales = b.RemoveDays(from, to)
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"payments": payments, "sales": sales})
}

type overrideRequest struct {
	PaymentID string         `json:"paymentId"`
	Class     paymatch.Class `json:"class"`
}

func (s *Server) handlePutOverride(w http.ResponseWriter, r *http.Request) {
	var in overrideRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *paymatch.Book) error {
		return b.SetOverride(in.PaymentID, in.Class)
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in paymatch.Settings
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	in.PersonalPayers = cleanList(in.PersonalPayers)
	in.PersonalKeywords = cleanList(in.PersonalKeywords)
	if err := in.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *paymatch.Book) error {
		b.Settings = in
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleState(w, r)
}

func cleanList(in []string) []string {
	out := []string{}
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" && len(v) <= 100 {
			out = append(out, v)
		}
	}
	return out
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
