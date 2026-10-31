package bettergi

import (
	"fmt"
	"sort"
	"strings"
)

// LocalizerSubject is the gap subject every in-frame route shares: the
// minimap localizer, which needs the owner's client measurements and the
// world map.
const LocalizerSubject = "localizer minimap"

// Report renders import-report.md from the manifest: licenses, what can run
// today, why the rest cannot, the action mapping, and every route.
func Report(m *Manifest) string {
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	p("# BetterGI import report\n\n")
	p("- Scripts checkout: `%s`", m.Source.Scripts)
	if m.Source.ScriptsCommit != "" {
		p(" at `%s`", m.Source.ScriptsCommit)
	}
	p("\n- Combat strategies: `%s`\n", orNone(m.Source.Combat))
	p("- Map frame: BetterGI %s (`%s`), Teyvat only; see `map.json`\n\n", FrameSourceVersion, FrameSourceCommit[:12])

	writeLicenses(&b, m)
	writeSummary(&b, m)
	writeActions(&b, m)
	writeCombat(&b, m)
	writeRoutes(&b, m)
	return b.String()
}

func writeLicenses(b *strings.Builder, m *Manifest) {
	fmt.Fprintf(b, "## Licenses and what this pack may contain\n\n")
	if m.Source.ScriptsLicense == "none" {
		fmt.Fprintf(b, "- **bettergi-scripts-list** has no license file, so its routes and combat strategies remain all rights reserved by their contributors. This pack holds copies and derivatives of them (`bettergi/`, `routes/`, `combat/`) for the owner's own local use: do not publish or share it. AliceLoop's tests use synthesized fixtures in the same shape, not copied routes.\n")
	} else {
		fmt.Fprintf(b, "- **bettergi-scripts-list** license file: %s. Check its terms before sharing this pack; the copies under `bettergi/`, `routes/` and `combat/` are derived from it.\n", m.Source.ScriptsLicense)
	}
	fmt.Fprintf(b, "- **better-genshin-impact** is GPL-3.0. The pack holds facts read from its source (map constants, waypoint and action names, the combat DSL grammar), not its code.\n")
	fmt.Fprintf(b, "- **Map images, SIFT feature files, templates and models** are game artwork or BetterGI build outputs and are never copied into a pack. The world map is the external attachment `%s`:", TeyvatMapID)
	for _, x := range m.External {
		if x.ID == TeyvatMapID {
			fmt.Fprintf(b, " %s", strings.ReplaceAll(x.Status, "_", " "))
			if x.Path != "" {
				fmt.Fprintf(b, " (`%s`)", x.Path)
			}
			fmt.Fprintf(b, ". %s\n\n", x.Reason)
		}
	}
}

func writeSummary(b *strings.Builder, m *Manifest) {
	counts, after := map[string]int{}, map[string]int{}
	for _, r := range m.Routes {
		counts[r.Status]++
		after[r.StatusWithout(LocalizerSubject)]++
	}
	order := []string{Runnable, string(NeedsData), string(EngineGap), string(OutOfFrame), string(Invalid)}
	fmt.Fprintf(b, "## Summary\n\n%d routes. Status is the most severe gap: `needs_data` routes need only owner or game data, `engine_gap` routes need a node type AliceLoop does not have.\n\n", len(m.Routes))
	fmt.Fprintf(b, "| Status | Today | With the minimap localizer's data |\n| --- | ---: | ---: |\n")
	for _, s := range order {
		fmt.Fprintf(b, "| %s | %d | %d |\n", s, counts[s], after[s])
	}
	switch v := LocalizerVerdict(); v.Class {
	case Mapped:
	case NeedsData:
		fmt.Fprintf(b, "\n**Runnable today: %d.** Every route on the Teyvat frame localizes on the world map, which needs data: %s.\n", counts[Runnable], v.Reason)
	default:
		fmt.Fprintf(b, "\n**Runnable today: %d.** Every route on the Teyvat frame needs the engine to localize on the world map: %s.\n", counts[Runnable], v.Reason)
	}
	fmt.Fprintf(b, "\n### What blocks routes\n\n| Construct | Class | Routes | Why |\n| --- | --- | ---: | --- |\n")
	type row struct {
		subject string
		class   Class
		routes  int
		reason  string
	}
	rows := map[string]*row{}
	for _, r := range m.Routes {
		for _, g := range r.Gaps {
			key := gapFamily(g.Subject) + "|" + string(g.Class)
			if rows[key] == nil {
				rows[key] = &row{subject: gapFamily(g.Subject), class: g.Class, reason: familyReason(g)}
			}
			rows[key].routes++
		}
	}
	list := make([]*row, 0, len(rows))
	for _, r := range rows {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].routes != list[j].routes {
			return list[i].routes > list[j].routes
		}
		if list[i].subject != list[j].subject {
			return list[i].subject < list[j].subject
		}
		return list[i].class < list[j].class
	})
	for _, r := range list {
		fmt.Fprintf(b, "| %s | %s | %d | %s |\n", cell(r.subject), r.class, r.routes, cell(r.reason))
	}
	fmt.Fprintln(b)
}

// gapFamily groups gaps for the summary: one row per action, not per
// parameter set.
func gapFamily(subject string) string {
	if strings.HasPrefix(subject, "action combat_script(") {
		return "action combat_script (inline scripts)"
	}
	if i := strings.Index(subject, "("); i > 0 && strings.HasPrefix(subject, "action ") {
		return subject[:i]
	}
	return subject
}

// familyReason explains a summary row; inline combat scripts differ per
// waypoint, so their row points at the combat section instead.
func familyReason(g Gap) string {
	if !strings.HasPrefix(g.Subject, "action combat_script(") {
		return g.Reason
	}
	switch g.Class {
	case NeedsData:
		return "the script switches to named characters: needs the owner's team slots"
	case EngineGap:
		return "a command has no translation; see Combat strategies"
	}
	return "BetterGI itself rejects the script"
}

func writeActions(b *strings.Builder, m *Manifest) {
	type agg struct {
		uses, nodes int
		classes     map[Class]int
		verdict     Verdict
	}
	byAction := map[string]*agg{}
	for _, n := range m.ActionNodes {
		a := byAction[n.Action]
		if a == nil {
			a = &agg{classes: map[Class]int{}, verdict: n.Verdict}
			byAction[n.Action] = a
		}
		a.uses += n.Uses
		a.nodes++
		a.classes[n.Verdict.Class]++
	}
	names := make([]string, 0, len(byAction))
	for n := range byAction {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if byAction[names[i]].uses != byAction[names[j]].uses {
			return byAction[names[i]].uses > byAction[names[j]].uses
		}
		return names[i] < names[j]
	})
	fmt.Fprintf(b, "## Action mapping\n\nA waypoint's `action` becomes the name of a recipe node run on arrival (`BetterGI.<action>[.<params digest>]`, listed in `manifest.json` under `action_nodes`).\n\n")
	fmt.Fprintf(b, "| BetterGI action | Waypoints | Distinct nodes | Class | AliceLoop node | Notes |\n| --- | ---: | ---: | --- | --- | --- |\n")
	var gaps []string
	for _, n := range names {
		a := byAction[n]
		class, node, note := string(a.verdict.Class), a.verdict.Node, a.verdict.Reason
		if n == "combat_script" {
			class, node = classMix(a.classes), "ClickKey/LongPressKey/Click/LongPress/DoNothing"
			note = "inline scripts translate command by command; see each action node's verdict"
		}
		fmt.Fprintf(b, "| %s | %d | %d | %s | %s | %s |\n", n, a.uses, a.nodes, class, cell(orNone(node)), cell(note))
		if a.classes[EngineGap] > 0 || a.classes[Invalid] > 0 {
			gaps = append(gaps, n)
		}
	}
	fmt.Fprintf(b, "\nWaypoint types: `path` and `target` map to `AliceNavigate` route waypoints; `teleport` and `orientation` have no node (see below).\n")
	fmt.Fprintf(b, "\n### BetterGI actions with no AliceLoop node type\n\n- teleport waypoints — %s\n- orientation waypoints — %s\n", WaypointTypeVerdict("teleport").Reason, WaypointTypeVerdict("orientation").Reason)
	for _, n := range gaps {
		if n == "combat_script" {
			fmt.Fprintf(b, "- combat_script, only the %d inline scripts using commands listed under *Combat strategies*\n", byAction[n].classes[EngineGap])
			continue
		}
		fmt.Fprintf(b, "- %s\n", n)
	}
	fmt.Fprintln(b)
}

func classMix(c map[Class]int) string {
	var parts []string
	for _, k := range []Class{Mapped, NeedsData, EngineGap, Invalid} {
		if c[k] > 0 {
			parts = append(parts, fmt.Sprintf("%s ×%d", k, c[k]))
		}
	}
	return strings.Join(parts, ", ")
}

func writeCombat(b *strings.Builder, m *Manifest) {
	fmt.Fprintf(b, "## Combat strategies\n\n")
	fmt.Fprintf(b, "Supported subset of BetterGI's combat DSL: `e`/`skill` (tap E), `e(hold)` (hold E 1000 ms), `q`/`burst` (tap Q, without BetterGI's readiness check), `attack(s)` (clicks every 200 ms), `charge(s)` (press 1000 ms by default), `wait(s)`/`after`, `walk(dir,s)` and `w/a/s/d(s)` (hold the key), `jump`/`j` (tap Space), `click`/`click(left)`, `keydown`/`keyup`/`keypress` of keyboard keys, `scroll(n)`, and `round(...)` prefixes (kept as each step's rounds). Not supported: `e(wait)`, `e(fast)`, `ready`, `check`, `dash`, `mousedown`, `mouseup`, `moveby`, `click(right|middle)` and mouse buttons in key commands. Switching to a named character needs the owner's team slots.\n\n")
	if len(m.Combat) == 0 {
		fmt.Fprintf(b, "No strategy directory was found.\n\n")
	} else {
		fmt.Fprintf(b, "| Strategy | Characters | Class | Why |\n| --- | --- | --- | --- |\n")
		for _, c := range m.Combat {
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n", cell(c.Origin), cell(strings.Join(c.Characters, ", ")), c.Verdict.Class, cell(c.Verdict.Reason))
		}
		fmt.Fprintln(b)
	}
	unsupported := map[string]int{}
	for _, n := range m.ActionNodes {
		if n.Script == nil {
			continue
		}
		for _, s := range n.Script.Unsupported() {
			method, _, _ := strings.Cut(s.Source, "(")
			unsupported[method] += n.Uses
		}
	}
	if len(unsupported) > 0 {
		fmt.Fprintf(b, "Untranslatable commands in inline `combat_script` waypoints (waypoint uses): ")
		keys := make([]string, 0, len(unsupported))
		for k := range unsupported {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			if i > 0 {
				fmt.Fprintf(b, ", ")
			}
			fmt.Fprintf(b, "`%s` %d", k, unsupported[k])
		}
		fmt.Fprintf(b, ".\n\n")
	}
}

func writeRoutes(b *strings.Builder, m *Manifest) {
	fmt.Fprintf(b, "## Routes\n\n| Route | Origin | Status | Without localizer gap | Actions | Gaps |\n| --- | --- | --- | --- | --- | --- |\n")
	for _, r := range m.Routes {
		var gaps []string
		for _, g := range r.Gaps {
			gaps = append(gaps, fmt.Sprintf("%s (%s)", gapFamily(g.Subject), g.Class))
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s |\n", cell(r.Name), cell(r.Origin), r.Status, r.StatusWithout(LocalizerSubject),
			cell(strings.Join(r.Actions, ", ")), cell(strings.Join(gaps, "; ")))
	}
}

func cell(s string) string {
	s = strings.NewReplacer("|", `\|`, "\r", " ", "\n", " ").Replace(s)
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

func orNone(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
