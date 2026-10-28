package bettergi

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// CurrentCharacter is BetterGI's name for "whoever is on the field"
// (CombatScriptParser.CurrentAvatarName): commands without a character
// prefix, allowed in a waypoint's inline combat_script.
const CurrentCharacter = "当前角色"

// Script is a BetterGI combat strategy (repo/combat/*.txt, or a waypoint's
// combat_script action_params) translated into per-character macro data.
// Lines keep BetterGI's order: a strategy is one rotation, each line one
// character's turn. Characters indexes the lines by character.
type Script struct {
	Name       string          `json:"name,omitempty"`
	Source     string          `json:"source,omitempty"`
	Authors    []string        `json:"authors,omitempty"`
	Lines      []Line          `json:"lines"`
	Characters []CharacterRefs `json:"characters"`
	// Error is BetterGI's own parse failure (an unknown method, a missing
	// character prefix); BetterGI refuses such a script, and so does the pack.
	Error string `json:"error,omitempty"`
}

// CharacterRefs lists the lines (indexes into Lines) of one character.
type CharacterRefs struct {
	Name  string `json:"name"`
	Lines []int  `json:"lines"`
}

// Line is one character's commands from one script line.
type Line struct {
	Character string      `json:"character"`
	Source    string      `json:"source"`
	Steps     []MacroStep `json:"steps"`
}

// MacroStep is one translated command: a key or mouse primitive with the Maa
// action type that performs it, or Unsupported with the reason.
//
// Ops: tap (Maa ClickKey), hold (LongPressKey, MS), down (KeyDown), up
// (KeyUp), click (Click on the DirectHit box, Repeat times IntervalMS apart),
// press (LongPress, MS), wait (DoNothing with post_delay_ms MS), scroll
// (Scroll, DY = clicks × 120), noop (DoNothing). Keys are Win32 virtual-key
// codes: BetterGI runs only on Windows.
type MacroStep struct {
	Op          string `json:"op,omitempty"`
	Maa         string `json:"maa,omitempty"`
	Key         string `json:"key,omitempty"`
	VK          int    `json:"vk,omitempty"`
	Button      string `json:"button,omitempty"`
	MS          int    `json:"ms,omitempty"`
	Repeat      int    `json:"repeat,omitempty"`
	IntervalMS  int    `json:"interval_ms,omitempty"`
	DY          int    `json:"dy,omitempty"`
	Rounds      []int  `json:"rounds,omitempty"`
	Note        string `json:"note,omitempty"`
	Source      string `json:"source"`
	Unsupported string `json:"unsupported,omitempty"`
}

// Unsupported lists the commands the macro cannot express.
func (s Script) Unsupported() []MacroStep {
	var out []MacroStep
	for _, l := range s.Lines {
		for _, st := range l.Steps {
			if st.Unsupported != "" {
				out = append(out, st)
			}
		}
	}
	return out
}

// Named reports whether the script switches to named characters, which
// needs the owner's team slots (a slot key per character) to run.
func (s Script) Named() bool {
	for _, c := range s.Characters {
		if c.Name != CurrentCharacter {
			return true
		}
	}
	return false
}

// ParseScript parses BetterGI's combat DSL (CombatScriptParser.ParseContext)
// and translates every command. inline is true for a waypoint's
// combat_script parameters, where a line without a character prefix means
// the current character; strategy files require the prefix.
//
// Grammar (BetterGI): lines split on newlines and ';'; "//" and "#" lines
// are comments; full-width （）， are normalized. A line is
// "<character> <commands>" with the first space outside parentheses as the
// separator. Commands split on '|' into parts and each part on ',' (with
// parentheses re-joined); a part starting with round(1,3-5) limits the rest
// of the part to those fight rounds. A command is method or method(args).
func ParseScript(text string, inline bool) Script {
	var s Script
	for _, raw := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		l := strings.NewReplacer("（", "(", "）", ")", "，", ",").Replace(strings.TrimSpace(raw))
		if a, ok := author(l); ok {
			s.Authors = append(s.Authors, a)
		}
		if l == "" || strings.HasPrefix(l, "//") || strings.HasPrefix(l, "#") {
			continue
		}
		for _, part := range strings.Split(l, ";") {
			if strings.TrimSpace(part) == "" {
				continue
			}
			line, err := parseLine(strings.TrimSpace(part), inline)
			if err != nil {
				s.Error = err.Error()
				return s
			}
			s.Lines = append(s.Lines, line)
		}
	}
	for i, l := range s.Lines {
		found := false
		for j := range s.Characters {
			if s.Characters[j].Name == l.Character {
				s.Characters[j].Lines = append(s.Characters[j].Lines, i)
				found = true
			}
		}
		if !found {
			s.Characters = append(s.Characters, CharacterRefs{Name: l.Character, Lines: []int{i}})
		}
	}
	return s
}

func author(l string) (string, bool) {
	t := strings.TrimSpace(strings.TrimPrefix(l, "//"))
	if t == l || !strings.HasPrefix(t, "作者") {
		return "", false
	}
	t = strings.TrimLeft(strings.TrimPrefix(t, "作者"), ":： ")
	return strings.TrimSpace(t), t != ""
}

func parseLine(line string, inline bool) (Line, error) {
	depth, sep := 0, -1
	for i, r := range line {
		if r == '(' {
			depth++
		} else if r == ')' {
			depth--
		} else if r == ' ' && depth == 0 {
			sep = i
			break
		}
	}
	out := Line{Character: CurrentCharacter, Source: line}
	commands := line
	if sep > 0 {
		out.Character, commands = line[:sep], line[sep+1:]
	} else if !inline {
		return Line{}, fmt.Errorf("line %q: a character and its commands must be separated by a space", line)
	}
	for _, part := range strings.Split(commands, "|") {
		if part == "" {
			continue
		}
		cmds, err := splitCommands(part)
		if err != nil {
			return Line{}, err
		}
		var rounds []int
		for i, c := range cmds {
			method, args, err := splitCommand(c)
			if err != nil {
				return Line{}, err
			}
			if method == "round" && i == 0 {
				if rounds, err = parseRounds(args); err != nil {
					return Line{}, err
				}
				continue
			}
			st, err := translate(method, args)
			if err != nil {
				return Line{}, err
			}
			st.Source, st.Rounds = strings.TrimSpace(c), rounds
			out.Steps = append(out.Steps, st)
		}
	}
	return out, nil
}

// splitCommands splits on commas outside parentheses.
func splitCommands(part string) ([]string, error) {
	var out []string
	pieces := strings.Split(part, ",")
	for i := 0; i < len(pieces); i++ {
		c := pieces[i]
		if c == "" {
			continue
		}
		for strings.Contains(c, "(") && !strings.Contains(c, ")") {
			i++
			if i >= len(pieces) {
				return nil, fmt.Errorf("command %q has unbalanced parentheses", c)
			}
			c += "," + pieces[i]
			if strings.Count(c, "(") > 1 {
				return nil, fmt.Errorf("command %q has unbalanced parentheses", c)
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func splitCommand(c string) (string, []string, error) {
	c = strings.TrimSpace(c)
	open := strings.Index(c, "(")
	if open <= 0 {
		return c, nil, nil
	}
	end := strings.Index(c, ")")
	if end < open {
		return "", nil, fmt.Errorf("command %q has unbalanced parentheses", c)
	}
	var args []string
	for _, a := range strings.Split(c[open+1:end], ",") {
		args = append(args, strings.TrimSpace(a))
	}
	return strings.TrimSpace(c[:open]), args, nil
}

func parseRounds(args []string) ([]int, error) {
	var out []int
	for _, a := range args {
		lo, hi, isRange := strings.Cut(a, "-")
		start, err1 := strconv.Atoi(strings.TrimSpace(lo))
		end := start
		var err2 error
		if isRange {
			end, err2 = strconv.Atoi(strings.TrimSpace(hi))
		}
		if a == "" || err1 != nil || err2 != nil || start <= 0 || end < start {
			return nil, fmt.Errorf("round(...) needs positive rounds or ranges, got %q", a)
		}
		for r := start; r <= end; r++ {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("round(...) needs at least one round")
	}
	return out, nil
}

// methods maps BetterGI's method aliases (Method.cs) to canonical names.
var methods = map[string]string{
	"skill": "skill", "e": "skill", "burst": "burst", "q": "burst",
	"attack": "attack", "普攻": "attack", "普通攻击": "attack", "charge": "charge", "重击": "charge",
	"wait": "wait", "after": "wait", "等待": "wait", "ready": "ready", "完成": "ready", "check": "check", "检测": "check",
	"walk": "walk", "行走": "walk", "w": "w", "a": "a", "s": "s", "d": "d",
	"dash": "dash", "冲刺": "dash", "jump": "jump", "j": "jump", "跳跃": "jump",
	"mousedown": "mousedown", "mouseup": "mouseup", "click": "click", "moveby": "moveby",
	"keydown": "keydown", "keyup": "keyup", "keypress": "keypress",
	"scroll": "scroll", "verticalscroll": "scroll", "round": "round",
}

// translate converts one command. An error is a command BetterGI itself
// rejects; a command BetterGI accepts but the macro cannot express returns
// a step with Unsupported set.
func translate(alias string, args []string) (MacroStep, error) {
	m, ok := methods[alias]
	if !ok {
		return MacroStep{}, fmt.Errorf("unknown combat method %q", alias)
	}
	unsupported := func(reason string) (MacroStep, error) { return MacroStep{Unsupported: reason}, nil }
	switch m {
	case "skill":
		if has(args, "wait") || has(args, "fast") {
			return unsupported("wait and fast wait for or check the skill cooldown, which needs recognition")
		}
		if has(args, "hold") {
			return MacroStep{Op: "hold", Maa: "LongPressKey", Key: "E", VK: 0x45, MS: 1000, Note: "BetterGI KeyType.Hold holds 1000 ms; per-character special handling (AvatarSpecialAction) is not reproduced"}, nil
		}
		return MacroStep{Op: "tap", Maa: "ClickKey", Key: "E", VK: 0x45, Note: "per-character special handling (AvatarSpecialAction) is not reproduced"}, nil
	case "burst":
		return MacroStep{Op: "tap", Maa: "ClickKey", Key: "Q", VK: 0x51, Note: "BetterGI first checks that the burst is ready and retries; this taps once"}, nil
	case "attack":
		ms, err := seconds(args, 0, 0)
		if err != nil {
			return MacroStep{}, err
		}
		// Avatar.Attack clicks, then sleeps 200 ms, while ms >= 0.
		return MacroStep{Op: "click", Maa: "Click", Button: "left", Repeat: ms/200 + 1, IntervalMS: 200}, nil
	case "charge":
		ms, err := seconds(args, 0, 1000)
		if err != nil {
			return MacroStep{}, err
		}
		return MacroStep{Op: "press", Maa: "LongPress", Button: "left", MS: ms}, nil
	case "wait":
		// BetterGI does not check wait's arguments when parsing; it reads
		// the first one when the command runs ("wait(0,5)" waits 0 s).
		if len(args) == 0 {
			return MacroStep{}, fmt.Errorf("wait needs an argument in seconds")
		}
		ms, err := seconds(args, 0, 0)
		if err != nil {
			return MacroStep{}, err
		}
		st := MacroStep{Op: "wait", Maa: "DoNothing", MS: ms}
		if len(args) > 1 {
			st.Note = "BetterGI uses only the first argument"
		}
		return st, nil
	case "ready", "check":
		return unsupported("depends on BetterGI's fight loop and recognition")
	case "walk", "w", "a", "s", "d":
		dir, sec := m, args
		if m == "walk" {
			if len(args) != 2 {
				return MacroStep{}, fmt.Errorf("walk needs a direction and seconds")
			}
			dir, sec = strings.ToLower(args[0]), args[1:]
		} else if len(args) != 1 {
			return MacroStep{}, fmt.Errorf("%s needs one argument in seconds", m)
		}
		ms, err := seconds(sec, 0, 0)
		if err != nil || ms <= 0 {
			return MacroStep{}, fmt.Errorf("%s needs a positive duration", m)
		}
		vk, ok := map[string]int{"w": 0x57, "a": 0x41, "s": 0x53, "d": 0x44}[dir]
		if !ok {
			return unsupported("the direction is not w, a, s or d")
		}
		return MacroStep{Op: "hold", Maa: "LongPressKey", Key: strings.ToUpper(dir), VK: vk, MS: ms}, nil
	case "dash":
		return unsupported("holds the right mouse button (SprintMouse); recipe LongPress has no button choice")
	case "jump":
		return MacroStep{Op: "tap", Maa: "ClickKey", Key: "SPACE", VK: 0x20}, nil
	case "mousedown", "mouseup":
		return unsupported("recipe actions have no mouse button state")
	case "click":
		if len(args) > 0 && strings.ToLower(args[0]) != "left" {
			return unsupported("recipe Click is the primary button only")
		}
		return MacroStep{Op: "click", Maa: "Click", Button: "left", Repeat: 1}, nil
	case "moveby":
		if len(args) != 2 {
			return MacroStep{}, fmt.Errorf("moveby needs x and y")
		}
		return unsupported("turns the camera by a relative mouse move; recipe actions have none")
	case "keydown", "keyup", "keypress":
		if len(args) != 1 {
			return MacroStep{}, fmt.Errorf("%s needs one key", m)
		}
		name, vk, ok := VirtualKey(args[0])
		if !ok {
			return unsupported("the key is not in the importer's virtual-key table")
		}
		if vk <= 6 && vk != 3 {
			return unsupported("the key is a mouse button; Maa key actions send keyboard input")
		}
		op := map[string][2]string{"keydown": {"down", "KeyDown"}, "keyup": {"up", "KeyUp"}, "keypress": {"tap", "ClickKey"}}[m]
		return MacroStep{Op: op[0], Maa: op[1], Key: name, VK: vk}, nil
	case "round":
		// Only a part's first command sets rounds; BetterGI runs any other
		// round(...) as a command that does nothing.
		return MacroStep{Op: "noop", Maa: "DoNothing", Note: "round(...) not at the start of its part does nothing in BetterGI"}, nil
	case "scroll":
		n, err := strconv.Atoi(firstArg(args))
		if len(args) != 1 || err != nil {
			return MacroStep{}, fmt.Errorf("scroll needs an integer number of notches")
		}
		if n == 0 {
			return unsupported("recipe Scroll needs a nonzero amount")
		}
		return MacroStep{Op: "scroll", Maa: "Scroll", DY: n * 120, Note: "one notch = 120 (WHEEL_DELTA)"}, nil
	}
	return unsupported("no translation")
}

func has(args []string, v string) bool {
	for _, a := range args {
		if strings.EqualFold(a, v) {
			return true
		}
	}
	return false
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// seconds reads args[i] as seconds and returns milliseconds, or def when
// the argument is absent.
func seconds(args []string, i, def int) (int, error) {
	if len(args) <= i || args[i] == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(args[i], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 3600 {
		return 0, fmt.Errorf("invalid duration %q", args[i])
	}
	return int(math.Round(v * 1000)), nil
}
