package nav_test

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"golang.org/x/image/draw"
)

// Geometry on saved controller pixels only. The successful bounds do not prove
// eligibility or a successful claim; numeric/page preconditions stay separate.
func TestRightmostCircleSavedFixtures(t *testing.T) {
	root := os.Getenv("ALICELOOP_CIRCLE_FIXTURE_ROOT")
	if root == "" {
		t.Skip("set ALICELOOP_CIRCLE_FIXTURE_ROOT to saved evidence")
	}
	fixtures := []struct {
		dir, file string
		centerX   int // A saved-frame assertion, never selector configuration.
	}{
		{"stage-e-after-c-inspect-live-01", "000013-finished.png", 1291},
		{"stage-e-claim-live-01", "000015-numeric_delta.png", 1297},
		{"stage-e-eligibility-live-01", "000011-log.png", 0},
		{"stage-b-text-nav-live-01", "000038-finished.png", 0},
	}
	s := recipe.UISelector{Shape: "circle", Below: "历练点阶段奖励", Above: "长效历练点", Order: "rightmost", Group: "aligned_peers", ExpectedCount: 5}
	for _, f := range fixtures {
		original, originalBlocks := circleFixture(t, filepath.Join(root, f.dir), f.file)
		for _, width := range []int{1200, 1600, 2000} {
			t.Run(fmt.Sprintf("%s/%d", f.dir, width), func(t *testing.T) {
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
					if f.centerX > 0 {
						t.Fatal(err)
					}
					t.Logf("negative detection refused: %v", err)
					return
				}
				squares, err := ocr.ClosedSquares(context.Background(), img)
				if err != nil {
					t.Fatal(err)
				}
				b, err := nav.TextRightmostControl(blocks, circles, squares, s)
				// At this saved scale, the selected row's surrounding frame
				// becomes a square candidate and contains the gift circle.
				// Preserve card exclusion: this known availability limit must
				// remain a refusal, not be reported as successful localization.
				cardAmbiguity := f.dir == "stage-e-claim-live-01" && width == 1200
				if f.centerX == 0 || cardAmbiguity {
					if err == nil {
						t.Fatalf("wrong/missing endpoint selected: %+v", b)
					}
					t.Logf("selection refused (known card ambiguity=%v): %v", cardAmbiguity, err)
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				expected := image.Pt(int(float64(f.centerX)*scale), int(628*scale))
				if !expected.In(image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)) {
					t.Fatalf("wrong endpoint %+v, expected %v", b, expected)
				}
				t.Logf("circles=%d cards=%d selected=%+v", len(circles), len(squares), b)
			})
		}
	}
}
