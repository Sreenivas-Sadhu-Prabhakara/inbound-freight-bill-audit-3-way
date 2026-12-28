package freight

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Impact compares every bill's audit before and after a change to the
// contract, the settings or another bill, and names each line whose approved
// amount or status would change. A rate corrected after bills were audited
// against it, or an older bill repeating an LR already approved on a newer
// one, must not quietly rewrite what was approved. The lines of bill skip (the
// bill being edited, 0 for none) are left out: its own result is expected to change.
func Impact(before, after *Register, skip int) []string {
	type res struct {
		status   string
		approved int64
	}
	snap := func(r *Register) map[string]res {
		m := map[string]res{}
		for _, b := range r.Bills {
			if b.ID == skip {
				continue
			}
			a, err := r.Audit(b.ID)
			if err != nil {
				continue
			}
			for _, l := range a.Lines {
				m[fmt.Sprintf("%s|%s|%d", b.Transporter, b.BillNo, l.No)] = res{l.Status, l.ApprovedPaise}
			}
		}
		return m
	}
	was, now := snap(before), snap(after)
	var out []string
	for k, w := range was {
		n := now[k]
		if w != n {
			parts := strings.SplitN(k, "|", 3)
			out = append(out, fmt.Sprintf("%s bill %s line %s: %s %s becomes %s %s", parts[0], parts[1], parts[2], w.status, FormatRupees(w.approved), n.status, FormatRupees(n.approved)))
		}
	}
	sort.Strings(out)
	return out
}

// safe stops a cell that a spreadsheet would run as a formula.
func safe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteStatementCSV writes the approved-for-payment statement for one bill.
func WriteStatementCSV(w io.Writer, a BillAudit) error {
	cw := csv.NewWriter(w)
	title := "Approved-for-payment statement"
	if a.Draft {
		title = "DRAFT - " + title + " (" + strings.Join(a.DraftReasons, "; ") + ")"
	}
	if a.Held {
		title += " - WHOLE BILL HELD"
	}
	rows := [][]string{
		{title},
		{"Transporter", a.Bill.Transporter},
		{"Bill", a.Bill.BillNo, "dated", a.Bill.BillDate},
		{"GST position at entry", a.OptionLabel},
		{"Billed freight", FormatRupees(a.BilledPaise)},
		{"Approved freight", FormatRupees(a.ApprovedPaise)},
		{"Disputed freight", FormatRupees(a.DisputedPaise)},
		{"GST on approved freight", FormatRupees(a.GSTOnApprovedPaise)},
		{"Approved for payment to the transporter", FormatRupees(a.PayablePaise)},
	}
	if a.RCMPaise > 0 {
		rows = append(rows, []string{"GST you pay under reverse charge (not to the transporter)", FormatRupees(a.RCMPaise)})
	}
	for _, f := range a.BillFlags {
		rows = append(rows, []string{"Bill finding (" + f.Severity + ")", f.Message})
	}
	for _, n := range a.Notes {
		rows = append(rows, []string{"Note", n})
	}
	rows = append(rows, []string{}, []string{"Line", "LR", "Lane", "Status", "Billed", "Contract", "Approved", "Disputed", "Reasons"})
	for _, l := range a.Lines {
		contract := "no contract rate"
		if l.HasExpected {
			contract = FormatRupees(l.ExpectedPaise)
		}
		var reasons []string
		for _, f := range l.Flags {
			reasons = append(reasons, "["+f.Severity+"] "+f.Message)
		}
		status := l.Status
		if a.Held {
			status = "held with the bill"
		}
		rows = append(rows, []string{fmt.Sprint(l.No), l.LRNo, l.Lane, status, FormatRupees(l.BilledPaise), contract, FormatRupees(l.ApprovedPaise), FormatRupees(l.DisputedPaise), strings.Join(reasons, " ")})
	}
	for _, row := range rows {
		for i := range row {
			row[i] = safe(row[i])
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
