package freight

import (
	"fmt"
	"sort"
	"strings"
)

// Severity says what a finding does to the money.
const (
	Hold  = "hold"  // the whole line (or bill) is withheld until resolved
	Short = "short" // the line is paid at contract and the excess withheld
	Note  = "note"  // shown, changes nothing
)

// Flag is one finding on a line or a bill.
type Flag struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// LineAudit is one bill line matched three ways.
type LineAudit struct {
	No            int    `json:"no"`
	LRNo          string `json:"lrNo"`
	Lane          string `json:"lane"`
	RateID        int    `json:"rateId"` // 0: no contract rate found
	RateText      string `json:"rateText"`
	PricedOn      string `json:"pricedOn"`
	PricedBy      string `json:"pricedBy"`
	ChargeText    string `json:"chargeText"`
	HasExpected   bool   `json:"hasExpected"`
	BilledPaise   int64  `json:"billedPaise"`
	ExpectedPaise int64  `json:"expectedPaise"`
	ApprovedPaise int64  `json:"approvedPaise"`
	DisputedPaise int64  `json:"disputedPaise"`
	Status        string `json:"status"` // ok, short, hold
	Flags         []Flag `json:"flags"`
}

// BillAudit is a whole bill audited, and the statement drawn from it.
type BillAudit struct {
	Bill               Bill        `json:"bill"`
	OptionLabel        string      `json:"optionLabel"`
	Lines              []LineAudit `json:"lines"`
	BillFlags          []Flag      `json:"billFlags"`
	Held               bool        `json:"held"`
	BilledPaise        int64       `json:"billedPaise"`
	ApprovedPaise      int64       `json:"approvedPaise"`
	DisputedPaise      int64       `json:"disputedPaise"`
	GSTOnApprovedPaise int64       `json:"gstOnApprovedPaise"`
	RCMPaise           int64       `json:"rcmPaise"`
	PayablePaise       int64       `json:"payablePaise"`
	OKLines            int         `json:"okLines"`
	ShortLines         int         `json:"shortLines"`
	HeldLines          int         `json:"heldLines"`
	Draft              bool        `json:"draft"`
	DraftReasons       []string    `json:"draftReasons"`
	Notes              []string    `json:"notes"`
}

// TDSNote is printed on every statement: the tool does not compute TDS.
const TDSNote = "Amounts are before TDS. This tool does not work out contractor TDS under section 393(1) Table Sl. No. 6(i) of the Income-tax Act 2025 (old section 194C, codes 1023/1024), which depends on your own entity type and turnover and on the transporter's PAN and ten-vehicle declaration."

type occurrence struct {
	billID   int
	billNo   string
	billDate string
	line     int
	lrNo     string
}

func (o occurrence) String() string {
	return fmt.Sprintf("bill %s dated %s, line %d", o.billNo, o.billDate, o.line+1)
}

// occurrences groups every billed line by transporter and LR, oldest bill
// first. The order comes from the bill date and number, never from the order
// bills were keyed in, so entering last month's bill late gives the same
// answer as entering it on time.
func (r *Register) occurrences(key func(string) string) map[string][]occurrence {
	m := map[string][]occurrence{}
	for _, b := range r.Bills {
		for i, l := range b.Lines {
			k := Key(b.Transporter) + "|" + key(l.LRNo)
			m[k] = append(m[k], occurrence{b.ID, b.BillNo, b.BillDate, i, l.LRNo})
		}
	}
	for _, list := range m {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.billDate != b.billDate {
				return a.billDate < b.billDate
			}
			if Key(a.billNo) != Key(b.billNo) {
				return Key(a.billNo) < Key(b.billNo)
			}
			return a.line < b.line
		})
	}
	return m
}

// rateFor finds the one contract rate for this transporter and lane on a date.
func (r *Register) rateFor(transporter, origin, destination, on string) (Rate, bool) {
	t, lane := Key(transporter), laneKey(origin, destination)
	for _, x := range r.Rates {
		if Key(x.Transporter) == t && laneKey(x.Origin, x.Destination) == lane && x.ValidFrom <= on && (x.ValidTo == "" || on <= x.ValidTo) {
			return x, true
		}
	}
	return Rate{}, false
}

// noRateReason explains a lane with no rate, naming what is close, so "Pune"
// against a contract for "Poona" is visible instead of silently unmatched.
func (r *Register) noRateReason(transporter, origin, destination, on string) string {
	t, lane := Key(transporter), laneKey(origin, destination)
	var sameLane, close []string
	for _, x := range r.Rates {
		if Key(x.Transporter) != t {
			continue
		}
		if laneKey(x.Origin, x.Destination) == lane {
			sameLane = append(sameLane, span(x))
		} else if Key(x.Origin) == Key(origin) || Key(x.Destination) == Key(destination) {
			close = append(close, x.Origin+" to "+x.Destination)
		}
	}
	msg := fmt.Sprintf("No contract rate for %s to %s on %s.", origin, destination, on)
	if len(sameLane) > 0 {
		return msg + " This lane's contract rates are valid " + strings.Join(sameLane, "; ") + ", and none covers that date."
	}
	if len(close) > 0 {
		return msg + " Contract lanes that share a place: " + strings.Join(close, "; ") + ". Check the bill or the contract spelling."
	}
	return msg + " This transporter has no contract for that lane."
}

// RateText describes a rate in words.
func RateText(x Rate) string {
	s := FormatRupees(x.RatePaise) + " per " + x.Basis.Unit()
	switch x.Basis {
	case PerKm:
		s += fmt.Sprintf(" for %s", FormatQty(x.DistanceKm, "km"))
	case PerTonne:
		if x.MinChargeKg > 0 {
			s += fmt.Sprintf(", minimum %s", FormatQty(x.MinChargeKg, "kg"))
		}
	}
	return s + ", valid " + span(x)
}

// Audit matches every line of one bill and draws up its statement.
func (r *Register) Audit(billID int) (BillAudit, error) {
	b, ok := r.FindBill(billID)
	if !ok {
		return BillAudit{}, fmt.Errorf("no bill with id %d", billID)
	}
	a := BillAudit{Bill: b, OptionLabel: b.OptionAtEntry.Label(), Lines: []LineAudit{}, BillFlags: []Flag{}, DraftReasons: []string{}, Notes: []string{TDSNote}}
	exact := r.occurrences(LRKey)
	loose := r.occurrences(LooseKey)
	var lineSum int64
	for i, l := range b.Lines {
		la := r.auditLine(b, i, l, exact, loose)
		a.Lines = append(a.Lines, la)
		lineSum += l.AmountPaise
	}

	billFlag := func(sev, code, msg string) { a.BillFlags = append(a.BillFlags, Flag{code, sev, msg}) }
	if lineSum != b.TaxablePaise {
		billFlag(Hold, "bill_total", fmt.Sprintf("The bill's freight total is %s but its lines add up to %s.", FormatRupees(b.TaxablePaise), FormatRupees(lineSum)))
	}
	r.auditGST(b, billFlag)
	for _, f := range a.BillFlags {
		if f.Severity == Hold {
			a.Held = true
		}
	}

	for i := range a.Lines {
		la := &a.Lines[i]
		if a.Held {
			la.ApprovedPaise, la.DisputedPaise = 0, la.BilledPaise
		}
		a.BilledPaise += la.BilledPaise
		a.ApprovedPaise += la.ApprovedPaise
		switch la.Status {
		case Hold:
			a.HeldLines++
		case Short:
			a.ShortLines++
		default:
			a.OKLines++
		}
	}
	a.DisputedPaise = a.BilledPaise - a.ApprovedPaise
	if b.GSTRateBP > 0 {
		a.GSTOnApprovedPaise = MulDivHalfUp(a.ApprovedPaise, b.GSTRateBP, 10000)
		if a.DisputedPaise > 0 {
			a.Notes = append(a.Notes, "GST is shown on the approved freight only: ask the transporter for a credit note for the disputed amount and its GST.")
		}
	}
	if b.OptionAtEntry == OptRCM && b.GSTRateBP == 0 {
		a.RCMPaise = MulDivHalfUp(a.ApprovedPaise, RCMRateBP, 10000)
		note := fmt.Sprintf("Reverse charge: you pay GST of %s (5%% of the approved freight) to the government yourself, not to the transporter.", FormatRupees(a.RCMPaise))
		if a.DisputedPaise > 0 {
			// CGST Act s.13(3): the time of supply is the earlier of payment and the day after 60 days from the invoice.
			note += fmt.Sprintf(" The disputed %s is still on the transporter's bill: unless a credit note or revised bill removes it, reverse charge of %s on it also falls due on the day after 60 days from the bill date, paid or not (CGST Act section 13(3)).",
				FormatRupees(a.DisputedPaise), FormatRupees(MulDivHalfUp(a.DisputedPaise, RCMRateBP, 10000)))
		}
		a.Notes = append(a.Notes, note)
	}
	a.PayablePaise = a.ApprovedPaise + a.GSTOnApprovedPaise
	if !r.Settings.Confirmed {
		a.Draft = true
		a.DraftReasons = append(a.DraftReasons, "the tolerances and the e-way bill limit under Settings have not been confirmed")
	}
	return a, nil
}

func (r *Register) auditGST(b Bill, flag func(sev, code, msg string)) {
	if b.BillDate < GTARateChangeDate {
		flag(Note, "gst_unchecked", fmt.Sprintf("The bill is dated before %s, when the GTA rates changed: its GST rate was not checked.", GTARateChangeDate))
	} else {
		want := OptionRateBP[b.OptionAtEntry]
		switch {
		case b.GSTRateBP == RetiredRateBP:
			flag(Hold, "gst_12", fmt.Sprintf("The bill charges 12%% GST. The 12%% GTA option ended on %s: a GTA bill now shows 5%% under reverse charge, 5%% charged by an opted-in GTA, or 18%% with credit. Ask for a corrected bill.", GTARateChangeDate))
		case b.GSTRateBP != want && b.OptionAtEntry == OptRCM:
			flag(Hold, "gst_option", fmt.Sprintf("The transporter is recorded as not opted in (reverse charge, no GST on the bill), but the bill charges %s. If it has given you its opt-in declaration, change its GST option and save this bill again; otherwise it is charging GST that you owe under reverse charge.", FormatPercent(b.GSTRateBP)))
		case b.GSTRateBP != want:
			flag(Hold, "gst_option", fmt.Sprintf("The transporter is recorded as %s, so the bill should show %s, but it shows %s.", b.OptionAtEntry.Label(), FormatPercent(want), FormatPercent(b.GSTRateBP)))
		}
	}
	expected := MulDivHalfUp(b.TaxablePaise, b.GSTRateBP, 10000)
	if diff := abs(b.GSTPaise - expected); diff > r.Settings.GSTTolerancePaise {
		flag(Hold, "gst_amount", fmt.Sprintf("The bill's GST is %s; %s of %s is %s, a difference of %s.", FormatRupees(b.GSTPaise), FormatPercent(b.GSTRateBP), FormatRupees(b.TaxablePaise), FormatRupees(expected), FormatRupees(diff)))
	}
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

func (r *Register) auditLine(b Bill, i int, l Line, exact, loose map[string][]occurrence) LineAudit {
	la := LineAudit{No: i + 1, LRNo: l.LRNo, Lane: l.Origin + " to " + l.Destination, BilledPaise: l.AmountPaise, Flags: []Flag{}}
	add := func(sev, code, msg string) { la.Flags = append(la.Flags, Flag{code, sev, msg}) }
	s := r.Settings

	// 1. The LR and its POD.
	var lr *LR
	if at := r.findLR(b.Transporter, l.LRNo); at >= 0 {
		lr = &r.LRs[at]
	}
	if lr == nil {
		owner := ""
		for _, x := range r.LRs {
			if LRKey(x.LRNo) == LRKey(l.LRNo) {
				owner = x.Transporter
			}
		}
		if owner != "" {
			add(Hold, "lr_other_transporter", fmt.Sprintf("LR %s is in the register under %s, not %s.", l.LRNo, owner, b.Transporter))
		} else {
			msg := fmt.Sprintf("LR %s is not in the LR register: nothing shows this consignment was booked with %s.", l.LRNo, b.Transporter)
			for _, x := range r.LRs {
				if Key(x.Transporter) == Key(b.Transporter) && LooseKey(x.LRNo) == LooseKey(l.LRNo) {
					msg += fmt.Sprintf(" The register has LR %s, which looks the same apart from zeros.", x.LRNo)
				}
			}
			add(Hold, "missing_lr", msg)
		}
	} else {
		if lr.PODOn == "" {
			add(Hold, "missing_pod", fmt.Sprintf("No proof of delivery is recorded for LR %s: delivery is not proven.", lr.LRNo))
		}
		if laneKey(lr.Origin, lr.Destination) != laneKey(l.Origin, l.Destination) {
			add(Hold, "lane_mismatch", fmt.Sprintf("The bill says %s to %s, but LR %s says %s to %s.", l.Origin, l.Destination, lr.LRNo, lr.Origin, lr.Destination))
		}
		switch {
		case lr.EwayBillNo != "":
		case lr.ValuePaise > s.EwayLimitPaise:
			add(Note, "eway_missing", fmt.Sprintf("The consignment value %s is above the e-way bill limit of %s and no e-way bill number is recorded on LR %s. Credit on this freight may be questioned.", FormatRupees(lr.ValuePaise), FormatRupees(s.EwayLimitPaise), lr.LRNo))
		case lr.ValuePaise == 0:
			add(Note, "eway_unchecked", fmt.Sprintf("LR %s has no e-way bill number and no consignment value, so whether it needed one was not checked.", lr.LRNo))
		}
	}

	// 2. Billed before?
	k := Key(b.Transporter) + "|" + LRKey(l.LRNo)
	if list := exact[k]; len(list) > 1 {
		var others []string
		first := list[0].billID == b.ID && list[0].line == i
		for _, o := range list {
			if !(o.billID == b.ID && o.line == i) {
				others = append(others, o.String())
			}
		}
		if first {
			add(Note, "billed_again", fmt.Sprintf("LR %s is billed again on %s. This is its first billing; make sure it was not already paid under a later bill.", l.LRNo, strings.Join(others, "; ")))
		} else {
			add(Hold, "duplicate_lr", fmt.Sprintf("LR %s was already billed on %s.", l.LRNo, list[0]))
		}
	}
	lk := Key(b.Transporter) + "|" + LooseKey(l.LRNo)
	for _, o := range loose[lk] {
		if LRKey(o.lrNo) != LRKey(l.LRNo) {
			add(Note, "lookalike_lr", fmt.Sprintf("LR %s on %s looks like this one (%s) apart from zeros: check it is not the same consignment.", o.lrNo, o, l.LRNo))
		}
	}

	// 3. The contract.
	la.PricedOn, la.PricedBy = b.BillDate, "bill date (no LR found)"
	if lr != nil {
		la.PricedOn, la.PricedBy = lr.LRDate, "LR date"
	}
	rate, ok := r.rateFor(b.Transporter, l.Origin, l.Destination, la.PricedOn)
	if !ok {
		add(Hold, "no_rate", r.noRateReason(b.Transporter, l.Origin, l.Destination, la.PricedOn))
		return finish(la, s)
	}
	la.RateID, la.RateText, la.HasExpected = rate.ID, RateText(rate), true

	var qty int64 // the billed quantity, for checking the bill's own arithmetic
	switch rate.Basis {
	case PerTonne:
		allowed := rate.MinChargeKg
		if lr != nil && lr.WeightKg > allowed {
			allowed = lr.WeightKg
		}
		if lr == nil && l.BilledKg > allowed {
			allowed = l.BilledKg // nothing to weigh it against; the line is held anyway
		}
		charge := allowed
		ceiling := allowed + s.WeightToleranceKg
		if lr != nil {
			ceiling = max(allowed, lr.WeightKg+s.WeightToleranceKg) // the tolerance is for weighing against the LR, never on top of the contract minimum
		}
		if l.BilledKg > 0 {
			switch {
			case l.BilledKg > ceiling:
				add(Short, "over_weight", fmt.Sprintf("Billed %s, but the most chargeable is %s (LR weight %s%s). %s over.",
					FormatQty(l.BilledKg, "kg"), FormatQty(allowed, "kg"), FormatQty(lrWeight(lr), "kg"), minText(rate), FormatQty(l.BilledKg-allowed, "kg")))
			case l.BilledKg > allowed:
				charge = l.BilledKg
				add(Note, "weight_tolerance", fmt.Sprintf("Billed %s against %s chargeable: within your weight tolerance of %s.", FormatQty(l.BilledKg, "kg"), FormatQty(allowed, "kg"), FormatQty(s.WeightToleranceKg, "kg")))
			default:
				charge = max(l.BilledKg, rate.MinChargeKg)
			}
		}
		la.ExpectedPaise = MulDivHalfUp(rate.RatePaise, charge, 1000)
		la.ChargeText = fmt.Sprintf("%s at %s per tonne", FormatQty(charge, "kg"), FormatRupees(rate.RatePaise))
		qty = l.BilledKg
	case PerKm:
		if l.BilledKm > rate.DistanceKm {
			add(Short, "over_distance", fmt.Sprintf("Billed %s, but the contracted lane distance is %s.", FormatQty(l.BilledKm, "km"), FormatQty(rate.DistanceKm, "km")))
		}
		la.ExpectedPaise = MulDivHalfUp(rate.RatePaise, rate.DistanceKm, 1)
		la.ChargeText = fmt.Sprintf("%s at %s per km", FormatQty(rate.DistanceKm, "km"), FormatRupees(rate.RatePaise))
		qty = l.BilledKm
	case PerTrip:
		la.ExpectedPaise = rate.RatePaise
		la.ChargeText = "1 trip at " + FormatRupees(rate.RatePaise)
		qty = 1
	}

	if l.RatePaise > rate.RatePaise {
		add(Short, "rate_over", fmt.Sprintf("Billed at %s per %s; the contract rate is %s.", FormatRupees(l.RatePaise), rate.Basis.Unit(), FormatRupees(rate.RatePaise)))
	} else if l.RatePaise > 0 && l.RatePaise < rate.RatePaise {
		add(Note, "rate_under", fmt.Sprintf("Billed at %s per %s, below the contract rate of %s.", FormatRupees(l.RatePaise), rate.Basis.Unit(), FormatRupees(rate.RatePaise)))
	}
	if l.RatePaise > 0 && qty > 0 {
		own := MulDivHalfUp(l.RatePaise, qty, 1)
		if rate.Basis == PerTonne {
			own = MulDivHalfUp(l.RatePaise, qty, 1000)
		}
		// One rupee covers a bill that rounds each line to the rupee.
		if abs(own-l.AmountPaise) >= 100 {
			add(Note, "arithmetic", fmt.Sprintf("The bill's own rate times quantity comes to %s, not the %s it charges.", FormatRupees(own), FormatRupees(l.AmountPaise)))
		}
	}

	over := l.AmountPaise - la.ExpectedPaise
	switch {
	case over > s.LineTolerancePaise:
		add(Short, "over_contract", fmt.Sprintf("Billed %s; the contract works out to %s. %s withheld.", FormatRupees(l.AmountPaise), FormatRupees(la.ExpectedPaise), FormatRupees(over)))
	case over > 0:
		add(Note, "amount_tolerance", fmt.Sprintf("Billed %s over the contract's %s, which is within your line tolerance of %s, so it is approved in full.", FormatRupees(over), FormatRupees(la.ExpectedPaise), FormatRupees(s.LineTolerancePaise)))
	case over < 0:
		add(Note, "under_contract", fmt.Sprintf("Billed %s less than the contract's %s; only what was billed is approved.", FormatRupees(-over), FormatRupees(la.ExpectedPaise)))
	}
	return finish(la, s)
}

// finish turns the findings into the money: any hold withholds the whole line;
// otherwise a line billed over contract (beyond tolerance) is paid at contract.
func finish(la LineAudit, s Settings) LineAudit {
	la.Status = "ok"
	for _, f := range la.Flags {
		if f.Severity == Hold {
			la.Status = Hold
		} else if f.Severity == Short && la.Status != Hold {
			la.Status = Short
		}
	}
	switch {
	case la.Status == Hold:
		la.ApprovedPaise = 0
	case la.BilledPaise-la.ExpectedPaise > s.LineTolerancePaise:
		la.ApprovedPaise = la.ExpectedPaise
	default:
		la.ApprovedPaise = la.BilledPaise
	}
	// A short flag (rate, weight or distance) that the amount does not bear out
	// leaves the line paid in full; the flag still shows.
	if la.Status == Short && la.ApprovedPaise == la.BilledPaise {
		la.Status = "ok"
		for i := range la.Flags {
			if la.Flags[i].Severity == Short {
				la.Flags[i].Severity = Note
			}
		}
	}
	la.DisputedPaise = la.BilledPaise - la.ApprovedPaise
	return la
}

func lrWeight(lr *LR) int64 {
	if lr == nil {
		return 0
	}
	return lr.WeightKg
}

func minText(x Rate) string {
	if x.MinChargeKg > 0 {
		return ", contract minimum " + FormatQty(x.MinChargeKg, "kg")
	}
	return ""
}
