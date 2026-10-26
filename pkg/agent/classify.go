package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// RuleClassifier classifies from evidence without a model. It recognizes
// the failures whose class follows from the node that failed; anything
// else is an attachment problem by default, the cheapest data to re-check.
// A model-backed classifier can wrap it and override only that default.
type RuleClassifier struct{}

func (RuleClassifier) Classify(_ context.Context, r RunReport) (Failure, error) {
	f := Failure{Node: r.FailedNode, Summary: firstNonEmpty(r.FailedText, r.Error), Files: []string{"events.jsonl", "task.json", "maa/maafw.log"}}
	text := strings.ToLower(r.FailedText + " " + r.Error)
	switch {
	case strings.Contains(text, strings.ToLower(node.ErrNotImplemented.Error())),
		strings.Contains(text, "unknown recognition type"), strings.Contains(text, "unknown action type"),
		strings.Contains(text, "not supported by"):
		// The binary cannot express what the data asks for.
		f.Class = EngineGap
	case r.FailedKind == node.Decide && strings.Contains(text, "no decider"):
		// Two candidates are eligible and nothing says which the owner wants.
		f.Class = TaskBookFact
	default:
		// Screens, labels, templates, readings, routes and bindings are data.
		f.Class = Attachment
	}
	return f, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// LastFailure returns the last failing AliceLoop node event of a run
// directory (Maa's own maa.* events are skipped: a recognition miss is
// routine). Runners use it to fill RunReport.
func LastFailure(dir string) (evidence.Event, bool) {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return evidence.Event{}, false
	}
	defer f.Close()
	var last evidence.Event
	found := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e evidence.Event
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.OK || strings.HasPrefix(e.Kind, "maa.") || e.Error == "" {
			continue
		}
		last, found = e, true
	}
	return last, found
}
