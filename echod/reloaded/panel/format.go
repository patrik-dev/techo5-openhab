package panel

import (
	"math"
	"strconv"
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

const (
	dash  = "–" // U+2013: no value
	minus = "−" // U+2212
)

// unknown reports whether raw says there is no value.
func unknown(raw string) bool {
	switch strings.TrimSpace(raw) {
	case "", "NULL", "UNDEF":
		return true
	}
	return false
}

// splitNumber splits "21.5 °C" into 21.5 and "°C"; ok is false when the start is no number.
func splitNumber(raw string) (v float64, unit string, ok bool) {
	raw = strings.TrimSpace(raw)
	num, unit, _ := strings.Cut(raw, " ")
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, "", false
	}
	return v, strings.TrimSpace(unit), true
}

// roundHalfUp rounds the decimal written shortest for v to the given decimals, half away from
// zero, on the digits themselves: 21.45 gives 21.5 and 1.15 gives 1.2, which float arithmetic gets
// wrong. It returns the digits with a dot and a leading "-" for a negative result.
func roundHalfUp(v float64, decimals int) string {
	neg := v < 0
	str := strconv.FormatFloat(math.Abs(v), 'f', -1, 64)
	whole, frac, _ := strings.Cut(str, ".")
	for len(frac) < decimals+1 {
		frac += "0"
	}
	up := frac[decimals] >= '5'
	digits := []byte(whole + frac[:decimals])
	if up {
		i := len(digits) - 1
		for ; i >= 0; i-- {
			if digits[i] == '9' {
				digits[i] = '0'
				continue
			}
			digits[i]++
			break
		}
		if i < 0 {
			digits = append([]byte{'1'}, digits...)
		}
	}
	n := len(digits) - decimals
	out := string(digits[:n])
	if decimals > 0 {
		out += "." + string(digits[n:])
	}
	if neg && strings.Trim(out, "0.") != "" {
		out = "-" + out
	}
	return out
}

// number writes v with the given decimals, the language's decimal sign, a real minus sign, and without trailing zeros.
func number(v float64, decimals int) string {
	s := roundHalfUp(v, decimals)
	if decimals > 0 {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	s = strings.Replace(s, ".", i18n.Decimal(), 1)
	return strings.Replace(s, "-", minus, 1)
}

// Format is the German text of an openHAB state for a tile of kind k: "An"/"Aus", "60 %",
// "Offen"/"Geschlossen", "Zu", "21,5 °C". No value (NULL, UNDEF, empty) is "–"; a state it does not
// know is returned as it is.
func Format(k Kind, raw string) string {
	if unknown(raw) {
		return dash
	}
	raw = strings.TrimSpace(raw)
	switch strings.ToUpper(raw) {
	case "ON":
		if k == KindSwitch || k == KindDimmer || k == KindScene {
			return i18n.T("An")
		}
	case "OFF":
		if k == KindSwitch || k == KindDimmer || k == KindScene {
			return i18n.T("Aus")
		}
	}
	switch k {
	case KindDimmer:
		if v, _, ok := splitNumber(raw); ok {
			p := int(math.Round(v))
			if p == 0 {
				return i18n.T("Aus")
			}
			return strconv.Itoa(p) + " %"
		}
	case KindRollershutter:
		if v, _, ok := splitNumber(raw); ok {
			switch p := int(math.Round(v)); p {
			case 0:
				return i18n.T("Offen")
			case 100:
				return i18n.T("Geschlossen")
			default:
				return strconv.Itoa(p) + " %"
			}
		}
	case KindContact:
		switch strings.ToUpper(raw) {
		case "OPEN":
			return i18n.T("Offen")
		case "CLOSED":
			return i18n.T("Zu")
		}
	case KindNumber, KindSetpoint:
		if v, unit, ok := splitNumber(raw); ok {
			if unit != "" {
				return number(v, 1) + " " + unit
			}
			return number(v, 1)
		}
	}
	return raw
}

// FormatPower is a power state as a pill reads: "850 W" below a kilowatt, else "2,4 kW". The state
// may carry W or kW (no unit means W) and may be negative ("−900 W"); "–" when it is no power.
func FormatPower(raw string) string {
	if unknown(raw) {
		return dash
	}
	v, unit, ok := splitNumber(raw)
	if !ok {
		return dash
	}
	switch strings.ToLower(unit) {
	case "", "w":
	case "kw":
		v *= 1000
	default:
		return dash
	}
	w := math.Round(v)
	if math.Abs(w) >= 1000 {
		return number(v/1000, 1) + " kW"
	}
	return number(w, 0) + " W"
}
