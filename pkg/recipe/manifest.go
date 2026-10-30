package recipe

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// Game says which game a recipe drives and how `run` finds it: the visible
// window, the executable, the screen the entries start from, and whether
// the game runs as administrator (its input then needs the elevated helper).
type Game struct {
	// ID is a short stable name, such as genshin_impact.
	ID    string `json:"id"`
	Title string `json:"title"`
	// WindowTitle is the visible title of the game's window, exact or a
	// substring of it.
	WindowTitle string `json:"window_title"`
	// ProcessName is the executable's file name, such as YuanShen.exe.
	ProcessName string `json:"process_name,omitempty"`
	// Language is the client's language tag, such as zh-CN: the OCR labels
	// of the recipe are in it.
	Language string `json:"language"`
	Platform string `json:"platform"`
	// StartScreen names the screen of the catalog the entries start from.
	// A recipe without a screen catalog leaves it empty.
	StartScreen string `json:"start_screen,omitempty"`
	// OtherStartScreens are further catalog screens the first entry also
	// starts from, such as the title a freshly launched client stops on.
	OtherStartScreens []string `json:"other_start_screens,omitempty"`
	Elevated          bool     `json:"elevated,omitempty"`
}

// StartScreens are the screens `run` accepts before the first entry.
func (g Game) StartScreens() []string {
	if g.StartScreen == "" {
		return nil
	}
	return append([]string{g.StartScreen}, g.OtherStartScreens...)
}

// Platforms a recipe can target.
const (
	PlatformWindows = "windows"
	PlatformAndroid = "android"
)

// Entry is one step of the sequence `run` executes, in order: the node it
// posts, what it does, and its wall-time cap as a duration string such as
// "5m". An optional entry that fails does not stop the sequence.
//
// Conditions are recognition nodes of the recipe, run on a fresh frame
// between entries: SkipWhen skips the entry when it hits, and Repeat runs
// the entry, or the block of entries ending at it, again until its Until
// node hits or Max passes ran.
type Entry struct {
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Timeout     string  `json:"timeout"`
	Optional    bool    `json:"optional,omitempty"`
	SkipWhen    string  `json:"skip_when,omitempty"`
	Repeat      *Repeat `json:"repeat,omitempty"`
}

// Repeat closes a loop at its entry. From names the first entry of the
// block, the nearest entry of that name at or before this one; empty is
// this entry alone. Until is checked after each pass of the block.
type Repeat struct {
	Until string `json:"until"`
	Max   int    `json:"max"`
	From  string `json:"from,omitempty"`
}

// Recovery is one thing a model-backed resolver (design §8.6) may do when
// a recipe's blocker reaches it: run Node as a sub-task. The model sees
// only the descriptions and the screen, and chooses one of them or none;
// it never writes a node, a coordinate or a key. A recovery is a node of
// the recipe such as its close-everything entry or a single ESC press.
type Recovery struct {
	Node        string `json:"node"`
	Description string `json:"description"`
}

// MaxEntries bounds the sequence, MaxPasses a repeat and MaxRecoveries the
// choices a resolver offers a model (one more, "none", is always added).
const (
	MaxEntries    = 64
	MaxPasses     = 20
	MaxRecoveries = 25
)

var (
	gameID      = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,63}$`)
	languageTag = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)
)

// Duration is the entry's parsed timeout.
func (e Entry) Duration() (time.Duration, error) {
	d, err := time.ParseDuration(e.Timeout)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("entry %s: timeout %q is not a positive duration", e.Name, e.Timeout)
	}
	return d, nil
}

func (g Game) validate(screens map[string]bool) error {
	if !gameID.MatchString(g.ID) {
		return fmt.Errorf("game.id must be 1–64 lowercase letters, digits or underscores")
	}
	if strings.TrimSpace(g.Title) == "" {
		return fmt.Errorf("game.title must not be blank")
	}
	if strings.TrimSpace(g.WindowTitle) == "" {
		return fmt.Errorf("game.window_title must not be blank")
	}
	if p := g.ProcessName; p != "" && (strings.TrimSpace(p) != p || strings.ContainsAny(p, `/\:`)) {
		return fmt.Errorf("game.process_name must be a file name, not a path")
	}
	if !languageTag.MatchString(g.Language) {
		return fmt.Errorf("game.language must be a language tag such as zh-CN")
	}
	if g.Platform != PlatformWindows && g.Platform != PlatformAndroid {
		return fmt.Errorf("game.platform must be %s or %s", PlatformWindows, PlatformAndroid)
	}
	switch {
	case len(screens) > 0 && g.StartScreen == "":
		return fmt.Errorf("game.start_screen must name a screen of the catalog")
	case g.StartScreen != "" && !screens[g.StartScreen]:
		return fmt.Errorf("game.start_screen %q is not a screen of the catalog", g.StartScreen)
	case g.StartScreen == "" && len(g.OtherStartScreens) > 0:
		return fmt.Errorf("game.other_start_screens needs a start_screen")
	}
	seen := map[string]bool{g.StartScreen: true}
	for _, s := range g.OtherStartScreens {
		if !screens[s] || seen[s] {
			return fmt.Errorf("game.other_start_screens: %q is not another screen of the catalog", s)
		}
		seen[s] = true
	}
	return nil
}

// RepeatFrom is the index of the first entry of the block entry i repeats:
// the nearest entry named Repeat.From at or before i, or i itself. It is -1
// when the entry has no repeat or no such entry precedes it.
func (r Recipe) RepeatFrom(i int) int {
	if i < 0 || i >= len(r.Entries) || r.Entries[i].Repeat == nil {
		return -1
	}
	from := r.Entries[i].Repeat.From
	if from == "" {
		return i
	}
	for j := i; j >= 0; j-- {
		if r.Entries[j].Name == from {
			return j
		}
	}
	return -1
}

func (r Recipe) validateEntries(idx map[string]*Node) error {
	if len(r.Entries) > MaxEntries {
		return fmt.Errorf("entries: at most %d", MaxEntries)
	}
	// block[k] is the repeat block entry k belongs to, by its last entry.
	block := make([]int, len(r.Entries))
	for i := range block {
		block[i] = -1
	}
	for i, e := range r.Entries {
		if idx[e.Name] == nil {
			return fmt.Errorf("entries[%d]: node %q is not defined", i, e.Name)
		}
		if _, err := e.Duration(); err != nil {
			return fmt.Errorf("entries[%d]: %w", i, err)
		}
		if e.SkipWhen != "" {
			if err := conditionNode(idx, e.SkipWhen); err != nil {
				return fmt.Errorf("entries[%d] (%s): skip_when: %w", i, e.Name, err)
			}
		}
		if e.Repeat == nil {
			continue
		}
		if err := conditionNode(idx, e.Repeat.Until); err != nil {
			return fmt.Errorf("entries[%d] (%s): repeat.until: %w", i, e.Name, err)
		}
		if e.Repeat.Max < 1 || e.Repeat.Max > MaxPasses {
			return fmt.Errorf("entries[%d] (%s): repeat.max must be 1–%d", i, e.Name, MaxPasses)
		}
		from := r.RepeatFrom(i)
		if from < 0 {
			return fmt.Errorf("entries[%d] (%s): repeat.from %q names no entry at or before it", i, e.Name, e.Repeat.From)
		}
		for k := from; k <= i; k++ {
			if block[k] >= 0 {
				return fmt.Errorf("entries[%d] (%s): its repeat block overlaps the block ending at entries[%d]", i, e.Name, block[k])
			}
			block[k] = i
		}
	}
	return nil
}

func (r Recipe) validateRecoveries(idx map[string]*Node) error {
	if len(r.Recoveries) > MaxRecoveries {
		return fmt.Errorf("recoveries: at most %d", MaxRecoveries)
	}
	seen := map[string]bool{}
	for i, rc := range r.Recoveries {
		switch {
		case idx[rc.Node] == nil:
			return fmt.Errorf("recoveries[%d]: node %q is not defined", i, rc.Node)
		case seen[rc.Node]:
			return fmt.Errorf("recoveries[%d]: node %q listed twice", i, rc.Node)
		case strings.TrimSpace(rc.Description) == "" || len(rc.Description) > 200:
			return fmt.Errorf("recoveries[%d] (%s): description must be 1–200 characters", i, rc.Node)
		}
		seen[rc.Node] = true
	}
	return nil
}

// conditionNode refuses a condition that is not a recognition-only node:
// one that acts or continues would have effects beyond its own frame, a
// DirectHit always hits, and AliceDecide narrows a next list.
func conditionNode(idx map[string]*Node, name string) error {
	n := idx[name]
	switch {
	case n == nil:
		return fmt.Errorf("node %q is not defined", name)
	case n.Action.Type != DoNothing || len(n.Next) > 0 || len(n.OnError) > 0:
		return fmt.Errorf("node %q must be recognition-only (DoNothing, no next or on_error)", name)
	case n.Recognition.Type == DirectHit:
		return fmt.Errorf("node %q is a DirectHit and always hits", name)
	case n.Recognition.Type == node.Decide:
		return fmt.Errorf("node %q is an AliceDecide; use the candidates' own recognitions", name)
	}
	return nil
}
