package freight

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ParseDate checks an ISO date (YYYY-MM-DD). Dates stay strings so they sort
// and compare as written, with no time zone to shift them.
func ParseDate(s, what string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("%s is missing", what)
	}
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return "", fmt.Errorf("%s %q is not a date in the form 2026-12-31", what, s)
	}
	return s, nil
}

// optionalDate is ParseDate that lets an empty value through.
func optionalDate(s, what string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	return ParseDate(s, what)
}

func (r *Register) transporter(name string) (int, bool) {
	k := Key(name)
	for i, t := range r.Transporters {
		if Key(t.Name) == k {
			return i, true
		}
	}
	return -1, false
}

// TransporterInput is a transporter as typed.
type TransporterInput struct {
	Name   string `json:"name"`
	GSTIN  string `json:"gstin"`
	Option string `json:"option"`
}

// PutTransporter adds a transporter or updates the one with the same name
// (case, spaces and punctuation ignored).
func (r *Register) PutTransporter(in TransporterInput) (Transporter, error) {
	t := Transporter{Name: strings.TrimSpace(in.Name), GSTIN: strings.ToUpper(strings.TrimSpace(in.GSTIN)), Option: GSTOption(in.Option)}
	if Key(t.Name) == "" {
		return t, errors.New("give the transporter a name")
	}
	if _, ok := OptionRateBP[t.Option]; !ok {
		return t, errors.New("choose the transporter's GST option: not opted in (reverse charge), opted in at 5%, or opted in at 18%")
	}
	if i, ok := r.transporter(t.Name); ok {
		r.Transporters[i] = t
	} else {
		r.Transporters = append(r.Transporters, t)
	}
	return t, nil
}

// DeleteTransporter removes a transporter that nothing refers to.
func (r *Register) DeleteTransporter(name string) error {
	i, ok := r.transporter(name)
	if !ok {
		return fmt.Errorf("no transporter called %q", name)
	}
	k := Key(name)
	for _, x := range r.Rates {
		if Key(x.Transporter) == k {
			return errors.New("this transporter still has contract rates: remove them first")
		}
	}
	for _, x := range r.LRs {
		if Key(x.Transporter) == k {
			return errors.New("this transporter still has LRs: remove them first")
		}
	}
	for _, x := range r.Bills {
		if Key(x.Transporter) == k {
			return errors.New("this transporter still has bills: remove them first")
		}
	}
	r.Transporters = append(r.Transporters[:i], r.Transporters[i+1:]...)
	return nil
}

// RateInput is a contract rate as typed.
type RateInput struct {
	ID          int    `json:"id"`
	Transporter string `json:"transporter"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	Basis       string `json:"basis"`
	Rate        string `json:"rate"`
	DistanceKm  string `json:"distanceKm"`
	MinChargeKg string `json:"minChargeKg"`
	ValidFrom   string `json:"validFrom"`
	ValidTo     string `json:"validTo"`
}

// PutRate adds a rate (ID 0) or replaces the rate with that ID. Two rates for
// the same transporter and lane may not overlap in time, so a line can only
// ever be priced one way.
func (r *Register) PutRate(in RateInput) (Rate, error) {
	var err error
	x := Rate{ID: in.ID, Origin: strings.TrimSpace(in.Origin), Destination: strings.TrimSpace(in.Destination), Basis: Basis(in.Basis)}
	ti, ok := r.transporter(in.Transporter)
	if !ok {
		return x, fmt.Errorf("add the transporter %q first", in.Transporter)
	}
	x.Transporter = r.Transporters[ti].Name
	if Key(x.Origin) == "" || Key(x.Destination) == "" {
		return x, errors.New("a lane needs a from and a to")
	}
	if x.Basis != PerTonne && x.Basis != PerKm && x.Basis != PerTrip {
		return x, errors.New("choose how the rate is charged: per tonne, per km or per trip")
	}
	if x.RatePaise, err = ParseRupees(in.Rate); err != nil {
		return x, fmt.Errorf("rate: %w", err)
	}
	if x.RatePaise <= 0 {
		return x, errors.New("the rate must be more than zero")
	}
	if x.Basis == PerKm {
		if x.DistanceKm, err = ParseWhole(in.DistanceKm, "km"); err != nil {
			return x, fmt.Errorf("distance: %w", err)
		}
		if x.DistanceKm <= 0 {
			return x, errors.New("a per-km rate needs the contracted lane distance in km")
		}
	}
	if x.Basis == PerTonne {
		if x.MinChargeKg, err = ParseWhole(in.MinChargeKg, "kg"); err != nil {
			return x, fmt.Errorf("minimum chargeable weight: %w", err)
		}
	}
	if x.ValidFrom, err = ParseDate(in.ValidFrom, "valid from"); err != nil {
		return x, err
	}
	if x.ValidTo, err = optionalDate(in.ValidTo, "valid to"); err != nil {
		return x, err
	}
	if x.ValidTo != "" && x.ValidTo < x.ValidFrom {
		return x, errors.New("the rate ends before it starts")
	}
	lane := laneKey(x.Origin, x.Destination)
	at := -1
	for i, o := range r.Rates {
		if o.ID == x.ID && x.ID != 0 {
			at = i
			continue
		}
		if Key(o.Transporter) == Key(x.Transporter) && laneKey(o.Origin, o.Destination) == lane && overlaps(o, x) {
			return x, fmt.Errorf("this overlaps the %s rate valid %s: end that one first, so each date has one rate", o.Origin+" to "+o.Destination, span(o))
		}
	}
	if x.ID != 0 && at < 0 {
		return x, fmt.Errorf("no rate with id %d", x.ID)
	}
	if at >= 0 {
		r.Rates[at] = x
	} else {
		x.ID = r.NextID
		r.NextID++
		r.Rates = append(r.Rates, x)
	}
	return x, nil
}

func overlaps(a, b Rate) bool {
	aEnd, bEnd := a.ValidTo, b.ValidTo
	if aEnd == "" {
		aEnd = "9999-12-31"
	}
	if bEnd == "" {
		bEnd = "9999-12-31"
	}
	return a.ValidFrom <= bEnd && b.ValidFrom <= aEnd
}

func span(x Rate) string {
	if x.ValidTo == "" {
		return "from " + x.ValidFrom
	}
	return x.ValidFrom + " to " + x.ValidTo
}

// DeleteRate removes one rate.
func (r *Register) DeleteRate(id int) error {
	for i, x := range r.Rates {
		if x.ID == id {
			r.Rates = append(r.Rates[:i], r.Rates[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("no rate with id %d", id)
}

// LRInput is an LR as typed.
type LRInput struct {
	Transporter string `json:"transporter"`
	LRNo        string `json:"lrNo"`
	LRDate      string `json:"lrDate"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	WeightKg    string `json:"weightKg"`
	Value       string `json:"value"`
	EwayBillNo  string `json:"ewayBillNo"`
	PODOn       string `json:"podOn"`
}

// ParseLR checks an LR. today is the date at the moment of entry: an LR or a
// POD dated after it is refused.
func (r *Register) ParseLR(in LRInput, today string) (LR, error) {
	var err error
	x := LR{LRNo: strings.TrimSpace(in.LRNo), Origin: strings.TrimSpace(in.Origin), Destination: strings.TrimSpace(in.Destination), EwayBillNo: strings.TrimSpace(in.EwayBillNo)}
	ti, ok := r.transporter(in.Transporter)
	if !ok {
		return x, fmt.Errorf("add the transporter %q first", in.Transporter)
	}
	x.Transporter = r.Transporters[ti].Name
	if Key(x.LRNo) == "" {
		return x, errors.New("the LR number is missing")
	}
	if x.LRDate, err = ParseDate(in.LRDate, "LR date"); err != nil {
		return x, err
	}
	if x.LRDate > today {
		return x, fmt.Errorf("the LR date %s is after today (%s)", x.LRDate, today)
	}
	if Key(x.Origin) == "" || Key(x.Destination) == "" {
		return x, errors.New("an LR needs a from and a to")
	}
	if x.WeightKg, err = ParseWhole(in.WeightKg, "kg"); err != nil {
		return x, fmt.Errorf("LR weight: %w", err)
	}
	if x.WeightKg <= 0 {
		return x, errors.New("give the actual weight on the LR, in kg")
	}
	if x.ValuePaise, err = ParseRupees(in.Value); err != nil {
		return x, fmt.Errorf("consignment value: %w", err)
	}
	if x.PODOn, err = optionalDate(in.PODOn, "POD received on"); err != nil {
		return x, err
	}
	if x.PODOn != "" && x.PODOn < x.LRDate {
		return x, fmt.Errorf("the POD date %s is before the LR date %s", x.PODOn, x.LRDate)
	}
	if x.PODOn > today {
		return x, fmt.Errorf("the POD date %s is after today (%s)", x.PODOn, today)
	}
	return x, nil
}

// PutLR adds an LR or replaces the one with the same transporter and LR number.
// It reports whether it replaced one.
func (r *Register) PutLR(x LR) bool {
	if i := r.findLR(x.Transporter, x.LRNo); i >= 0 {
		r.LRs[i] = x
		return true
	}
	r.LRs = append(r.LRs, x)
	return false
}

func (r *Register) findLR(transporter, lrNo string) int {
	t, k := Key(transporter), LRKey(lrNo)
	for i, x := range r.LRs {
		if Key(x.Transporter) == t && LRKey(x.LRNo) == k {
			return i
		}
	}
	return -1
}

// DeleteLR removes one LR.
func (r *Register) DeleteLR(transporter, lrNo string) error {
	i := r.findLR(transporter, lrNo)
	if i < 0 {
		return fmt.Errorf("no LR %q for %q", lrNo, transporter)
	}
	r.LRs = append(r.LRs[:i], r.LRs[i+1:]...)
	return nil
}

// LRRowsInput is a block of LRs pasted or uploaded for one transporter.
type LRRowsInput struct {
	Transporter string `json:"transporter"`
	Rows        string `json:"rows"`
}

// LRColumns is the column order of a pasted LR block.
var LRColumns = []string{"LR no", "LR date", "from", "to", "weight kg", "consignment value Rs", "e-way bill no", "POD received on"}

// ParseLRRows reads a whole block. It is all or nothing: one bad row and no
// row is taken, with every bad row named.
func (r *Register) ParseLRRows(in LRRowsInput, today string) ([]LR, error) {
	rows, err := ParseRows(in.Rows)
	if err != nil {
		return nil, err
	}
	var out []LR
	var bad []string
	for n, row := range rows {
		if n == 0 && Key(cell(row, 0)) == "LRNO" {
			continue // a header row
		}
		if len(row) < 5 || len(row) > len(LRColumns) {
			bad = append(bad, fmt.Sprintf("row %d: %d columns, expected 5 to %d (%s)", n+1, len(row), len(LRColumns), strings.Join(LRColumns, ", ")))
			continue
		}
		x, err := r.ParseLR(LRInput{Transporter: in.Transporter, LRNo: cell(row, 0), LRDate: cell(row, 1), Origin: cell(row, 2), Destination: cell(row, 3),
			WeightKg: cell(row, 4), Value: cell(row, 5), EwayBillNo: cell(row, 6), PODOn: cell(row, 7)}, today)
		if err != nil {
			bad = append(bad, fmt.Sprintf("row %d: %v", n+1, err))
			continue
		}
		for _, y := range out {
			if LRKey(y.LRNo) == LRKey(x.LRNo) {
				bad = append(bad, fmt.Sprintf("row %d: LR %s appears twice in this block", n+1, x.LRNo))
			}
		}
		out = append(out, x)
	}
	if len(bad) > 0 {
		return nil, &RowsError{Problems: bad}
	}
	if len(out) == 0 {
		return nil, errors.New("there are no LR rows in what was pasted")
	}
	return out, nil
}

// BillInput is a freight bill as typed: the header fields and the lines as
// pasted rows.
type BillInput struct {
	ID          int    `json:"id"`
	Transporter string `json:"transporter"`
	BillNo      string `json:"billNo"`
	BillDate    string `json:"billDate"`
	Taxable     string `json:"taxable"`
	GSTRate     string `json:"gstRate"`
	GSTAmount   string `json:"gstAmount"`
	Lines       string `json:"lines"`
}

// LineColumns is the column order of a pasted bill line block.
var LineColumns = []string{"LR no", "from", "to", "billed kg", "billed km", "rate Rs", "amount Rs"}

// PutBill checks and saves a bill. The transporter's GST option is copied
// onto the bill as it is now, so a later change to the transporter does not
// silently re-judge bills already audited.
func (r *Register) PutBill(in BillInput, today string) (Bill, error) {
	var err error
	b := Bill{ID: in.ID, BillNo: strings.TrimSpace(in.BillNo), EnteredOn: today}
	ti, ok := r.transporter(in.Transporter)
	if !ok {
		return b, fmt.Errorf("add the transporter %q first", in.Transporter)
	}
	b.Transporter = r.Transporters[ti].Name
	b.OptionAtEntry = r.Transporters[ti].Option
	if Key(b.BillNo) == "" {
		return b, errors.New("the bill number is missing")
	}
	if b.BillDate, err = ParseDate(in.BillDate, "bill date"); err != nil {
		return b, err
	}
	if b.BillDate > today {
		return b, fmt.Errorf("the bill date %s is after today (%s)", b.BillDate, today)
	}
	if b.TaxablePaise, err = ParseRupees(in.Taxable); err != nil {
		return b, fmt.Errorf("bill freight total: %w", err)
	}
	if b.GSTRateBP, err = ParsePercent(in.GSTRate); err != nil {
		return b, fmt.Errorf("GST rate: %w", err)
	}
	if b.GSTPaise, err = ParseRupees(in.GSTAmount); err != nil {
		return b, fmt.Errorf("GST amount: %w", err)
	}
	if b.Lines, err = ParseLines(in.Lines); err != nil {
		return b, err
	}
	at := -1
	for i, o := range r.Bills {
		if o.ID == b.ID && b.ID != 0 {
			at = i
			continue
		}
		if Key(o.Transporter) == Key(b.Transporter) && Key(o.BillNo) == Key(b.BillNo) {
			return b, fmt.Errorf("bill %s from %s is already entered (dated %s): open that one instead", o.BillNo, o.Transporter, o.BillDate)
		}
	}
	if b.ID != 0 && at < 0 {
		return b, fmt.Errorf("no bill with id %d", b.ID)
	}
	if at >= 0 {
		r.Bills[at] = b
	} else {
		b.ID = r.NextID
		r.NextID++
		r.Bills = append(r.Bills, b)
	}
	return b, nil
}

// ParseLines reads the pasted bill lines, all or nothing.
func ParseLines(text string) ([]Line, error) {
	rows, err := ParseRows(text)
	if err != nil {
		return nil, err
	}
	var out []Line
	var bad []string
	for n, row := range rows {
		if n == 0 && Key(cell(row, 0)) == "LRNO" {
			continue
		}
		if len(row) != len(LineColumns) {
			bad = append(bad, fmt.Sprintf("line %d: %d columns, expected %d (%s); leave a column empty rather than leaving it out", n+1, len(row), len(LineColumns), strings.Join(LineColumns, ", ")))
			continue
		}
		l := Line{LRNo: cell(row, 0), Origin: cell(row, 1), Destination: cell(row, 2)}
		var errs []string
		if Key(l.LRNo) == "" {
			errs = append(errs, "the LR number is missing")
		}
		if Key(l.Origin) == "" || Key(l.Destination) == "" {
			errs = append(errs, "from and to are both needed")
		}
		var e error
		if l.BilledKg, e = ParseWhole(cell(row, 3), "kg"); e != nil {
			errs = append(errs, "billed kg: "+e.Error())
		}
		if l.BilledKm, e = ParseWhole(cell(row, 4), "km"); e != nil {
			errs = append(errs, "billed km: "+e.Error())
		}
		if l.RatePaise, e = ParseRupees(cell(row, 5)); e != nil {
			errs = append(errs, "rate: "+e.Error())
		}
		if l.AmountPaise, e = ParseRupees(cell(row, 6)); e != nil {
			errs = append(errs, "amount: "+e.Error())
		} else if l.AmountPaise <= 0 {
			errs = append(errs, "the line amount is missing")
		}
		if len(errs) > 0 {
			bad = append(bad, fmt.Sprintf("line %d: %s", n+1, strings.Join(errs, "; ")))
			continue
		}
		out = append(out, l)
	}
	if len(bad) > 0 {
		return nil, &RowsError{Problems: bad}
	}
	if len(out) == 0 {
		return nil, errors.New("the bill has no lines")
	}
	return out, nil
}

// DeleteBill removes one bill.
func (r *Register) DeleteBill(id int) error {
	for i, x := range r.Bills {
		if x.ID == id {
			r.Bills = append(r.Bills[:i], r.Bills[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("no bill with id %d", id)
}

// FindBill returns the bill with that id.
func (r *Register) FindBill(id int) (Bill, bool) {
	for _, x := range r.Bills {
		if x.ID == id {
			return x, true
		}
	}
	return Bill{}, false
}
