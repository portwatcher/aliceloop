package state

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
)

// Row is one frame of a state timeline: its time, the fields known after
// it, the readings read on it and the observations refused. A rehearsal's
// and a shadow run's decisions.jsonl rows carry these.
type Row struct {
	T        float64           `json:"t"`
	Facts    map[string]string `json:"facts,omitempty"`
	Readings map[string]Raw    `json:"readings,omitempty"`
	Rejected map[string]string `json:"rejected,omitempty"`
}

// ReadingStats summarizes one reading over a timeline: how often it was
// read and hit, its pixel counts, its slowest reads and its commonest texts.
// A threshold is set from these on the live game (docs/state-design.md §5).
type ReadingStats struct {
	Name   string         `json:"name"`
	Read   int            `json:"read"`
	Hits   int            `json:"hits"`
	Errors int            `json:"errors,omitempty"`
	Counts []int          `json:"counts,omitempty"` // percentiles 10, 50, 90 of the counts on frames that read one
	MS     []float64      `json:"ms"`               // percentiles 50, 90 of the read time
	Texts  map[string]int `json:"texts,omitempty"`  // the commonest texts
}

// FieldStats summarizes one field: on how many frames it was known, how
// often it changed, how many observations were refused and its values.
type FieldStats struct {
	Name     string         `json:"name"`
	Known    int            `json:"known"`
	Changes  int            `json:"changes"`
	Rejected int            `json:"rejected,omitempty"`
	Values   map[string]int `json:"values,omitempty"` // the commonest values
}

// Report is a timeline's statistics.
type Report struct {
	Frames   int            `json:"frames"`
	Seconds  float64        `json:"seconds"`
	Readings []ReadingStats `json:"readings"`
	Fields   []FieldStats   `json:"fields"`
	// ReadMS is the percentiles 50 and 90 of all the readings' time on one
	// frame: what the state costs a frame.
	ReadMS []float64 `json:"read_ms"`
}

const topValues = 8

// Summarize computes the report of rows, in time order.
func Summarize(rows []Row) Report {
	r := Report{Frames: len(rows)}
	if len(rows) > 1 {
		r.Seconds = rows[len(rows)-1].T - rows[0].T
	}
	reads := map[string]*ReadingStats{}
	counts := map[string][]int{}
	ms := map[string][]float64{}
	texts := map[string]map[string]int{}
	fields := map[string]*FieldStats{}
	values := map[string]map[string]int{}
	last := map[string]string{}
	var frameMS []float64
	for _, row := range rows {
		total := 0.0
		for name, raw := range row.Readings {
			s := reads[name]
			if s == nil {
				s = &ReadingStats{Name: name}
				reads[name] = s
				texts[name] = map[string]int{}
			}
			s.Read++
			total += raw.MS
			ms[name] = append(ms[name], raw.MS)
			switch {
			case raw.Error != "":
				s.Errors++
			case raw.Hit:
				s.Hits++
			}
			if raw.Count > 0 {
				counts[name] = append(counts[name], raw.Count)
			}
			if raw.Text != "" {
				texts[name][raw.Text]++
			}
		}
		if len(row.Readings) > 0 {
			frameMS = append(frameMS, total)
		}
		for name, v := range row.Facts {
			f := fields[name]
			if f == nil {
				f = &FieldStats{Name: name}
				fields[name] = f
				values[name] = map[string]int{}
			}
			f.Known++
			values[name][v]++
		}
		for name := range fields {
			v, ok := row.Facts[name]
			if !ok {
				v = "\x00"
			}
			if prev, seen := last[name]; seen && prev != v {
				fields[name].Changes++
			}
			last[name] = v
		}
		for name := range row.Rejected {
			if f := fields[name]; f != nil {
				f.Rejected++
			} else {
				fields[name] = &FieldStats{Name: name, Rejected: 1}
				values[name] = map[string]int{}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(reads)) {
		s := reads[name]
		s.Counts = percentiles(counts[name], 10, 50, 90)
		s.MS = percentilesF(ms[name], 50, 90)
		s.Texts = top(texts[name])
		r.Readings = append(r.Readings, *s)
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		f := fields[name]
		f.Values = top(values[name])
		r.Fields = append(r.Fields, *f)
	}
	r.ReadMS = percentilesF(frameMS, 50, 90)
	return r
}

func top(m map[string]int) map[string]int {
	if len(m) == 0 {
		return nil
	}
	keys := slices.Collect(maps.Keys(m))
	sort.Slice(keys, func(i, j int) bool {
		return cmp.Or(cmp.Compare(m[keys[j]], m[keys[i]]), cmp.Compare(keys[i], keys[j])) < 0
	})
	out := map[string]int{}
	for _, k := range keys[:min(len(keys), topValues)] {
		out[k] = m[k]
	}
	return out
}

func percentiles(xs []int, ps ...int) []int {
	if len(xs) == 0 {
		return nil
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	out := make([]int, len(ps))
	for i, p := range ps {
		out[i] = s[min(len(s)-1, len(s)*p/100)]
	}
	return out
}

func percentilesF(xs []float64, ps ...int) []float64 {
	if len(xs) == 0 {
		return nil
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	out := make([]float64, len(ps))
	for i, p := range ps {
		out[i] = s[min(len(s)-1, len(s)*p/100)]
	}
	return out
}

// WriteMarkdown writes the report for a person: per reading the hit rate,
// the pixel counts and the commonest texts, per field how often it was
// known and its values.
func (r Report) WriteMarkdown(w io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# State report\n\n%d frames over %.1f s. The readings cost %s ms a frame (median, 90th percentile).\n\n", r.Frames, r.Seconds, joinF(r.ReadMS))
	b.WriteString("## Readings\n\n| Reading | Read | Hit | Errors | Count p10/p50/p90 | ms p50/p90 | Commonest texts |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, s := range r.Readings {
		fmt.Fprintf(&b, "| `%s` | %d | %d | %d | %s | %s | %s |\n", s.Name, s.Read, s.Hits, s.Errors, joinI(s.Counts), joinF(s.MS), cell(s.Texts))
	}
	b.WriteString("\n## Fields\n\n| Field | Known on | Changes | Refused | Values |\n| --- | --- | --- | --- | --- |\n")
	for _, f := range r.Fields {
		fmt.Fprintf(&b, "| `%s` | %d of %d | %d | %d | %s |\n", f.Name, f.Known, r.Frames, f.Changes, f.Rejected, cell(f.Values))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func joinI(xs []int) string {
	if len(xs) == 0 {
		return "—"
	}
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprint(x)
	}
	return strings.Join(parts, "/")
}

func joinF(xs []float64) string {
	if len(xs) == 0 {
		return "—"
	}
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("%.0f", x)
	}
	return strings.Join(parts, "/")
}

// cell lists a value count map, commonest first, escaped for a table.
func cell(m map[string]int) string {
	if len(m) == 0 {
		return "—"
	}
	keys := slices.Collect(maps.Keys(m))
	sort.Slice(keys, func(i, j int) bool {
		return cmp.Or(cmp.Compare(m[keys[j]], m[keys[i]]), cmp.Compare(keys[i], keys[j])) < 0
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		k2 := strings.NewReplacer("|", "\\|", "\n", " ").Replace(k)
		if len([]rune(k2)) > 40 {
			k2 = string([]rune(k2)[:40]) + "…"
		}
		parts[i] = fmt.Sprintf("%s ×%d", k2, m[k])
	}
	return strings.Join(parts, ", ")
}
