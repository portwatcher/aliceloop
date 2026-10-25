package recipe

import (
	"strings"
	"testing"
)

func TestTerminalReflexSchemaContract(t *testing.T) {
	base := `version: "1.0"
name: terminal
target: {driver: sim}
perception: {rois: {status: {rect: [0,0,1,1], type: ocr_text}}}
goal: {roi: status, equals: done}
choices:
  - id: stop
    description: observed cleanup
    reflex: true
    stop_after: true
    stop_timeout_ms: 1000
    when: {roi: status, equals: unsafe}
    steps: [{action: key_tap, key: ESC}]
`
	if _, err := Parse([]byte(base)); err != nil {
		t.Fatal(err)
	}
	withoutGoal := strings.Replace(base, "goal: {roi: status, equals: done}\n", "", 1)
	if _, err := Parse([]byte(withoutGoal)); err != nil {
		t.Fatalf("guarded stop-only recipe rejected: %v", err)
	}
	ordinary := strings.ReplaceAll(withoutGoal, "    stop_after: true\n    stop_timeout_ms: 1000\n", "")
	if _, err := Parse([]byte(ordinary)); err == nil {
		t.Fatal("ordinary reflex recipe without any endpoint was accepted")
	}
	for _, change := range [][2]string{
		{"reflex: true", "reflex: false"},
		{"stop_after: true", "stop_after: true\n    complete: true"},
		{"stop_timeout_ms: 1000", "stop_timeout_ms: 0"},
		{"stop_timeout_ms: 1000", "stop_timeout_ms: 30001"},
		{"stop_timeout_ms: 1000", "stop_timeout_ms: -1"},
		{"stop_after: true", "stop_after: false"},
		{"goal: {roi: status, equals: done}", "tasks: [stop]"},
	} {
		if _, err := Parse([]byte(strings.Replace(base, change[0], change[1], 1))); err == nil {
			t.Fatalf("accepted invalid terminal reflex: %v", change)
		}
	}
}
