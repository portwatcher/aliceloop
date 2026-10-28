package recipe

import (
	"fmt"
	"regexp"
	"strings"
	"time"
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
	Elevated    bool   `json:"elevated,omitempty"`
}

// Platforms a recipe can target.
const (
	PlatformWindows = "windows"
	PlatformAndroid = "android"
)

// Entry is one step of the sequence `run` executes, in order: the node it
// posts, what it does, and its wall-time cap as a duration string such as
// "5m". An optional entry that fails does not stop the sequence.
type Entry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Timeout     string `json:"timeout"`
	Optional    bool   `json:"optional,omitempty"`
}

// MaxEntries bounds the sequence.
const MaxEntries = 64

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
	}
	return nil
}

func (r Recipe) validateEntries(idx map[string]*Node) error {
	if len(r.Entries) > MaxEntries {
		return fmt.Errorf("entries: at most %d", MaxEntries)
	}
	for i, e := range r.Entries {
		if idx[e.Name] == nil {
			return fmt.Errorf("entries[%d]: node %q is not defined", i, e.Name)
		}
		if _, err := e.Duration(); err != nil {
			return fmt.Errorf("entries[%d]: %w", i, err)
		}
	}
	return nil
}
