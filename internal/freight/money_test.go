package freight

import (
	"math"
	"strings"
	"testing"
)

func TestParseRupeesAcceptsOnlyWellFormedGrouping(t *testing.T) {
	good := map[string]int64{
		"1,00,000":     1_00_000_00, // Indian grouping
		"100,000":      1_00_000_00, // international grouping
		"12,34,567.89": 12_34_567_89,
		"1,234,567.8":  1_234_567_80,
		"4500":         4500_00,
		"₹ 4,500.00":   4500_00,
		"Rs. 17649":    17649_00,
		"12.5":         12_50,
		"0.05":         5,
		"":             0,
	}
	for in, want := range good {
		got, err := ParseRupees(in)
		if err != nil || got != want {
			t.Errorf("ParseRupees(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	// Each of these once became a wrong amount in another tool: 1,5 read as 15,
	// 1,00,00 as 10,000, 80,50 as 8,050.
	for _, in := range []string{"1,5", "1,00,00", "80,50", "1,0000", ",100", "100,", "12.345", "12.", "-5", "abc", "1.2.3", "10,00,00,000.5,0"} {
		if got, err := ParseRupees(in); err == nil {
			t.Errorf("ParseRupees(%q) = %d, want an error", in, got)
		} else if !strings.Contains(err.Error(), in) {
			t.Errorf("ParseRupees(%q): the error does not repeat what was typed: %v", in, err)
		}
	}
}

func TestParseWholeRefusesDecimals(t *testing.T) {
	if n, err := ParseWhole("9,540", "kg"); err != nil || n != 9540 {
		t.Errorf("9,540 kg = %d, %v", n, err)
	}
	if n, err := ParseWhole("9540 kg", "kg"); err != nil || n != 9540 {
		t.Errorf("9540 kg with unit = %d, %v", n, err)
	}
	// 9.54 typed for tonnes must not become 9 or 954 kg.
	if _, err := ParseWhole("9.54", "kg"); err == nil || !strings.Contains(err.Error(), "9540 kg") {
		t.Errorf("9.54 kg: %v", err)
	}
	if _, err := ParseWhole("9,54", "kg"); err == nil {
		t.Error("9,54 kg was accepted")
	}
}

func TestParsePercent(t *testing.T) {
	for in, want := range map[string]int64{"5": 500, "18%": 1800, "2.5": 250, "0": 0, "": 0, "12.75": 1275} {
		if got, err := ParsePercent(in); err != nil || got != want {
			t.Errorf("ParsePercent(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"101", "5.123", "x", "-5"} {
		if _, err := ParsePercent(in); err == nil {
			t.Errorf("ParsePercent(%q) accepted", in)
		}
	}
}

func TestMulDivHalfUpRoundsHalfAPaisaUp(t *testing.T) {
	cases := []struct{ a, b, d, want int64 }{
		{1850_00, 9540, 1000, 17649_00}, // Rs 1,850 a tonne x 9.540 t = Rs 17,649.00 exactly
		{1, 500, 1000, 1},               // half a paisa goes up
		{1, 499, 1000, 0},               // under half goes down
		{1850_33, 7, 1000, 1295},        // 1295.231 paise -> 1295
		{48859_00, 500, 10000, 2442_95}, // 5% of Rs 48,859
		{MaxPaise, MaxQty, 1000, MaxPaise / 1000 * MaxQty},
		{MaxPaise, MaxPaise, 1, math.MaxInt64}, // saturates, never wraps negative
	}
	for _, c := range cases {
		if got := MulDivHalfUp(c.a, c.b, c.d); got != c.want {
			t.Errorf("MulDivHalfUp(%d,%d,%d) = %d, want %d", c.a, c.b, c.d, got, c.want)
		}
	}
}

func TestFormatting(t *testing.T) {
	for p, want := range map[int64]string{0: "Rs 0.00", 5: "Rs 0.05", 12_34_567_89: "Rs 12,34,567.89", 100_000_00: "Rs 1,00,000.00", 999_00: "Rs 999.00", -1500_50: "-Rs 1,500.50"} {
		if got := FormatRupees(p); got != want {
			t.Errorf("FormatRupees(%d) = %q, want %q", p, got, want)
		}
	}
	if got := FormatPercent(250); got != "2.5%" {
		t.Errorf("FormatPercent(250) = %q", got)
	}
}

func TestKeysFoldTypingDifferences(t *testing.T) {
	if Key("Bhiwandi ") != Key("BHIWANDI.") || Key("LR-4101") != Key("lr 4101") {
		t.Error("case, spaces and punctuation should not separate keys")
	}
	if LRKey("LR No. 4101") != LRKey("4101") || LRKey("lr-4101") != "4101" || LRKey("LR") != "LR" || LRKey("NOIDA1") != "NOIDA1" {
		t.Errorf("an LR label should not separate LR numbers: %q %q", LRKey("LR No. 4101"), LRKey("lr-4101"))
	}
	if LRKey("04101") == LRKey("4101") {
		t.Error("leading zeros must not merge exact keys")
	}
	if LooseKey("LR04101") != LooseKey("LR-4101") || LooseKey("LR100") == LooseKey("LR10") {
		t.Errorf("LooseKey: %q %q %q", LooseKey("LR04101"), LooseKey("LR100"), LooseKey("LR10"))
	}
}
