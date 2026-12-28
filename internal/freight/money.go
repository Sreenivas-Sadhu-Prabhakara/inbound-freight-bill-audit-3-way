package freight

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Money is held as integer paise and quantities as whole kilograms or
// kilometres. Nothing in this package touches a binary float.

// Upper bounds keep every product inside what the arithmetic below is tested
// for, and refuse a typo of a few extra digits instead of auditing it.
const (
	MaxPaise = 1_000_000_000_000_0 // Rs 10,000 crore: far above any freight bill
	MaxQty   = 10_000_000          // 1,00,00,000 kg (10,000 tonnes) or km
)

var (
	plainDigits = regexp.MustCompile(`^[0-9]+$`)
	// 1,00,000 or 12,34,56,789: the Indian grouping, threes at the right and twos above it.
	indianGroups = regexp.MustCompile(`^[0-9]{1,2}(,[0-9]{2})*,[0-9]{3}$`)
	// 100,000 or 1,234,567: the international grouping.
	intlGroups = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)
)

// wholePart checks the digits before any decimal point. A comma is accepted
// only as a well-formed thousands separator: "1,5" and "1,00,00" are refused,
// never read as 15 or 10000.
func wholePart(raw, typed string) (int64, error) {
	if raw == "" {
		return 0, fmt.Errorf("%q has no digits before the decimal point", typed)
	}
	if strings.Contains(raw, ",") {
		if !indianGroups.MatchString(raw) && !intlGroups.MatchString(raw) {
			return 0, fmt.Errorf("%q: a comma is accepted only between groups of digits, as in 1,00,000 or 100,000 (use a full stop for paise)", typed)
		}
		raw = strings.ReplaceAll(raw, ",", "")
	}
	if !plainDigits.MatchString(raw) {
		return 0, fmt.Errorf("%q is not a number", typed)
	}
	if len(raw) > 15 {
		return 0, fmt.Errorf("%q is too large", typed)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", typed)
	}
	return n, nil
}

// ParseRupees reads an amount typed in rupees, with up to two decimal places,
// into paise. An empty string is zero. "Rs", "Rs." and "₹" in front are allowed.
func ParseRupees(typed string) (int64, error) {
	s := strings.TrimSpace(typed)
	for _, prefix := range []string{"₹", "Rs.", "Rs", "INR"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
			break
		}
	}
	if s == "" {
		return 0, nil
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%q: an amount cannot be negative here", typed)
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	rupees, err := wholePart(whole, typed)
	if err != nil {
		return 0, err
	}
	var paise int64
	if hasPoint {
		if frac == "" || len(frac) > 2 || !plainDigits.MatchString(frac) {
			return 0, fmt.Errorf("%q: give at most two digits of paise after the full stop", typed)
		}
		if len(frac) == 1 {
			frac += "0"
		}
		paise, _ = strconv.ParseInt(frac, 10, 64)
	}
	total := rupees*100 + paise
	if total > MaxPaise {
		return 0, fmt.Errorf("%q is larger than this tool accepts", typed)
	}
	return total, nil
}

// ParseWhole reads a whole number of kilograms or kilometres. A decimal is
// refused with a message, because 9.5 typed for tonnes must not become 9 kg.
func ParseWhole(typed, unit string) (int64, error) {
	s := strings.TrimSpace(typed)
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, unit), strings.ToUpper(unit)))
	if s == "" {
		return 0, nil
	}
	if strings.Contains(s, ".") {
		return 0, fmt.Errorf("%q: type whole %s, with no decimal point (9.54 tonnes is 9540 kg)", typed, unit)
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%q cannot be negative", typed)
	}
	n, err := wholePart(s, typed)
	if err != nil {
		return 0, err
	}
	if n > MaxQty {
		return 0, fmt.Errorf("%q %s is larger than this tool accepts", typed, unit)
	}
	return n, nil
}

// ParsePercent reads a GST rate such as "5", "18" or "2.5" into basis points
// (hundredths of a per cent). A trailing "%" is allowed.
func ParsePercent(typed string) (int64, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(typed), "%"))
	if s == "" {
		return 0, nil
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if !plainDigits.MatchString(whole) || len(whole) > 3 {
		return 0, fmt.Errorf("%q is not a percentage", typed)
	}
	n, _ := strconv.ParseInt(whole, 10, 64)
	var hundredths int64
	if hasPoint {
		if frac == "" || len(frac) > 2 || !plainDigits.MatchString(frac) {
			return 0, fmt.Errorf("%q: give at most two decimal places", typed)
		}
		if len(frac) == 1 {
			frac += "0"
		}
		hundredths, _ = strconv.ParseInt(frac, 10, 64)
	}
	bp := n*100 + hundredths
	if bp > 10000 {
		return 0, fmt.Errorf("%q is more than 100%%", typed)
	}
	return bp, nil
}

// MulDivHalfUp returns a*b/d rounded half up (half a paisa goes up), for
// non-negative a, b and positive d. It goes through big.Int so a large rate
// times a large weight cannot wrap round; a result beyond int64 saturates.
func MulDivHalfUp(a, b, d int64) int64 {
	p := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	p.Mul(p, big.NewInt(2))
	p.Add(p, big.NewInt(d))
	p.Quo(p, new(big.Int).Mul(big.NewInt(d), big.NewInt(2)))
	if !p.IsInt64() {
		return math.MaxInt64
	}
	return p.Int64()
}

// FormatRupees prints paise as "Rs 1,23,456.78" with the Indian grouping.
func FormatRupees(paise int64) string {
	sign := ""
	if paise < 0 {
		sign, paise = "-", -paise
	}
	return fmt.Sprintf("%sRs %s.%02d", sign, groupIndian(paise/100), paise%100)
}

// FormatQty prints a whole quantity with the Indian grouping and its unit.
func FormatQty(n int64, unit string) string { return groupIndian(n) + " " + unit }

func groupIndian(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	head, tail := s[:len(s)-3], s[len(s)-3:]
	var parts []string
	for len(head) > 2 {
		parts = append([]string{head[len(head)-2:]}, parts...)
		head = head[:len(head)-2]
	}
	parts = append([]string{head}, parts...)
	return strings.Join(parts, ",") + "," + tail
}

// FormatPercent prints basis points as "5%" or "2.5%".
func FormatPercent(bp int64) string {
	if bp%100 == 0 {
		return fmt.Sprintf("%d%%", bp/100)
	}
	return strings.TrimRight(fmt.Sprintf("%d.%02d", bp/100, bp%100), "0") + "%"
}
