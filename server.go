package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/inbound-freight-bill-audit-3-way/internal/freight"
)

// maxBodyBytes caps every request body; a month of bill lines is well inside it.
const maxBodyBytes = 4 << 20

// Server wires the local web interface and the JSON API over one Store. All
// rules live in internal/freight; this file only moves data in and out.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	today func() string
	h     http.Handler
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), today: func() string { return time.Now().Format("2006-01-02") }}
	s.routes()
	s.h = http.NewCrossOriginProtection().Handler(s.mux) // a page on another site must not write to this loopback API
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.h.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/audit", s.handleAudit)
	s.mux.HandleFunc("GET /api/statement.csv", s.handleStatementCSV)

	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	s.mux.HandleFunc("PUT /api/transporter", s.handlePutTransporter)
	s.mux.HandleFunc("DELETE /api/transporter", s.handleDeleteTransporter)
	s.mux.HandleFunc("PUT /api/rate", s.handlePutRate)
	s.mux.HandleFunc("DELETE /api/rate", s.handleDeleteRate)
	s.mux.HandleFunc("PUT /api/lr", s.handlePutLR)
	s.mux.HandleFunc("POST /api/lrs", s.handlePostLRs)
	s.mux.HandleFunc("DELETE /api/lr", s.handleDeleteLR)
	s.mux.HandleFunc("PUT /api/bill", s.handlePutBill)
	s.mux.HandleFunc("DELETE /api/bill", s.handleDeleteBill)
}

// ---------- reads ----------

type option struct {
	Code  freight.GSTOption `json:"code"`
	Label string            `json:"label"`
}

type rateView struct {
	freight.Rate
	Text string `json:"text"`
}

type billView struct {
	freight.Bill
	LinesText string `json:"linesText"`
	Approved  int64  `json:"approvedPaise"`
	Disputed  int64  `json:"disputedPaise"`
	Held      bool   `json:"held"`
	HeldLines int    `json:"heldLines"`
	Short     int    `json:"shortLines"`
}

type stateResponse struct {
	Today        string                `json:"today"`
	DataFile     string                `json:"dataFile"`
	Settings     freight.Settings      `json:"settings"`
	Transporters []freight.Transporter `json:"transporters"`
	Rates        []rateView            `json:"rates"`
	LRs          []freight.LR          `json:"lrs"`
	Bills        []billView            `json:"bills"`
	Options      []option              `json:"options"`
	Sources      []freight.Source      `json:"sources"`
	LRColumns    []string              `json:"lrColumns"`
	LineColumns  []string              `json:"lineColumns"`
	Impact       []string              `json:"impact"`
}

func (s *Server) state() stateResponse {
	out := stateResponse{Today: s.today(), DataFile: s.store.Path(), Rates: []rateView{}, Bills: []billView{}, Sources: freight.Sources,
		LRColumns: freight.LRColumns, LineColumns: freight.LineColumns, Impact: []string{}}
	for _, o := range []freight.GSTOption{freight.OptRCM, freight.OptFC5, freight.OptFC18} {
		out.Options = append(out.Options, option{o, o.Label()})
	}
	s.store.Read(func(r *freight.Register) {
		out.Settings = r.Settings
		out.Transporters = append([]freight.Transporter{}, r.Transporters...)
		out.LRs = append([]freight.LR{}, r.LRs...)
		for _, x := range r.Rates {
			out.Rates = append(out.Rates, rateView{x, freight.RateText(x)})
		}
		for _, b := range r.Bills {
			v := billView{Bill: b, LinesText: freight.LinesText(b.Lines)}
			if a, err := r.Audit(b.ID); err == nil {
				v.Approved, v.Disputed, v.Held, v.HeldLines, v.Short = a.ApprovedPaise, a.DisputedPaise, a.Held, a.HeldLines, a.ShortLines
			}
			out.Bills = append(out.Bills, v)
		}
	})
	return out
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.state())
}

func (s *Server) audit(r *http.Request) (freight.BillAudit, error) {
	id, err := strconv.Atoi(r.URL.Query().Get("bill"))
	if err != nil {
		return freight.BillAudit{}, errors.New("choose a bill to audit")
	}
	var a freight.BillAudit
	s.store.Read(func(reg *freight.Register) { a, err = reg.Audit(id) })
	return a, err
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	a, err := s.audit(r)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleStatementCSV(w http.ResponseWriter, r *http.Request) {
	a, err := s.audit(r)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	// The filename carries the bill's internal id only, never the transporter's name or GSTIN.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="freight-statement-%d.csv"`, a.Bill.ID))
	_ = freight.WriteStatementCSV(w, a)
}

// ---------- writes ----------

var errNeedsConfirm = errors.New("this change alters what was approved on bills already entered: read the list and confirm it")

// checkedWrite applies a change to the contract, the settings or a bill. If it
// would change the approved amount or status of any line already entered
// (other than on bill skip, the one being edited), it is refused with the list
// of those lines until the request says confirm.
func (s *Server) checkedWrite(confirm bool, skip int, fn func(r *freight.Register) error) ([]string, error) {
	var impact []string
	err := s.store.Write(func(r *freight.Register) error {
		before := r.Clone()
		if err := fn(r); err != nil {
			return err
		}
		impact = freight.Impact(before, r, skip)
		if len(impact) > 0 && !confirm {
			return errNeedsConfirm
		}
		return nil
	})
	return impact, err
}

// refuse answers a failed checkedWrite: 409 with the lines, or 400.
func refuse(w http.ResponseWriter, impact []string, err error) {
	if errors.Is(err, errNeedsConfirm) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "impact": impact})
		return
	}
	writeError(w, http.StatusBadRequest, err)
}

func (s *Server) stateWith(impact []string) stateResponse {
	out := s.state()
	if impact != nil {
		out.Impact = impact
	}
	return out
}

func (s *Server) writeChecked(w http.ResponseWriter, confirm bool, skip int, fn func(r *freight.Register) error) {
	impact, err := s.checkedWrite(confirm, skip, fn)
	if err != nil {
		refuse(w, impact, err)
		return
	}
	writeJSON(w, http.StatusOK, s.stateWith(impact))
}

// write applies a change that needs no impact check.
func (s *Server) write(w http.ResponseWriter, fn func(r *freight.Register) error) {
	if err := s.store.Write(fn); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.state())
}

type settingsRequest struct {
	LineTolerance     string `json:"lineTolerance"`
	WeightToleranceKg string `json:"weightToleranceKg"`
	GSTTolerance      string `json:"gstTolerance"`
	EwayLimit         string `json:"ewayLimit"`
	Confirmed         bool   `json:"confirmed"`
	Confirm           bool   `json:"confirm"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	next := freight.Settings{Confirmed: in.Confirmed}
	var err error
	if next.LineTolerancePaise, err = freight.ParseRupees(in.LineTolerance); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("line tolerance: %w", err))
		return
	}
	if next.WeightToleranceKg, err = freight.ParseWhole(in.WeightToleranceKg, "kg"); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("weight tolerance: %w", err))
		return
	}
	if next.GSTTolerancePaise, err = freight.ParseRupees(in.GSTTolerance); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("GST rounding tolerance: %w", err))
		return
	}
	if next.EwayLimitPaise, err = freight.ParseRupees(in.EwayLimit); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("e-way bill limit: %w", err))
		return
	}
	if next.EwayLimitPaise == 0 {
		writeError(w, http.StatusBadRequest, errors.New("give the e-way bill value limit that applies to you (Rs 50,000 under CGST Rule 138 unless your State sets another for intra-State movement)"))
		return
	}
	if next.Confirmed {
		next.ConfirmedOn = s.today()
	}
	s.writeChecked(w, in.Confirm, 0, func(reg *freight.Register) error {
		reg.Settings = next
		return nil
	})
}

func (s *Server) handlePutTransporter(w http.ResponseWriter, r *http.Request) {
	var in freight.TransporterInput
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, func(reg *freight.Register) error { _, err := reg.PutTransporter(in); return err })
}

func (s *Server) handleDeleteTransporter(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	s.write(w, func(reg *freight.Register) error { return reg.DeleteTransporter(name) })
}

type rateRequest struct {
	freight.RateInput
	Confirm bool `json:"confirm"`
}

func (s *Server) handlePutRate(w http.ResponseWriter, r *http.Request) {
	var in rateRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.writeChecked(w, in.Confirm, 0, func(reg *freight.Register) error { _, err := reg.PutRate(in.RateInput); return err })
}

func (s *Server) handleDeleteRate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("which rate?"))
		return
	}
	s.writeChecked(w, r.URL.Query().Get("confirm") == "1", 0, func(reg *freight.Register) error { return reg.DeleteRate(id) })
}

func (s *Server) handlePutLR(w http.ResponseWriter, r *http.Request) {
	var in freight.LRInput
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	today := s.today()
	s.write(w, func(reg *freight.Register) error {
		x, err := reg.ParseLR(in, today)
		if err != nil {
			return err
		}
		reg.PutLR(x)
		return nil
	})
}

func (s *Server) handlePostLRs(w http.ResponseWriter, r *http.Request) {
	var in freight.LRRowsInput
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	today := s.today()
	var added, replaced int
	if err := s.store.Write(func(reg *freight.Register) error {
		rows, err := reg.ParseLRRows(in, today)
		if err != nil {
			return err
		}
		for _, x := range rows {
			if reg.PutLR(x) {
				replaced++
			} else {
				added++
			}
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "replaced": replaced, "state": s.state()})
}

func (s *Server) handleDeleteLR(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.write(w, func(reg *freight.Register) error { return reg.DeleteLR(q.Get("transporter"), q.Get("lrNo")) })
}

type billRequest struct {
	freight.BillInput
	Confirm bool `json:"confirm"`
}

// handlePutBill is checked like a rate: an older bill that repeats an LR
// already approved on a newer one moves that approval, and must say so.
func (s *Server) handlePutBill(w http.ResponseWriter, r *http.Request) {
	var in billRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	today := s.today()
	var saved freight.Bill
	impact, err := s.checkedWrite(in.Confirm, in.ID, func(reg *freight.Register) error {
		var err error
		saved, err = reg.PutBill(in.BillInput, today)
		return err
	})
	if err != nil {
		refuse(w, impact, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": saved.ID, "state": s.stateWith(impact)})
}

func (s *Server) handleDeleteBill(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("which bill?"))
		return
	}
	s.writeChecked(w, r.URL.Query().Get("confirm") == "1", id, func(reg *freight.Register) error { return reg.DeleteBill(id) })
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
	msg := err.Error()
	var rows *freight.RowsError
	if errors.As(err, &rows) {
		writeJSON(w, status, map[string]any{"error": fmt.Sprintf("%d row(s) could not be read; nothing was saved.", len(rows.Problems)), "problems": rows.Problems})
		return
	}
	writeJSON(w, status, map[string]string{"error": strings.TrimSpace(msg)})
}
