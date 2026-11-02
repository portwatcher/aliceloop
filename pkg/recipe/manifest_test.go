package recipe

import (
	"bytes"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/cond"
)

func TestManifestBlocksAreValidated(t *testing.T) {
	b := MenuChain()
	b.Entries = []Entry{{Name: "Start", Timeout: "2m"}, {Name: "Done", Timeout: "30s", Optional: true}, {Name: "Start", Timeout: "1m"}}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Recipe){
		"blank window title": func(b *Recipe) { b.Game.WindowTitle = " " },
		"no game id":         func(b *Recipe) { b.Game.ID = "" },
		"no title":           func(b *Recipe) { b.Game.Title = "" },
		"platform":           func(b *Recipe) { b.Game.Platform = "linux" },
		"language":           func(b *Recipe) { b.Game.Language = "Chinese" },
		"process path":       func(b *Recipe) { b.Game.ProcessName = `C:\Games\YuanShen.exe` },
		"unknown start":      func(b *Recipe) { b.Game.StartScreen = "lobby" },
		"no start screen":    func(b *Recipe) { b.Game.StartScreen = "" },
		"start without screens": func(b *Recipe) {
			b.Screens = nil
			b.Game.StartScreen = "main"
		},
		"unknown entry":    func(b *Recipe) { b.Entries[0].Name = "Nowhere" },
		"timeout syntax":   func(b *Recipe) { b.Entries[0].Timeout = "5 minutes" },
		"zero timeout":     func(b *Recipe) { b.Entries[0].Timeout = "0s" },
		"missing timeout":  func(b *Recipe) { b.Entries[0].Timeout = "" },
		"too many entries": func(b *Recipe) { b.Entries = make([]Entry, MaxEntries+1) },
	} {
		c := MenuChain()
		c.Entries = append([]Entry(nil), b.Entries...)
		change(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestEntryConditionsAreValidated(t *testing.T) {
	base := func() Recipe {
		b := MenuChain()
		b.Game.OtherStartScreens = []string{"character"}
		b.Entries = []Entry{
			{Name: "Start", Timeout: "1m", SkipWhen: "Sig.Teleported"},
			{Name: "Tap.Source", Timeout: "1m"},
			{Name: "Start", Timeout: "1m", Repeat: &Repeat{Until: "Done", Max: 3, From: "Tap.Source"}},
			{Name: "Done", Timeout: "1m", Repeat: &Repeat{Until: "Sig.Main", Max: 1}},
		}
		return b
	}
	b := base()
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := []int{b.RepeatFrom(0), b.RepeatFrom(2), b.RepeatFrom(3)}; got[0] != -1 || got[1] != 1 || got[2] != 3 {
		t.Fatalf("repeat blocks %v", got)
	}
	if got := b.Game.StartScreens(); len(got) != 2 || got[0] != "main" || got[1] != "character" {
		t.Fatalf("start screens %v", got)
	}
	for name, change := range map[string]func(*Recipe){
		"skip_when undefined":       func(b *Recipe) { b.Entries[0].SkipWhen = "Nowhere" },
		"skip_when acts":            func(b *Recipe) { b.Entries[0].SkipWhen = "Tap.Source" },
		"skip_when direct hit":      func(b *Recipe) { b.Entries[0].SkipWhen = "Blocked" },
		"skip_when decide":          func(b *Recipe) { b.Entries[0].SkipWhen = "Decide.Main" },
		"until undefined":           func(b *Recipe) { b.Entries[2].Repeat.Until = "" },
		"until with next":           func(b *Recipe) { b.Entries[2].Repeat.Until = "Start" },
		"zero passes":               func(b *Recipe) { b.Entries[2].Repeat.Max = 0 },
		"too many passes":           func(b *Recipe) { b.Entries[2].Repeat.Max = MaxPasses + 1 },
		"from later entry":          func(b *Recipe) { b.Entries[2].Repeat.From = "Done" },
		"from unknown":              func(b *Recipe) { b.Entries[2].Repeat.From = "Nowhere" },
		"overlapping blocks":        func(b *Recipe) { b.Entries[3].Repeat.From = "Start" },
		"other start not a screen":  func(b *Recipe) { b.Game.OtherStartScreens = []string{"lobby"} },
		"other start repeats start": func(b *Recipe) { b.Game.OtherStartScreens = []string{"main"} },
	} {
		c := base()
		change(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestManifestLeavesThePipelineUnchanged: the game block and the entries
// are for `run`; Maa's pipeline is generated from the nodes alone.
func TestManifestLeavesThePipelineUnchanged(t *testing.T) {
	b := MenuChain()
	before, err := b.MaaPipeline()
	if err != nil {
		t.Fatal(err)
	}
	b.Game.Elevated, b.Game.ProcessName = true, "Game.exe"
	b.Entries = []Entry{{Name: "Start", Description: "the chain", Timeout: "1m"}}
	after, err := b.MaaPipeline()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("pipeline changed: %v", err)
	}
}

// TestExamplesCarryTheManifest keeps both live-verified examples loadable
// with their game blocks and entries.
func TestExamplesCarryTheManifest(t *testing.T) {
	for name, want := range map[string]string{"zzz_daily": "ZenlessZoneZero", "genshin_daily": "原神"} {
		l, err := Load(filepath.Join("..", "..", "examples", name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if l.Game.WindowTitle != want || !l.Game.Elevated || len(l.Entries) == 0 || l.Game.StartScreen == "" {
			t.Fatalf("%s manifest: %+v, %d entries", name, l.Game, len(l.Entries))
		}
		for _, e := range l.Entries {
			if strings.Contains(e.Name, "Katheryne") {
				t.Fatalf("%s lists an unbuilt entry %s", name, e.Name)
			}
		}
	}
}

// TestGenshinCraftStopsAtFive keeps held plus crafted at the owner's target of
// five: 合成 past it did nothing live (2026-11-01), with no receipt.
func TestGenshinCraftStopsAtFive(t *testing.T) {
	l, err := Load(filepath.Join("..", "..", "examples", "genshin_daily"))
	if err != nil {
		t.Fatal(err)
	}
	when := map[string]cond.Condition{}
	for _, n := range l.Nodes {
		if n.Name == "CF.Minus" || n.Name == "CF.Plus" || n.Name == "CF.Go" {
			when[n.Name] = n.Action.Require.When
		}
	}
	for held := 0; held <= 5; held++ {
		for count := 1; count <= 5; count++ {
			readings := map[string]string{"item": "浓缩树脂", "go": "合成", "resin": "192", "condensed": strconv.Itoa(held), "count": strconv.Itoa(count)}
			room := 5 - held
			for name, want := range map[string]bool{
				"CF.Minus": held < 5 && count > room,
				"CF.Plus":  held < 5 && count < room,
				"CF.Go":    held < 5 && count <= room,
			} {
				if got := when[name].Match(readings, ""); got != want {
					t.Errorf("%s with %d held, count %d: %v, want %v", name, held, count, got, want)
				}
			}
		}
	}
	// A count that cannot be read authorizes nothing.
	for name, c := range when {
		if c.Match(map[string]string{"item": "浓缩树脂", "go": "合成", "resin": "192", "count": "1"}, "") {
			t.Errorf("%s matched without the condensed reading", name)
		}
	}
}

// TestZZZCombatCarriesAFullBattery keeps the combat loop's limits above a full
// battery plus the coffee: 320, sixteen fights of 20. 完成's limit of 10 stopped
// the eleventh fight live (2026-11-02), where each node's hits per fight and the
// 91 s of the slowest fight were measured.
func TestZZZCombatCarriesAFullBattery(t *testing.T) {
	const fights = 16
	l, err := Load(filepath.Join("..", "..", "examples", "zzz_daily"))
	if err != nil {
		t.Fatal(err)
	}
	perFight := map[string]int{"CB.Next": 1, "CB.Deploy": 1, "CB.Complete": 1, "CB.G.Wait": 1, "CB.F.Wait": 5, "CB.Fight": 2}
	seen := 0
	for _, n := range l.Nodes {
		hits, ok := perFight[n.Name]
		if !ok {
			continue
		}
		seen++
		if n.MaxHit != nil && *n.MaxHit < hits*fights {
			t.Errorf("%s: max_hit %d, %d fights take %d", n.Name, *n.MaxHit, fights, hits*fights)
		}
	}
	if seen != len(perFight) {
		t.Errorf("found %d of the %d combat nodes", seen, len(perFight))
	}
	for _, e := range l.Entries {
		if e.Name != "Combat" {
			continue
		}
		d, err := e.Duration()
		if err != nil {
			t.Fatal(err)
		}
		if need := fights * 91 * time.Second; d < need {
			t.Errorf("Combat timeout %s, %d fights take %s", d, fights, need)
		}
	}
}
