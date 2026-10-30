package cooktui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

// The palette is the console's (internal/webui/static/style.css): accent,
// muted, ok, bad and warn, light and dark.
type styles struct {
	accent, muted, ok, bad, warn, bold, box lipgloss.Style
}

func newStyles(dark bool) styles {
	pick := lipgloss.LightDark(dark)
	c := func(light, dark string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(pick(lipgloss.Color(light), lipgloss.Color(dark)))
	}
	return styles{
		accent: c("#1f6fd1", "#81c7ff"),
		muted:  c("#56637a", "#9caac0"),
		ok:     c("#17803d", "#6fdc8c"),
		bad:    c("#b42318", "#ff8a80"),
		warn:   c("#9a5b00", "#ffc860"),
		bold:   lipgloss.NewStyle().Bold(true),
		box: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(pick(lipgloss.Color("#d5dce8"), lipgloss.Color("#273246"))).
			Padding(0, 1),
	}
}

// Option kinds: a value, or an entry that opens a text field.
const (
	optValue = iota
	optType
	optSkip
)

type option struct {
	label, desc, value string
	kind               int
}

// choice is a vertical pick list: arrows or j/k move, a digit jumps,
// Enter picks, Space toggles when multi.
type choice struct {
	opts   []option
	cursor int
	multi  bool
	picked map[int]bool
}

func newChoice(opts []option, multi bool) choice {
	return choice{opts: opts, multi: multi, picked: map[int]bool{}}
}

// key handles one key; it reports whether the list was answered.
func (c *choice) key(k string) bool {
	switch k {
	case "up", "k", "shift+tab":
		c.cursor = (c.cursor + len(c.opts) - 1) % len(c.opts)
	case "down", "j", "tab":
		c.cursor = (c.cursor + 1) % len(c.opts)
	case "space", " ":
		if c.multi && c.opts[c.cursor].kind == optValue {
			c.picked[c.cursor] = !c.picked[c.cursor]
		}
	case "enter":
		return true
	default:
		if n, err := strconv.Atoi(k); err == nil && n >= 1 && n <= len(c.opts) {
			c.cursor = n - 1
			if !c.multi {
				return true
			}
			if c.opts[c.cursor].kind == optValue {
				c.picked[c.cursor] = !c.picked[c.cursor]
			}
		}
	}
	return false
}

// current is the option under the cursor.
func (c choice) current() option { return c.opts[c.cursor] }

// selected lists the toggled labels of a multi list, in order; with none
// toggled, the one under the cursor when it is a value.
func (c choice) selected() []string {
	var out []string
	for i, o := range c.opts {
		if c.picked[i] {
			out = append(out, o.label)
		}
	}
	if len(out) == 0 && c.current().kind == optValue {
		out = []string{c.current().label}
	}
	return out
}

func (c choice) view(st styles) string {
	var b strings.Builder
	for i, o := range c.opts {
		mark := "  "
		if i == c.cursor {
			mark = st.accent.Render("❯ ")
		}
		box := ""
		if c.multi && o.kind == optValue {
			box = "[ ] "
			if c.picked[i] {
				box = "[x] "
			}
		}
		label := fmt.Sprintf("%d. %s%s", i+1, box, o.label)
		if i == c.cursor {
			label = st.accent.Render(label)
		}
		b.WriteString(mark + label)
		if o.desc != "" {
			b.WriteString(st.muted.Render("  " + o.desc))
		}
		b.WriteString("\n")
	}
	return b.String()
}
