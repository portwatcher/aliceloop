package main

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/planner"
)

func TestFormatNeedsInputListsEachItem(t *testing.T) {
	out := formatNeedsInput(&planner.CompilationNeedsInputError{
		Reason:    " no screenshots ",
		Missing:   []string{"sprint: Which key sprints?", "team: Who is in the team?"},
		Questions: []clarify.Question{{ID: "sprint"}, {ID: "team"}},
	})
	if !strings.Contains(out, "Compile needs input: no screenshots\nMissing:\n  - sprint: Which key sprints?\n  - team: Who is in the team?\n") || !strings.Contains(out, "--answers") {
		t.Fatalf("unexpected layout:\n%s", out)
	}
	out = formatNeedsInput(&planner.CompilationNeedsInputError{Reason: "routes are not recorded"})
	if strings.Contains(out, "Missing:") || strings.Contains(out, "--answers") || !strings.Contains(out, "compile again") {
		t.Fatalf("unexpected layout without items:\n%s", out)
	}
}
