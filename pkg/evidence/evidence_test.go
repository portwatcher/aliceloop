package evidence

import (
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestRunDirectoryIsExclusiveAndComplete(t *testing.T) {
	root := t.TempDir()
	id := NewRunID(time.Date(2026, 10, 26, 22, 46, 0, 0, time.UTC))
	if !regexp.MustCompile(`^20261026T224600Z-[0-9a-f]{8}$`).MatchString(id) {
		t.Fatalf("run id %s", id)
	}
	r, err := Open(root, "menu_chain", id)
	if err != nil {
		t.Fatal(err)
	}
	r.Record(Event{Kind: "AliceRequire", Node: "Teleport", OK: true, Detail: map[string]string{"page": "来源"}})
	path, err := r.SaveFrame("AliceRequire/Teleport", image.NewRGBA(image.Rect(0, 0, 4, 4)))
	if err != nil || path != "frames/0001-AliceRequire_Teleport.png" {
		t.Fatalf("frame %q %v", path, err)
	}
	if err := r.WriteJSON("task.json", map[string]bool{"success": true}); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(r.Dir, "events.jsonl"))
	if !strings.Contains(string(b), `"kind":"AliceRequire"`) {
		t.Fatalf("events %s", b)
	}
	if _, err := Open(root, "menu_chain", id); err == nil {
		t.Fatal("an existing run directory was reused")
	}
	if _, err := Open(root, "../escape", NewRunID(time.Now())); err == nil {
		t.Fatal("a task name escaped the root")
	}
	if err := r.WriteJSON("../x.json", 1); err == nil {
		t.Fatal("an evidence file escaped the run")
	}
}
