package main

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/record"
)

func TestRecordSummarySaysWhatWentWrong(t *testing.T) {
	if recordSummary(record.Meta{}, "d") != nil {
		t.Fatal("an empty recording summarized")
	}
	lines := recordSummary(record.Meta{Seconds: 10, Frames: 180, VideoSeconds: 9, FPS: 20, CaptureFPS: 12, FramesBehind: 30, FramesCut: 21,
		Stalls: []record.Stall{{T: 2, Seconds: 1.5, Reason: "window is minimized"}}, Unfocused: 4, Encoder: "libx264"}, "d")
	all := strings.Join(lines, "\n")
	for _, want := range []string{"9.0 s of video", "frames repeat", "30 frames repeat an older capture, 21 were cut", "1 stretches (1.5 s)", "4 inputs"} {
		if !strings.Contains(all, want) {
			t.Errorf("summary lacks %q:\n%s", want, all)
		}
	}
	if len(recordSummary(record.Meta{Seconds: 1, Frames: 20, FPS: 20, CaptureFPS: 20}, "d")) != 1 {
		t.Error("a clean recording has more to say")
	}
}
