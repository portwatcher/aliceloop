package harness

import (
	"context"
	"image"
	"strings"
	"testing"
)

// An upload becomes a stored, non-live image the model is told about and
// can read with the observe tools.
func TestUploadIsAStoredImage(t *testing.T) {
	f := newFixture(t, []ScriptStep{{Calls: []ScriptCall{{"ocr", OCRArgs{Image: "img-0001", Expected: []string{}}}}}, {Text: "done"}})
	var events []Event
	b := f.open(DefaultCaps(), 50, "", "responses")
	b.observe = func(e Event) { events = append(events, e) }
	if err := b.Upload(image.NewRGBA(image.Rect(0, 0, 32, 18)), "my shot.png"); err != nil {
		t.Fatal(err)
	}
	if err := b.Upload(image.NewRGBA(image.Rect(0, 0, 0, 0)), "empty"); err == nil {
		t.Fatal("an empty upload was accepted")
	}
	if _, err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(events) < 3 || events[0].Kind != EventImage || events[0].Image.ID != "img-0001" || events[0].Image.Live || events[0].Image.Source != "upload:my_shot.png" {
		t.Fatalf("first event %+v", events[0])
	}
	if !strings.Contains(string(f.server.LastBody()), "img-0001 32x18 (my_shot.png)") {
		t.Fatal("the model was not told about the upload")
	}
	// The fake OCR reads only simulator frames: the upload reached the backend.
	if c := events[2].Call; c == nil || c.Name != "ocr" || c.Refused || !strings.Contains(c.Summary, "simulator frame") {
		t.Fatalf("ocr on the upload: %+v", *c)
	}
}

// The observer sees every round before its calls and every call after it
// ran, in order; Inspect reads the verified state back from disk.
func TestObserverAndInspect(t *testing.T) {
	f := newFixture(t, MenuChainScript())
	var events []Event
	b := f.open(DefaultCaps(), 50, "", "responses")
	b.observe = func(e Event) { events = append(events, e) }
	status, err := b.Run(context.Background())
	if err != nil || status != StatusVerified {
		t.Fatalf("status %s (%v)", status, err)
	}
	last := events[len(events)-1]
	if last.Kind != EventEnd || last.Status != StatusVerified || last.Caps.BudgetUSD != 50 || last.Counters.ToolCalls == 0 {
		t.Fatalf("last event %+v", last)
	}
	seq, rounds := 0, 0
	for _, e := range events[:len(events)-1] {
		switch e.Kind {
		case EventRound:
			rounds++
			for _, c := range e.Round.Calls {
				if c.Executed {
					t.Fatalf("round %d reported a call already run", e.Round.N)
				}
			}
		case EventCall:
			if !e.Call.Executed || e.Call.Seq != seq+1 {
				t.Fatalf("call %+v after #%d", e.Call, seq)
			}
			seq = e.Call.Seq
		default:
			t.Fatalf("unexpected event %s", e.Kind)
		}
	}
	if rounds != len(b.S.Rounds) || seq != b.S.Counters.ToolCalls {
		t.Fatalf("%d rounds, %d calls; session %d, %d", rounds, seq, len(b.S.Rounds), b.S.Counters.ToolCalls)
	}
	in, err := Inspect(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !in.Report.Verified || in.Recipe == nil || len(in.Entries) != 1 || !in.Entries[0].OK || len(in.Screens) == 0 || len(in.Nodes) == 0 {
		t.Fatalf("inspection %+v", in)
	}
	for _, it := range append(in.Screens, in.Nodes...) {
		if !it.OK || it.Evidence == "" {
			t.Fatalf("item %+v", it)
		}
	}
}
