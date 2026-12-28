package freight

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

const today = "2026-12-29"

// must fails the test (by panicking, which go test reports with the line) on an error.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// worked builds the docs page's made-up example. Hand calculation:
//
//	line 1  LR 4101 Bhiwandi-Pune per tonne Rs 1,850, min 9,000 kg; LR weight 9,540 kg; billed 9,800 kg
//	        contract 9.540 t x 1,850 = 17,649.00; billed 18,130.00 -> approve 17,649.00, dispute 481.00
//	line 2  LR 4102 same lane; LR weight 7,200 kg, below the 9,000 kg minimum; billed 9,000 kg
//	        contract 9.000 t x 1,850 = 16,650.00; billed 16,650.00 -> approve in full
//	line 3  LR 4103 Bhiwandi-Nashik per trip 14,500.00; no POD -> hold 14,500.00
//	line 4  LR 4104 Bhiwandi-Surat Rs 52/km for 280 km; billed 310 km = 16,120.00
//	        contract 280 x 52 = 14,560.00 -> approve 14,560.00, dispute 1,560.00
//	line 5  LR 4101 again -> duplicate, hold 17,649.00
//	billed 83,049.00; approved 17,649 + 16,650 + 14,560 = 48,859.00; disputed 34,190.00
//	reverse charge: 5% of 48,859.00 = 2,442.95, paid to the government, not the transporter
func worked(t *testing.T) (*Register, Bill) {
	t.Helper()
	r := New()
	must(r.PutTransporter(TransporterInput{Name: "Sri Balaji Roadways", Option: "rcm"}))
	must(r.PutRate(RateInput{Transporter: "Sri Balaji Roadways", Origin: "Bhiwandi", Destination: "Pune", Basis: "per_tonne", Rate: "1,850", MinChargeKg: "9,000", ValidFrom: "2026-10-01"}))
	must(r.PutRate(RateInput{Transporter: "Sri Balaji Roadways", Origin: "Bhiwandi", Destination: "Nashik", Basis: "per_trip", Rate: "14500", ValidFrom: "2026-10-01"}))
	must(r.PutRate(RateInput{Transporter: "Sri Balaji Roadways", Origin: "Bhiwandi", Destination: "Surat", Basis: "per_km", Rate: "52", DistanceKm: "280", ValidFrom: "2026-10-01"}))
	lrs := must(r.ParseLRRows(LRRowsInput{Transporter: "Sri Balaji Roadways", Rows: "LR no,LR date,from,to,weight kg,value,eway,pod\n" +
		"4101,2026-11-03,Bhiwandi,Pune,9540,\"6,20,000\",381234567890,2026-11-05\n" +
		"4102,2026-11-04,Bhiwandi,Pune,7200,,38123456789012,2026-11-06\n" +
		"4103,2026-11-07,Bhiwandi,Nashik,8000,,381234567891,\n" +
		"4104,2026-11-10,Bhiwandi,Surat,5000,,381234567892,2026-11-12\n"}, today))
	for _, x := range lrs {
		r.PutLR(x)
	}
	b := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "SBR/1123", BillDate: "2026-11-30", Taxable: "83,049.00", GSTRate: "0", GSTAmount: "0",
		Lines: "4101\tBhiwandi\tPune\t9800\t\t1850\t18130\n" +
			"4102\tBhiwandi\tPune\t9000\t\t1850\t16650\n" +
			"4103\tBhiwandi\tNashik\t\t\t\t14500\n" +
			"4104\tBhiwandi\tSurat\t\t310\t52\t16120\n" +
			"4101\tBhiwandi\tPune\t9540\t\t1850\t17649\n"}, today))
	return r, b
}

func has(flags []Flag, code string) *Flag {
	for i := range flags {
		if flags[i].Code == code {
			return &flags[i]
		}
	}
	return nil
}

func TestWorkedExampleMatchesTheHandCalculation(t *testing.T) {
	r, b := worked(t)
	a := must(r.Audit(b.ID))
	want := []struct {
		status             string
		approved, disputed int64
		code               string
	}{
		{Short, 17649_00, 481_00, "over_weight"},
		{"ok", 16650_00, 0, ""},
		{Hold, 0, 14500_00, "missing_pod"},
		{Short, 14560_00, 1560_00, "over_distance"},
		{Hold, 0, 17649_00, "duplicate_lr"},
	}
	for i, w := range want {
		l := a.Lines[i]
		if l.Status != w.status || l.ApprovedPaise != w.approved || l.DisputedPaise != w.disputed {
			t.Errorf("line %d: %s approved %d disputed %d; want %s %d %d (%v)", i+1, l.Status, l.ApprovedPaise, l.DisputedPaise, w.status, w.approved, w.disputed, l.Flags)
		}
		if w.code != "" && has(l.Flags, w.code) == nil {
			t.Errorf("line %d: no %s flag in %v", i+1, w.code, l.Flags)
		}
	}
	if a.BilledPaise != 83049_00 || a.ApprovedPaise != 48859_00 || a.DisputedPaise != 34190_00 {
		t.Errorf("totals: billed %d approved %d disputed %d", a.BilledPaise, a.ApprovedPaise, a.DisputedPaise)
	}
	if a.Held || len(a.BillFlags) != 0 {
		t.Errorf("bill-level findings on a clean header: %v", a.BillFlags)
	}
	if a.RCMPaise != 2442_95 || a.GSTOnApprovedPaise != 0 || a.PayablePaise != 48859_00 {
		t.Errorf("RCM %d, GST on approved %d, payable %d", a.RCMPaise, a.GSTOnApprovedPaise, a.PayablePaise)
	}
	if !a.Draft {
		t.Error("a statement with unconfirmed settings must be DRAFT")
	}
	// The first billing of LR 4101 is approved, but it carries a warning that it was billed again.
	if has(a.Lines[0].Flags, "billed_again") == nil {
		t.Errorf("line 1 does not say LR 4101 is billed again: %v", a.Lines[0].Flags)
	}
}

// Review: the reverse-charge note said a disputed amount adds to the liability
// only if it is later paid. Under CGST Act s.13(3) the time of supply under
// reverse charge is also the day after 60 days from the invoice, paid or not,
// so the note must say what falls due on the disputed freight unless a credit
// note removes it. Worked example: 5% of 34,190.00 disputed = 1,709.50.
func TestReverseChargeNoteSaysTheDisputedPartFallsDueUnpaid(t *testing.T) {
	r, b := worked(t)
	a := must(r.Audit(b.ID))
	var note string
	for _, n := range a.Notes {
		if strings.HasPrefix(n, "Reverse charge") {
			note = n
		}
	}
	for _, want := range []string{"Rs 2,442.95", "Rs 1,709.50", "Rs 34,190.00", "credit note", "60 days", "13(3)"} {
		if !strings.Contains(note, want) {
			t.Errorf("reverse-charge note lacks %q: %s", want, note)
		}
	}
	if strings.Contains(note, "later pay") {
		t.Errorf("the note still says the disputed part counts only once paid: %s", note)
	}
}

// Hazard 3: a missing LR, an LR of another transporter or a lane that differs
// from the LR must withhold the line, never pass it.
func TestMissingOrForeignLRHoldsTheLine(t *testing.T) {
	r, _ := worked(t)
	must(r.PutTransporter(TransporterInput{Name: "Other Carriers", Option: "rcm"}))
	x := must(r.ParseLR(LRInput{Transporter: "Other Carriers", LRNo: "7001", LRDate: "2026-11-02", Origin: "Bhiwandi", Destination: "Pune", WeightKg: "9000", PODOn: "2026-11-04"}, today))
	r.PutLR(x)
	b := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "SBR/1124", BillDate: "2026-12-01", Taxable: "50,000", GSTRate: "0", GSTAmount: "0",
		Lines: "9999,Bhiwandi,Pune,9000,,1850,16650\n7001,Bhiwandi,Pune,9000,,1850,16650\n04102,Bhiwandi,Nashik,,,,16700"}, today))
	a := must(r.Audit(b.ID))
	if l := a.Lines[0]; l.Status != Hold || has(l.Flags, "missing_lr") == nil || l.ApprovedPaise != 0 {
		t.Errorf("unknown LR: %+v", l)
	}
	if l := a.Lines[1]; l.Status != Hold || has(l.Flags, "lr_other_transporter") == nil {
		t.Errorf("another transporter's LR: %+v", l)
	}
	l := a.Lines[2]
	if f := has(l.Flags, "missing_lr"); f == nil || !strings.Contains(f.Message, "LR 4102") {
		t.Errorf("04102 should be held and point at the look-alike 4102: %v", l.Flags)
	}
	if a.ApprovedPaise != 0 {
		t.Errorf("approved %d with no valid LR on any line", a.ApprovedPaise)
	}
	// Lines add to 50,000.00 exactly, so the only bill-level finding would be GST.
	if a.Held {
		t.Errorf("bill held: %v", a.BillFlags)
	}
}

func TestLaneMismatchWithTheLRHolds(t *testing.T) {
	r, _ := worked(t)
	b := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "X1", BillDate: "2026-12-01", Taxable: "14500", Lines: "4104,Bhiwandi,Nashik,,,,14500"}, today))
	a := must(r.Audit(b.ID))
	if has(a.Lines[0].Flags, "lane_mismatch") == nil || a.Lines[0].Status != Hold {
		t.Errorf("bill lane Nashik against LR lane Surat: %v", a.Lines[0].Flags)
	}
}

// Hazard 1: places typed two ways match; a lane with no rate is held and names
// the close contract lanes; the rate is chosen by the LR date.
func TestLaneTypedTwoWaysStillMatchesAndMissesNameLookalikes(t *testing.T) {
	r, _ := worked(t)
	x := must(r.ParseLR(LRInput{Transporter: "sri balaji roadways.", LRNo: "4201", LRDate: "2026-11-20", Origin: " bhiwandi", Destination: "PUNE.", WeightKg: "9000", PODOn: "2026-11-22"}, today))
	r.PutLR(x)
	y := must(r.ParseLR(LRInput{Transporter: "Sri Balaji Roadways", LRNo: "4202", LRDate: "2026-11-20", Origin: "Bhiwandi", Destination: "Poona", WeightKg: "9000", PODOn: "2026-11-22"}, today))
	r.PutLR(y)
	b := must(r.PutBill(BillInput{Transporter: "SRI BALAJI ROADWAYS", BillNo: "X2", BillDate: "2026-12-01", Taxable: "33300",
		Lines: "4201,BHIWANDI,pune,9000,,1850,16650\n4202,Bhiwandi,Poona,9000,,1850,16650"}, today))
	a := must(r.Audit(b.ID))
	if a.Lines[0].Status != "ok" || a.Lines[0].ApprovedPaise != 16650_00 {
		t.Errorf("BHIWANDI to pune should meet the Bhiwandi to Pune rate: %+v", a.Lines[0])
	}
	f := has(a.Lines[1].Flags, "no_rate")
	if f == nil || a.Lines[1].Status != Hold || !strings.Contains(f.Message, "Bhiwandi to Pune") {
		t.Errorf("Poona should be held and name the close lane Bhiwandi to Pune: %v", a.Lines[1].Flags)
	}
}

func TestRateIsChosenByTheLRDate(t *testing.T) {
	r := New()
	must(r.PutTransporter(TransporterInput{Name: "T", Option: "rcm"}))
	must(r.PutRate(RateInput{Transporter: "T", Origin: "A", Destination: "B", Basis: "per_trip", Rate: "10000", ValidFrom: "2026-10-01", ValidTo: "2026-10-31"}))
	must(r.PutRate(RateInput{Transporter: "T", Origin: "A", Destination: "B", Basis: "per_trip", Rate: "11000", ValidFrom: "2026-11-01"}))
	// Overlapping rates are refused, so a date can only ever have one price.
	if _, err := r.PutRate(RateInput{Transporter: "T", Origin: "a", Destination: "b.", Basis: "per_trip", Rate: "12000", ValidFrom: "2026-10-15", ValidTo: "2026-11-15"}); err == nil {
		t.Fatal("an overlapping rate was accepted")
	}
	for _, lr := range []LRInput{{LRNo: "1", LRDate: "2026-10-31"}, {LRNo: "2", LRDate: "2026-11-01"}, {LRNo: "3", LRDate: "2026-09-30"}} {
		lr.Transporter, lr.Origin, lr.Destination, lr.WeightKg, lr.PODOn = "T", "A", "B", "1000", "2026-11-05"
		r.PutLR(must(r.ParseLR(lr, today)))
	}
	b := must(r.PutBill(BillInput{Transporter: "T", BillNo: "B1", BillDate: "2026-11-30", Taxable: "33000", Lines: "1,A,B,,,,11000\n2,A,B,,,,11000\n3,A,B,,,,11000"}, today))
	a := must(r.Audit(b.ID))
	if l := a.Lines[0]; l.ExpectedPaise != 10000_00 || l.ApprovedPaise != 10000_00 || l.PricedOn != "2026-10-31" {
		t.Errorf("LR of 31 Oct billed in a November bill must be priced at the October rate: %+v", l)
	}
	if l := a.Lines[1]; l.ExpectedPaise != 11000_00 || l.Status != "ok" {
		t.Errorf("LR of 1 Nov: %+v", l)
	}
	if f := has(a.Lines[2].Flags, "no_rate"); f == nil || !strings.Contains(f.Message, "none covers that date") {
		t.Errorf("LR before any rate: %v", a.Lines[2].Flags)
	}
}

// Hazard 2: duplicates are found however the LR is typed, across bills, and the
// answer does not depend on the order the bills were keyed in.
func TestDuplicateLRIsFoundAcrossBillsWhateverTheEntryOrder(t *testing.T) {
	build := func(octFirst bool) (*Register, int, int) {
		r, _ := worked(t)
		oct := BillInput{Transporter: "Sri Balaji Roadways", BillNo: "SBR/1101", BillDate: "2026-11-15", Taxable: "17649", Lines: "lr-4101,Bhiwandi,Pune,9540,,1850,17649"}
		dec := BillInput{Transporter: "Sri Balaji Roadways", BillNo: "SBR/1201", BillDate: "2026-12-10", Taxable: "17649", Lines: "LR 4101,Bhiwandi,Pune,9540,,1850,17649"}
		var o, d Bill
		if octFirst {
			o = must(r.PutBill(oct, today))
			d = must(r.PutBill(dec, today))
		} else {
			d = must(r.PutBill(dec, today))
			o = must(r.PutBill(oct, today))
		}
		return r, o.ID, d.ID
	}
	for _, order := range []bool{true, false} {
		r, early, late := build(order)
		ea := must(r.Audit(early))
		la := must(r.Audit(late))
		// lr-4101 on 15 Nov is the first billing; SBR/1123 (30 Nov) and SBR/1201 are repeats.
		if ea.Lines[0].Status != Short && ea.Lines[0].Status != "ok" {
			t.Errorf("order %v: the earliest billing of LR 4101 was %s: %v", order, ea.Lines[0].Status, ea.Lines[0].Flags)
		}
		if f := has(la.Lines[0].Flags, "duplicate_lr"); f == nil || !strings.Contains(f.Message, "SBR/1101") {
			t.Errorf("order %v: the December billing of LR 4101 is not held as a repeat of SBR/1101: %v", order, la.Lines[0].Flags)
		}
	}
}

func TestLookalikeLRIsPointedOut(t *testing.T) {
	r, b := worked(t)
	b2 := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "X3", BillDate: "2026-12-01", Taxable: "100", Lines: "04103,Bhiwandi,Nashik,,,,100"}, today))
	a := must(r.Audit(b2.ID))
	if has(a.Lines[0].Flags, "lookalike_lr") == nil {
		t.Errorf("04103 next to 4103 on %s: %v", b.BillNo, a.Lines[0].Flags)
	}
}

// Hazard 5: the three valid GTA cases, the retired 12%, and the amount.
func TestGSTCases(t *testing.T) {
	cases := []struct {
		option, date, rate, amount string
		held                       bool
		code                       string
		rcm, gst                   int64
	}{
		{"rcm", "2026-11-30", "0", "0", false, "", 50_00, 0},
		{"rcm", "2026-11-30", "5", "50", true, "gst_option", 0, 50_00},
		{"fc5", "2026-11-30", "5", "50", false, "", 0, 50_00}, // valid: a GTA that opted in charges 5% itself
		{"fc18", "2026-11-30", "18", "180", false, "", 0, 180_00},
		{"fc18", "2026-11-30", "12", "120", true, "gst_12", 0, 120_00},
		{"fc5", "2025-09-22", "12", "120", true, "gst_12", 0, 120_00},
		{"fc5", "2025-09-21", "12", "120", false, "gst_unchecked", 0, 120_00},
		{"fc18", "2026-11-30", "18", "185", true, "gst_amount", 0, 180_00},
		{"fc18", "2026-11-30", "18", "180.90", false, "", 0, 180_00}, // within Rs 1 rounding
	}
	for _, c := range cases {
		r := New()
		must(r.PutTransporter(TransporterInput{Name: "T", Option: c.option}))
		must(r.PutRate(RateInput{Transporter: "T", Origin: "A", Destination: "B", Basis: "per_trip", Rate: "1000", ValidFrom: "2025-01-01"}))
		r.PutLR(must(r.ParseLR(LRInput{Transporter: "T", LRNo: "1", LRDate: "2025-09-01", Origin: "A", Destination: "B", WeightKg: "10", PODOn: "2025-09-02"}, today)))
		b := must(r.PutBill(BillInput{Transporter: "T", BillNo: "B", BillDate: c.date, Taxable: "1000", GSTRate: c.rate, GSTAmount: c.amount, Lines: "1,A,B,,,,1000"}, today))
		a := must(r.Audit(b.ID))
		if a.Held != c.held || (c.code != "" && has(a.BillFlags, c.code) == nil) {
			t.Errorf("%+v: held %v flags %v", c, a.Held, a.BillFlags)
		}
		if !c.held && (a.RCMPaise != c.rcm || a.GSTOnApprovedPaise != c.gst) {
			t.Errorf("%+v: RCM %d, GST on approved %d", c, a.RCMPaise, a.GSTOnApprovedPaise)
		}
		if c.held && (a.ApprovedPaise != 0 || a.PayablePaise != 0) {
			t.Errorf("%+v: a held bill approved %d payable %d", c, a.ApprovedPaise, a.PayablePaise)
		}
	}
}

func TestTransporterOptionIsSnapshottedOnTheBill(t *testing.T) {
	r, b := worked(t)
	must(r.PutTransporter(TransporterInput{Name: "Sri Balaji Roadways", Option: "fc18"}))
	a := must(r.Audit(b.ID))
	if a.Held || a.RCMPaise != 2442_95 {
		t.Errorf("changing the transporter later re-judged a bill saved under reverse charge: %v", a.BillFlags)
	}
}

func TestBillTotalThatDoesNotAddUpHoldsTheBill(t *testing.T) {
	r, _ := worked(t)
	b := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "X4", BillDate: "2026-12-01", Taxable: "14,600", Lines: "4104,Bhiwandi,Surat,,280,52,14560"}, today))
	a := must(r.Audit(b.ID))
	if !a.Held || has(a.BillFlags, "bill_total") == nil || a.ApprovedPaise != 0 || a.Lines[0].ApprovedPaise != 0 {
		t.Errorf("a bill whose lines add to 14,560 but which totals 14,600: held %v, %v", a.Held, a.BillFlags)
	}
}

// Hazard 4 and trap 22: a tolerance absorbs a small excess and says so; the
// excess is never silently rounded to nothing.
func TestToleranceIsVisible(t *testing.T) {
	r, w := worked(t)
	_ = r.DeleteBill(w.ID) // LR 4104 is billed on it; here it is billed once
	r.Settings.LineTolerancePaise = 100_00
	b := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "X5", BillDate: "2026-12-01", Taxable: "14,560.75", Lines: "4104,Bhiwandi,Surat,,280,52,\"14,560.75\""}, today))
	a := must(r.Audit(b.ID))
	l := a.Lines[0]
	f := has(l.Flags, "amount_tolerance")
	if l.ApprovedPaise != 14560_75 || f == nil || !strings.Contains(f.Message, "Rs 0.75") {
		t.Errorf("75 paise over within tolerance: %+v", l)
	}
	r.Settings.LineTolerancePaise = 0
	a = must(r.Audit(b.ID))
	if a.Lines[0].ApprovedPaise != 14560_00 || a.Lines[0].DisputedPaise != 75 {
		t.Errorf("75 paise over with no tolerance: %+v", a.Lines[0])
	}
}

func TestWeightTolerance(t *testing.T) {
	r, b := worked(t)
	r.Settings.WeightToleranceKg = 300
	a := must(r.Audit(b.ID))
	// 9,800 billed against 9,540 is within 300 kg: approved at 9.8 t x 1,850 = 18,130.
	if l := a.Lines[0]; l.ApprovedPaise != 18130_00 || l.Status != "ok" || has(l.Flags, "weight_tolerance") == nil {
		t.Errorf("within weight tolerance: %+v", l)
	}
}

// Review: the weight tolerance is "kg billed above the LR weight that is still
// accepted", but it was added on top of the contract minimum. A part load of
// 7,200 kg billed at 9,300 kg against a 9,000 kg minimum passed with a 300 kg
// tolerance, paying for 300 kg nobody weighed: 0.3 t x 1,850 = Rs 555.00.
func TestWeightToleranceIsNotAddedToTheContractMinimum(t *testing.T) {
	r, _ := worked(t)
	r.Settings.WeightToleranceKg = 300
	r.PutLR(must(r.ParseLR(LRInput{Transporter: "Sri Balaji Roadways", LRNo: "4105", LRDate: "2026-11-20", Origin: "Bhiwandi", Destination: "Pune", WeightKg: "7200", PODOn: "2026-11-22"}, today)))
	b := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "SBR/1124", BillDate: "2026-12-01", Taxable: "17,205", GSTRate: "0", GSTAmount: "0",
		Lines: "4105,Bhiwandi,Pune,9300,,1850,17205"}, today))
	l := must(r.Audit(b.ID)).Lines[0]
	if l.ApprovedPaise != 16650_00 || l.DisputedPaise != 555_00 || has(l.Flags, "over_weight") == nil {
		t.Errorf("9,300 kg billed on a 7,200 kg LR with a 9,000 kg minimum: approved %d disputed %d %v", l.ApprovedPaise, l.DisputedPaise, l.Flags)
	}
}

func TestEwayBillWarnings(t *testing.T) {
	r, _ := worked(t)
	r.PutLR(must(r.ParseLR(LRInput{Transporter: "Sri Balaji Roadways", LRNo: "5001", LRDate: "2026-11-20", Origin: "Bhiwandi", Destination: "Nashik", WeightKg: "100", Value: "75,000", PODOn: "2026-11-21"}, today)))
	r.PutLR(must(r.ParseLR(LRInput{Transporter: "Sri Balaji Roadways", LRNo: "5002", LRDate: "2026-11-20", Origin: "Bhiwandi", Destination: "Nashik", WeightKg: "100", PODOn: "2026-11-21"}, today)))
	b := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "X6", BillDate: "2026-12-01", Taxable: "29000", Lines: "5001,Bhiwandi,Nashik,,,,14500\n5002,Bhiwandi,Nashik,,,,14500"}, today))
	a := must(r.Audit(b.ID))
	if has(a.Lines[0].Flags, "eway_missing") == nil || has(a.Lines[1].Flags, "eway_unchecked") == nil {
		t.Errorf("e-way bill warnings: %v / %v", a.Lines[0].Flags, a.Lines[1].Flags)
	}
	if a.Lines[0].Status != "ok" {
		t.Error("an e-way bill warning must not change the freight approved")
	}
}

// Hazard 6: a contract change that would rewrite past approvals is named.
func TestImpactNamesLinesAContractChangeWouldRewrite(t *testing.T) {
	r, _ := worked(t)
	after := r.Clone()
	var pune Rate
	for _, x := range after.Rates {
		if x.Destination == "Pune" {
			pune = x
		}
	}
	must(after.PutRate(RateInput{ID: pune.ID, Transporter: pune.Transporter, Origin: "Bhiwandi", Destination: "Pune", Basis: "per_tonne", Rate: "1,900", MinChargeKg: "9000", ValidFrom: "2026-10-01"}))
	got := Impact(r, after, 0)
	if len(got) != 1 || !strings.Contains(got[0], "SBR/1123 line 1") {
		t.Errorf("raising the Pune rate changes line 1 only (line 2 was billed at the old rate, line 5 is held): %v", got)
	}
	if len(Impact(r, r, 0)) != 0 {
		t.Error("no change must report no impact")
	}
}

func TestEntryValidation(t *testing.T) {
	r, _ := worked(t)
	bad := []LRInput{
		{LRNo: "9", LRDate: "2027-01-05", Origin: "A", Destination: "B", WeightKg: "1"},                      // after today
		{LRNo: "9", LRDate: "2026-11-05", Origin: "A", Destination: "B", WeightKg: "1", PODOn: "2026-11-04"}, // POD before LR
		{LRNo: "9", LRDate: "2026-11-05", Origin: "A", Destination: "B", WeightKg: "1", PODOn: "2027-01-01"}, // POD after today
		{LRNo: "9", LRDate: "2026-11-05", Origin: "A", Destination: "B", WeightKg: "9.5"},
		{LRNo: "", LRDate: "2026-11-05", Origin: "A", Destination: "B", WeightKg: "1"},
	}
	for _, in := range bad {
		in.Transporter = "Sri Balaji Roadways"
		if _, err := r.ParseLR(in, today); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	// A 14-digit e-way bill number (from January 2027) is text, never refused for length.
	x := must(r.ParseLR(LRInput{Transporter: "Sri Balaji Roadways", LRNo: "9", LRDate: "2026-11-05", Origin: "A", Destination: "B", WeightKg: "1", EwayBillNo: "38123456789012"}, today))
	if x.EwayBillNo != "38123456789012" {
		t.Error(x.EwayBillNo)
	}
	if _, err := r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "sbr 1123", BillDate: "2026-12-01", Taxable: "1", Lines: "1,A,B,,,,1"}, today); err == nil {
		t.Error("the same bill number typed differently was entered twice")
	}
	if _, err := r.PutBill(BillInput{Transporter: "Nobody", BillNo: "N1", BillDate: "2026-12-01", Lines: "1,A,B,,,,1"}, today); err == nil {
		t.Error("a bill for an unknown transporter was accepted")
	}
	_, err := ParseLines("1,A,B,9.5,,,100\n2,A,B\n3,A,B,,,,1,5")
	var rows *RowsError
	if !errors.As(err, &rows) || len(rows.Problems) != 3 {
		t.Errorf("every bad line should be named: %v", err)
	}
	if _, err := ParseLines("1,A,B,,,,1,00,000"); err == nil {
		t.Error("an unquoted grouped amount in CSV splits into extra columns and must be refused")
	}
	if l, err := ParseLines("1,A,B,,,,\"1,00,000\""); err != nil || l[0].AmountPaise != 1_00_000_00 {
		t.Errorf("a quoted grouped amount: %v %v", l, err)
	}
}

func TestStatementCSV(t *testing.T) {
	r, b := worked(t)
	b2 := must(r.PutBill(BillInput{Transporter: "Sri Balaji Roadways", BillNo: "=HYPERLINK(1)", BillDate: "2026-12-01", Taxable: "1", Lines: "=cmd,A,B,,,,1"}, today))
	var buf bytes.Buffer
	if err := WriteStatementCSV(&buf, must(r.Audit(b.ID))); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"DRAFT", "Rs 48,859.00", "Rs 34,190.00", "Rs 2,442.95", "already billed", "before TDS", "393(1)"} {
		if !strings.Contains(out, want) {
			t.Errorf("statement lacks %q:\n%s", want, out)
		}
	}
	buf.Reset()
	_ = WriteStatementCSV(&buf, must(r.Audit(b2.ID)))
	if strings.Contains(buf.String(), ",=") || strings.Contains(buf.String(), "\n=") {
		t.Errorf("a formula reached the CSV:\n%s", buf.String())
	}
	r.Settings.Confirmed = true
	if a := must(r.Audit(b.ID)); a.Draft {
		t.Error("confirmed settings still DRAFT")
	}
}
