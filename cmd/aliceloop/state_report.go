package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/portwatcher/aliceloop/pkg/rehearse"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// writeStateReport writes the statistics of the decisions' state, the
// readings' hit rates, counts and texts and the fields' values, beside a
// rehearsal or a shadow run (state.md, state.json). It writes nothing and
// returns "" when the recipe declares no state.
func writeStateReport(dir string, decisions []rehearse.Decision) (string, error) {
	rows := make([]state.Row, 0, len(decisions))
	any := false
	for _, d := range decisions {
		rows = append(rows, state.Row{T: d.T, Facts: d.Facts, Readings: d.Readings, Rejected: d.Rejected})
		any = any || d.Facts != nil || len(d.Readings) > 0
	}
	if !any {
		return "", nil
	}
	r := state.Summarize(rows)
	raw, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), raw, 0o644); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "state.md")
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	if err := r.WriteMarkdown(f); err != nil {
		f.Close()
		return "", err
	}
	return path, f.Close()
}
