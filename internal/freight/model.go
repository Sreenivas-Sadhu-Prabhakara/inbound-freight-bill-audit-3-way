// Package freight audits a transporter's freight bill three ways: every line
// against the agreed rate contract, against the lorry receipt (LR) it claims
// to bill, and against the proof of delivery (POD) for that LR. It is pure:
// no files, no clock, no network. Money is integer paise; weights are whole
// kilograms; distances whole kilometres.
package freight

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// GSTOption is the transporter's declared GST position for goods transport.
type GSTOption string

const (
	OptRCM  GSTOption = "rcm"
	OptFC5  GSTOption = "fc5"
	OptFC18 GSTOption = "fc18"
)

// Label is how an option reads in the interface.
func (o GSTOption) Label() string {
	switch o {
	case OptRCM:
		return "not opted in: no GST on the bill, you pay 5% under reverse charge"
	case OptFC5:
		return "opted in: charges 5% itself, without input credit"
	case OptFC18:
		return "opted in: charges 18% itself, with full input credit"
	}
	return "unknown"
}

// Basis is how a contracted lane rate is charged.
type Basis string

const (
	PerTonne Basis = "per_tonne" // rate per tonne of chargeable weight
	PerKm    Basis = "per_km"    // rate per km, for the contracted lane distance
	PerTrip  Basis = "per_trip"  // fixed amount per trip (per LR)
)

// Unit is the unit a rate of this basis is quoted per.
func (b Basis) Unit() string {
	switch b {
	case PerTonne:
		return "tonne"
	case PerKm:
		return "km"
	case PerTrip:
		return "trip"
	}
	return "?"
}

// Settings are the operator's own choices, plus the State e-way bill limit.
type Settings struct {
	LineTolerancePaise int64  `json:"lineTolerancePaise"` // a line billed up to this much over contract is approved in full
	WeightToleranceKg  int64  `json:"weightToleranceKg"`  // billed weight may exceed the LR weight by this much
	GSTTolerancePaise  int64  `json:"gstTolerancePaise"`  // allowed rounding difference on a bill's GST amount
	EwayLimitPaise     int64  `json:"ewayLimitPaise"`     // consignment value above which an e-way bill number is expected
	Confirmed          bool   `json:"confirmed"`          // the operator has checked these; until then statements are DRAFT
	ConfirmedOn        string `json:"confirmedOn"`
}

// Transporter is one carrier the business pays.
type Transporter struct {
	Name   string    `json:"name"`
	GSTIN  string    `json:"gstin"`
	Option GSTOption `json:"option"`
}

// Rate is one contracted lane rate, valid for a date range.
type Rate struct {
	ID          int    `json:"id"`
	Transporter string `json:"transporter"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	Basis       Basis  `json:"basis"`
	RatePaise   int64  `json:"ratePaise"`   // per tonne, per km or per trip, by Basis
	DistanceKm  int64  `json:"distanceKm"`  // per_km only: the contracted lane distance
	MinChargeKg int64  `json:"minChargeKg"` // per_tonne only: minimum chargeable weight, 0 for none
	ValidFrom   string `json:"validFrom"`
	ValidTo     string `json:"validTo"` // empty: open-ended
}

// LR is one lorry receipt (consignment note) with its delivery proof.
type LR struct {
	Transporter string `json:"transporter"`
	LRNo        string `json:"lrNo"`
	LRDate      string `json:"lrDate"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	WeightKg    int64  `json:"weightKg"`   // actual weight on the LR or weighbridge slip
	ValuePaise  int64  `json:"valuePaise"` // consignment value incl. tax; 0 = not recorded
	EwayBillNo  string `json:"ewayBillNo"` // text: 12 digits now, 14 from January 2027
	PODOn       string `json:"podOn"`      // date the signed POD came back; empty = not received
}

// Line is one line of a freight bill, as the transporter printed it.
type Line struct {
	LRNo        string `json:"lrNo"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	BilledKg    int64  `json:"billedKg"`  // 0 = not stated
	BilledKm    int64  `json:"billedKm"`  // 0 = not stated
	RatePaise   int64  `json:"ratePaise"` // 0 = not stated
	AmountPaise int64  `json:"amountPaise"`
}

// Bill is one freight bill (the transporter's invoice) keyed in.
type Bill struct {
	ID            int       `json:"id"`
	Transporter   string    `json:"transporter"`
	BillNo        string    `json:"billNo"`
	BillDate      string    `json:"billDate"`
	TaxablePaise  int64     `json:"taxablePaise"` // freight total as printed, before GST
	GSTRateBP     int64     `json:"gstRateBP"`    // total GST rate printed (CGST+SGST or IGST)
	GSTPaise      int64     `json:"gstPaise"`     // total GST amount printed
	OptionAtEntry GSTOption `json:"optionAtEntry"`
	Lines         []Line    `json:"lines"`
	EnteredOn     string    `json:"enteredOn"`
}

// Register is everything the tool keeps.
type Register struct {
	Settings     Settings      `json:"settings"`
	Transporters []Transporter `json:"transporters"`
	Rates        []Rate        `json:"rates"`
	LRs          []LR          `json:"lrs"`
	Bills        []Bill        `json:"bills"`
	NextID       int           `json:"nextId"`
}

// New is an empty register with the default settings.
func New() *Register {
	return &Register{Settings: DefaultSettings(), NextID: 1}
}

// Normalise fills nil slices so the JSON never says null, and keeps NextID ahead of every id.
func (r *Register) Normalise() {
	if r.Transporters == nil {
		r.Transporters = []Transporter{}
	}
	if r.Rates == nil {
		r.Rates = []Rate{}
	}
	if r.LRs == nil {
		r.LRs = []LR{}
	}
	if r.Bills == nil {
		r.Bills = []Bill{}
	}
	if r.NextID < 1 {
		r.NextID = 1
	}
	for _, x := range r.Rates {
		if x.ID >= r.NextID {
			r.NextID = x.ID + 1
		}
	}
	for _, x := range r.Bills {
		if x.ID >= r.NextID {
			r.NextID = x.ID + 1
		}
	}
}

// Key folds case, spaces and punctuation away, so "Pune ", "PUNE." and
// "pune" are one place and "LR-0123" and "lr 0123" are one receipt.
func Key(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}

// LRKey is Key for an LR number, also dropping a leading "LR", "LR No" or
// "No" label, so "LR No. 4101", "lr-4101" and "4101" are one receipt.
func LRKey(s string) string {
	k := Key(s)
	for _, label := range []string{"LRNO", "LR", "NO"} {
		if rest := strings.TrimPrefix(k, label); rest != k && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			return rest
		}
	}
	return k
}

// LooseKey is LRKey that also drops leading zeros of every number, so
// "0123" and "123" meet. It is used only to point out look-alikes, never to
// match.
func LooseKey(s string) string {
	k := LRKey(s)
	var b strings.Builder
	prevDigit := false
	for i, r := range k {
		if r == '0' && !prevDigit && i+1 < len(k) && unicode.IsDigit(rune(k[i+1])) {
			continue
		}
		prevDigit = unicode.IsDigit(r)
		b.WriteRune(r)
	}
	return b.String()
}

func laneKey(origin, destination string) string { return Key(origin) + ">" + Key(destination) }

// Clone is a deep copy, through JSON so no slice is shared.
func (r *Register) Clone() *Register {
	raw, err := json.Marshal(r)
	out := New()
	if err == nil && json.Unmarshal(raw, out) == nil {
		out.Normalise()
		return out
	}
	panic("freight: a register that cannot round-trip through JSON: " + fmt.Sprint(err))
}
