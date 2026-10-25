package nav_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"golang.org/x/image/draw"
)

// This opt-in test uses saved controller frames and their matching OCR events.
// It scales pixels and observed text boxes offline, never the game window.
// Geometric localization is not evidence that a reward is currently claimable.
func TestCircleSelectorLiveFixtures(t *testing.T) {
	root := os.Getenv("ALICELOOP_CIRCLE_FIXTURE_ROOT")
	if root == "" {
		t.Skip("set ALICELOOP_CIRCLE_FIXTURE_ROOT to saved overnight evidence")
	}
	fixtures := []struct {
		dir, file string
		positive  bool
	}{
		{"stage-b-city-return-live-01", "000005-log.png", true},
		{"stage-b-city-return-live-01", "000007-log.png", true},
		{"stage-b-city-return-live-01", "000009-tick.png", true},
		{"stage-e-after-c-inspect-live-01", "000013-finished.png", true},
		{"stage-a-source-live-01", "000003-tick.png", false},
		{"stage-a-prefix-live-03", "000003-tick.png", false},
		{"hud-live-01", "000003-tick.png", false},
	}
	s := recipe.UISelector{Shape: "circle", Below: "历练点阶段奖励", Above: "长效历练点", Order: "leftmost", ExpectedCount: 4, IndexROI: "claimed"}
	for _, f := range fixtures {
		original, originalBlocks := circleFixture(t, filepath.Join(root, f.dir), f.file)
		for _, width := range []int{960, 1600, 2560} {
			t.Run(fmt.Sprintf("%s/%s/%d", f.dir, f.file, width), func(t *testing.T) {
				scale := float64(width) / float64(original.Bounds().Dx())
				img := image.NewRGBA(image.Rect(0, 0, width, int(float64(original.Bounds().Dy())*scale)))
				draw.CatmullRom.Scale(img, img.Bounds(), original, original.Bounds(), draw.Src, nil)
				blocks := append([]bridge.TextBlock(nil), originalBlocks...)
				for i := range blocks {
					b := &blocks[i]
					b.X, b.Y, b.W, b.H = int(float64(b.X)*scale), int(float64(b.Y)*scale), int(float64(b.W)*scale), int(float64(b.H)*scale)
				}
				circles, err := ocr.ClosedCircles(context.Background(), img)
				if err != nil {
					if f.positive {
						t.Fatal(err)
					}
					t.Logf("negative rejected before selection: %v", err)
					return
				}
				squares, err := ocr.ClosedSquares(context.Background(), img)
				if err != nil {
					t.Fatal(err)
				}
				for index := 0; index < 4; index++ {
					b, err := nav.TextControlRow(blocks, circles, squares, s, fmt.Sprint(index))
					if !f.positive {
						if err == nil {
							t.Fatalf("wrong page selected %+v", b)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					// Expected centers assert saved evidence only; they are never
					// selector configuration or an input source.
					expected := image.Pt(int(float64(677+80*index)*scale), int(628*scale))
					if !expected.In(image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)) {
						t.Fatalf("selected wrong circle: %+v expected %v", b, expected)
					}
					t.Logf("index=%d circles=%d squares=%d selection=%+v", index, len(circles), len(squares), b)
				}
			})
		}
	}
}

func circleFixture(t *testing.T, dir, screenshot string) (image.Image, []bridge.TextBlock) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []bridge.TextBlock
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var event struct {
			Screenshot string `json:"screenshot"`
			State      struct {
				Blocks []bridge.TextBlock `json:"text_blocks"`
			} `json:"state"`
		}
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatal(err)
		}
		if event.Screenshot == screenshot {
			blocks = event.State.Blocks
			break
		}
	}
	if len(blocks) == 0 {
		t.Fatalf("no matching OCR for %s", screenshot)
	}
	file, err := os.Open(filepath.Join(dir, screenshot))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	return img, blocks
}
