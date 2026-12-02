package state

import (
	"fmt"
	"strconv"
	"strings"
)

var (
	defaultNumber = `(-?\d[\d,]*(?:\.\d+)?)`
	defaultGauge  = `(\d[\d,.]*)\s*/\s*(\d[\d,.]*)`
)

// observe derives one observation of f from the frame's readings. ok is
// false when the frame gives the field nothing: a reading not read, a text
// read empty, a number that does not parse, an enum whose cases cannot be
// decided; why says so when it is worth recording (a reading read but
// unparsable).
//
// An empty reading (no hit, or no text) is not a negative: a text or a
// mapped enum takes no observation from it and keeps its value until its
// hold runs out (docs/state-review.md §5). A mapped enum's Default is for
// a text read that no entry matches; one whose empty reading is a value of
// its own (no prompt shown) declares it as Empty.
func observe(f FieldSpec, v frameView) (Value, bool, string) {
	if f.Type == TypeEnum && len(f.Cases) > 0 {
		return observeCases(f, v)
	}
	raw, ok := v.reading(f.From)
	if !ok || !raw.fresh {
		return Value{}, false, ""
	}
	switch f.Type {
	case TypeBool:
		return Value{Bool: raw.Hit}, true, ""
	case TypeText:
		if raw.empty() {
			return Value{}, false, ""
		}
		if f.Pattern == "" {
			return Value{Text: raw.Text}, true, ""
		}
		m := compiled(f.Pattern).FindStringSubmatch(raw.Text)
		switch {
		case m == nil:
			return Value{}, false, fmt.Sprintf("%q does not match the pattern", raw.Text)
		case len(m) > 1:
			return Value{Text: m[1]}, true, ""
		}
		return Value{Text: m[0]}, true, ""
	case TypeEnum:
		if raw.empty() {
			if f.Empty != "" {
				return Value{Text: f.Empty}, true, ""
			}
			return Value{}, false, ""
		}
		text := raw.Text
		best, at := "", -1
		for _, m := range f.Map {
			locs := compiled(m.Match).FindAllStringIndex(text, -1)
			if locs == nil {
				continue
			}
			switch {
			case f.Latest:
				if last := locs[len(locs)-1][0]; last > at {
					best, at = m.Value, last
				}
			case f.Earliest:
				if at < 0 || locs[0][0] < at {
					best, at = m.Value, locs[0][0]
				}
			default:
				return Value{Text: m.Value}, true, ""
			}
		}
		if at >= 0 {
			return Value{Text: best}, true, ""
		}
		if f.Default != "" {
			return Value{Text: f.Default}, true, ""
		}
		return Value{}, false, ""
	case TypeGauge:
		if f.Full > 0 {
			return Value{Num: min(float64(raw.Count)/float64(f.Full), 1) * 100, Max: 100}, true, ""
		}
		if !raw.Hit {
			return Value{}, false, ""
		}
		pattern := f.Pattern
		if pattern == "" {
			pattern = defaultGauge
		}
		m := compiled(pattern).FindStringSubmatch(raw.Text)
		if len(m) < 3 {
			return Value{}, false, fmt.Sprintf("%q is no gauge", raw.Text)
		}
		cur, err1 := parseNumber(thousands(digits(f, m[1])))
		top, err2 := parseNumber(thousands(digits(f, m[2])))
		if err1 != nil || err2 != nil || top <= 0 || cur > top {
			return Value{}, false, fmt.Sprintf("%q is no gauge", raw.Text)
		}
		return Value{Num: cur, Max: top}, true, ""
	case TypeNumber:
		if !raw.Hit {
			return Value{}, false, ""
		}
		pattern := f.Pattern
		if pattern == "" {
			pattern = defaultNumber
		}
		m := compiled(pattern).FindStringSubmatch(raw.Text)
		if len(m) < 2 {
			return Value{}, false, fmt.Sprintf("%q has no number", raw.Text)
		}
		n, err := parseNumber(digits(f, m[1]))
		if err != nil {
			return Value{}, false, fmt.Sprintf("%q has no number", raw.Text)
		}
		return Value{Num: n}, true, ""
	}
	return Value{}, false, ""
}

// observeCases takes the first case that holds, if every case before it is
// decided false; a case it cannot decide yet leaves the frame without an
// observation rather than skip to a later one.
func observeCases(f FieldSpec, v frameView) (Value, bool, string) {
	fresh := false
	for _, name := range f.readings() {
		if r, ok := v.raw[name]; ok && r.fresh {
			fresh = true
		}
	}
	if !fresh {
		return Value{}, false, ""
	}
	for _, c := range f.Cases {
		switch c.When.eval(v) {
		case True:
			return Value{Text: c.Value}, true, ""
		case Unknown:
			return Value{}, false, ""
		}
	}
	if f.Default != "" {
		return Value{Text: f.Default}, true, ""
	}
	return Value{}, false, ""
}

// empty is a reading that gave no text: not hit, or hit with nothing read.
func (r Raw) empty() bool { return !r.Hit || strings.TrimSpace(r.Text) == "" }

var ocrDigits = strings.NewReplacer("O", "0", "o", "0", "l", "1", "I", "1", "|", "1")

// digits is s with the letters OCR takes for digits read as digits, when
// the field asks for it.
func digits(f FieldSpec, s string) string {
	if !f.OCRDigits {
		return s
	}
	return ocrDigits.Replace(s)
}

// thousands drops the periods that separate thousands in a gauge's count:
// OCR reads "1,473/1,473" as "1.473/1.473" as often as not, and a gauge
// counts in whole units, so a period before exactly three digits is a
// separator ("12.5" keeps its point). A trailing separator goes too.
func thousands(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), ".,")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '.' && i+4 <= len(s) && allDigits(s[i+1:i+4]) && (i+4 == len(s) || !allDigits(s[i+4:i+5])) {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// parseNumber reads a decimal with thousands separators ("1,500").
func parseNumber(s string) (float64, error) {
	return strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 64)
}
