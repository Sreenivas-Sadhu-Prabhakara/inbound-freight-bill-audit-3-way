package freight

import (
	"encoding/csv"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// RowsError carries every bad row of a pasted block, so the operator fixes
// them all in one pass.
type RowsError struct{ Problems []string }

func (e *RowsError) Error() string {
	return fmt.Sprintf("%d row(s) could not be read, nothing was saved: %s", len(e.Problems), strings.Join(e.Problems, " | "))
}

// ParseRows splits pasted text into rows of cells. Text copied from a
// spreadsheet arrives tab-separated and is split on tabs; anything else is
// read as CSV, where an amount written with grouping commas must be quoted
// ("1,00,000"). Blank lines are skipped.
func ParseRows(text string) ([][]string, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("nothing was pasted")
	}
	var rows [][]string
	if strings.Contains(text, "\t") {
		for _, line := range strings.Split(text, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			rows = append(rows, strings.Split(line, "\t"))
		}
		return rows, nil
	}
	reader := csv.NewReader(strings.NewReader(text))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	all, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("could not read the rows as CSV: %w", err)
	}
	for _, row := range all {
		if len(row) == 1 && strings.TrimSpace(row[0]) == "" {
			continue
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func cell(row []string, i int) string {
	if i < len(row) {
		return strings.TrimSpace(row[i])
	}
	return ""
}

// LinesText writes a bill's lines back in the pasted form, so a bill can be
// opened, corrected and saved again.
func LinesText(lines []Line) string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	q := func(n int64) string {
		if n == 0 {
			return ""
		}
		return strconv.FormatInt(n, 10)
	}
	for _, l := range lines {
		_ = w.Write([]string{l.LRNo, l.Origin, l.Destination, q(l.BilledKg), q(l.BilledKm), plainRupees(l.RatePaise), plainRupees(l.AmountPaise)})
	}
	w.Flush()
	return b.String()
}

func plainRupees(p int64) string {
	if p == 0 {
		return ""
	}
	return fmt.Sprintf("%d.%02d", p/100, p%100)
}
