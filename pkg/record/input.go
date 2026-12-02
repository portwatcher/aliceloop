package record

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"
)

// Input is one thing the player did, as the operating system reported it:
// a key or mouse button going down or up, a wheel turn, or the mouse
// moving by a relative amount (the camera's turn in a game that hides the
// cursor).
type Input struct {
	At time.Time
	// Key names a key or a mouse button as recipes do ("W", "SPACE",
	// "SHIFT", "LMB"); empty for a move or a wheel. Code is the physical
	// key when two share a name ("LSHIFT", "RSHIFT"); empty means Key.
	Key, Code string
	Down      bool
	DX, DY    int
	Wheel     int
}

func (in Input) code() string {
	if in.Code != "" {
		return in.Code
	}
	return in.Key
}

// Event is one line of inputs.jsonl, on the recording's clock: T is
// seconds since the first frame was captured.
type Event struct {
	T     float64 `json:"t"`
	Key   string  `json:"key,omitempty"`
	Down  *bool   `json:"down,omitempty"`
	Move  *[2]int `json:"move,omitempty"` // relative mouse movement summed over MoveWindow
	Wheel int     `json:"wheel,omitempty"`
	Focus *bool   `json:"focus,omitempty"` // the game window gained (true) or lost the foreground
	// Synth marks a key event the recorder wrote rather than saw happen:
	// "start" a key already down when the recording began, "focus" a key
	// down when the window gained the foreground or released when it lost
	// it, "end" a key still down when the recording ended.
	Synth string `json:"synth,omitempty"`
}

// Synthesized key events (Event.Synth).
const (
	SynthStart = "start"
	SynthFocus = "focus"
	SynthEnd   = "end"
)

// MoveWindow is how long mouse movement is summed into one event: a mouse
// reports up to a thousand moves a second.
const MoveWindow = 10 * time.Millisecond

// inputLog writes events: a key held down is written once (not its
// repeats), and mouse movement is summed over MoveWindow, the sum written
// at the time of its first move, before any key that follows it. Keys are
// held per physical key: with both Shifts down, the first release writes
// nothing and the second writes SHIFT up, so the log never says a name is
// up while one of its keys is still held.
type inputLog struct {
	w         *bufio.Writer
	start     time.Time
	held      map[string]string // physical key → its name
	names     map[string]int    // name → physical keys holding it
	moveAt    time.Time         // the first move of the sum being kept
	dx, dy    int
	n         int
	unmatched int // releases of a key never seen down
}

func newInputLog(w io.Writer, start time.Time) *inputLog {
	return &inputLog{w: bufio.NewWriter(w), start: start, held: map[string]string{}, names: map[string]int{}}
}

func (l *inputLog) t(at time.Time) float64 {
	return float64(at.Sub(l.start).Microseconds()) / 1e6
}

func (l *inputLog) write(e Event) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	l.n++
	_, err = l.w.Write(append(b, '\n'))
	return err
}

func (l *inputLog) flushMove() error {
	if l.moveAt.IsZero() {
		return nil
	}
	m := [2]int{l.dx, l.dy}
	at := l.moveAt
	l.moveAt, l.dx, l.dy = time.Time{}, 0, 0
	if m == [2]int{} {
		return nil
	}
	return l.write(Event{T: l.t(at), Move: &m})
}

func (l *inputLog) add(in Input) error {
	if in.Key == "" && in.Wheel == 0 {
		if !l.moveAt.IsZero() && in.At.Sub(l.moveAt) >= MoveWindow {
			if err := l.flushMove(); err != nil {
				return err
			}
		}
		if l.moveAt.IsZero() {
			l.moveAt = in.At
		}
		l.dx += in.DX
		l.dy += in.DY
		return nil
	}
	if err := l.flushMove(); err != nil {
		return err
	}
	if in.Wheel != 0 {
		return l.write(Event{T: l.t(in.At), Wheel: in.Wheel})
	}
	return l.key(in, "")
}

// key writes a key's change of its name's state: down when the first of
// its physical keys goes down, up when the last comes up.
func (l *inputLog) key(in Input, synth string) error {
	code := in.code()
	_, down := l.held[code]
	if down == in.Down {
		if !in.Down {
			l.unmatched++ // a release never seen pressed (pressed before a focus gain the snapshot missed)
		}
		return nil // a key's auto-repeat
	}
	if in.Down {
		l.held[code] = in.Key
		l.names[in.Key]++
		if l.names[in.Key] > 1 {
			return nil
		}
	} else {
		name := l.held[code]
		delete(l.held, code)
		if l.names[name]--; l.names[name] > 0 {
			return nil
		}
		delete(l.names, name)
		in.Key = name
	}
	d := in.Down
	return l.write(Event{T: l.t(in.At), Key: in.Key, Down: &d, Synth: synth})
}

func (l *inputLog) focus(at time.Time, on bool) error {
	if err := l.flushMove(); err != nil {
		return err
	}
	return l.write(Event{T: l.t(at), Focus: &on})
}

// releaseAll writes every held key as released at at, marked synth.
func (l *inputLog) releaseAll(at time.Time, synth string) error {
	if err := l.flushMove(); err != nil {
		return err
	}
	codes := make([]string, 0, len(l.held))
	for c := range l.held {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	for _, c := range codes {
		if err := l.key(Input{At: at, Key: l.held[c], Code: c}, synth); err != nil {
			return err
		}
	}
	return nil
}

// close writes the keys still held as released at at, so the log ends
// with nothing down, and flushes.
func (l *inputLog) close(at time.Time) error {
	if err := l.releaseAll(at, SynthEnd); err != nil {
		return err
	}
	return l.w.Flush()
}

// Raw input (WM_INPUT) as GetRawInputData returns it on 64-bit Windows:
// a 24-byte RAWINPUTHEADER, then a RAWMOUSE or a RAWKEYBOARD.
const (
	rawHeader   = 24
	rimTypeKbd  = 1
	rimTypeMse  = 0
	riKeyBreak  = 0x01
	riKeyE0     = 0x02
	mouseMoveAb = 0x01 // MOUSE_MOVE_ABSOLUTE: a tablet or a remote session
	riMouseWhl  = 0x0400
)

// mouseButtons are RAWMOUSE's button flags: down, up, name.
var mouseButtons = []struct {
	down, up uint16
	name     string
}{{0x0001, 0x0002, "LMB"}, {0x0004, 0x0008, "RMB"}, {0x0010, 0x0020, "MMB"}, {0x0040, 0x0080, "X1"}, {0x0100, 0x0200, "X2"}}

// parseRaw reads one RAWINPUT; absolute reports whether a mouse report
// was absolute (its movement is not a camera turn and is dropped).
func parseRaw(b []byte, at time.Time) (ins []Input, absolute bool, err error) {
	if len(b) < rawHeader {
		return nil, false, fmt.Errorf("raw input: %d bytes", len(b))
	}
	le := binary.LittleEndian
	switch le.Uint32(b[0:4]) {
	case rimTypeKbd:
		if len(b) < rawHeader+16 {
			return nil, false, fmt.Errorf("raw keyboard: %d bytes", len(b))
		}
		k := b[rawHeader:]
		makeCode, flags, vk := le.Uint16(k[0:2]), le.Uint16(k[2:4]), le.Uint16(k[6:8])
		if vk == 0 || vk == 0xFF { // part of an escape sequence, no key
			return nil, false, nil
		}
		return []Input{{At: at, Key: KeyName(vk), Code: physicalKey(vk, makeCode, flags&riKeyE0 != 0), Down: flags&riKeyBreak == 0}}, false, nil
	case rimTypeMse:
		if len(b) < rawHeader+24 {
			return nil, false, fmt.Errorf("raw mouse: %d bytes", len(b))
		}
		m := b[rawHeader:]
		flags, buttons, data := le.Uint16(m[0:2]), le.Uint16(m[4:6]), int16(le.Uint16(m[6:8]))
		dx, dy := int32(le.Uint32(m[12:16])), int32(le.Uint32(m[16:20]))
		if flags&mouseMoveAb != 0 {
			absolute = true
		} else if dx != 0 || dy != 0 {
			ins = append(ins, Input{At: at, DX: int(dx), DY: int(dy)})
		}
		for _, mb := range mouseButtons {
			if buttons&mb.down != 0 {
				ins = append(ins, Input{At: at, Key: mb.name, Down: true})
			}
			if buttons&mb.up != 0 {
				ins = append(ins, Input{At: at, Key: mb.name, Down: false})
			}
		}
		if buttons&riMouseWhl != 0 && data != 0 {
			ins = append(ins, Input{At: at, Wheel: int(data)})
		}
		return ins, absolute, nil
	}
	return nil, false, nil // another device (a gamepad): not recorded
}

// KeyName names a virtual-key code the way recipes name keys (KeyCode in
// pkg/bridge/win32): letters, digits, SPACE, SHIFT, F1... Others are
// "VK_" and the code in hexadecimal.
func KeyName(vk uint16) string {
	switch {
	case vk >= 'A' && vk <= 'Z', vk >= '0' && vk <= '9':
		return string(rune(vk))
	case vk >= 0x70 && vk <= 0x87:
		return fmt.Sprintf("F%d", vk-0x6F)
	case vk >= 0x60 && vk <= 0x69:
		return fmt.Sprintf("NUMPAD%d", vk-0x60)
	}
	if n, ok := keyNames[vk]; ok {
		return n
	}
	return fmt.Sprintf("VK_0x%02X", vk)
}

// physicalKey tells apart the keys that share a name: the left and right
// Shift (make codes 2A and 36), Ctrl and Alt (the right ones E0). Raw
// input reports them by the generic virtual key; the side-specific ones
// (as GetAsyncKeyState reads them) map the same way. Others are their name.
func physicalKey(vk, makeCode uint16, e0 bool) string {
	switch vk {
	case 0x10:
		if makeCode == 0x36 {
			return "RSHIFT"
		}
		return "LSHIFT"
	case 0x11, 0x12:
		side := "L"
		if e0 {
			side = "R"
		}
		return side + KeyName(vk)
	case 0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5:
		return [...]string{"LSHIFT", "RSHIFT", "LCTRL", "RCTRL", "LALT", "RALT"}[vk-0xA0]
	}
	return ""
}

var keyNames = map[uint16]string{0x08: "BACKSPACE", 0x09: "TAB", 0x0D: "ENTER", 0x10: "SHIFT", 0x11: "CTRL", 0x12: "ALT",
	0x13: "PAUSE", 0x14: "CAPSLOCK", 0x1B: "ESC", 0x20: "SPACE", 0x21: "PAGEUP", 0x22: "PAGEDOWN", 0x23: "END", 0x24: "HOME",
	0x25: "LEFT", 0x26: "UP", 0x27: "RIGHT", 0x28: "DOWN", 0x2C: "PRINTSCREEN", 0x2D: "INSERT", 0x2E: "DELETE",
	0x5B: "LWIN", 0x5C: "RWIN", 0x5D: "MENU", 0x6A: "MULTIPLY", 0x6B: "ADD", 0x6D: "SUBTRACT", 0x6E: "DECIMAL", 0x6F: "DIVIDE",
	0x90: "NUMLOCK", 0x91: "SCROLLLOCK", 0xA0: "SHIFT", 0xA1: "SHIFT", 0xA2: "CTRL", 0xA3: "CTRL", 0xA4: "ALT", 0xA5: "ALT",
	0xBA: ";", 0xBB: "=", 0xBC: ",", 0xBD: "-", 0xBE: ".", 0xBF: "/", 0xC0: "`", 0xDB: "[", 0xDC: "\\", 0xDD: "]", 0xDE: "'"}
