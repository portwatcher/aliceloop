package nav_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"golang.org/x/image/draw"
)

func TestTextAdjacentControlRejectsAmbiguity(t *testing.T) {
	s := recipe.UISelector{AnchorPattern: `^[×x]?\s*4$`, Below: "Combinations", Above: "Attributes", Order: "topmost", Adjacent: "left", Shape: "square"}
	blocks := []bridge.TextBlock{{Text: "Combinations", Confidence: 1, X: 100, Y: 10, W: 100, H: 20}, {Text: "Attributes", Confidence: 1, X: 100, Y: 300, W: 100, H: 20}, {Text: "×4", Confidence: 1, X: 160, Y: 90, W: 30, H: 20}, {Text: "×4", Confidence: 1, X: 160, Y: 190, W: 30, H: 20}}
	boxes := []image.Rectangle{image.Rect(100, 70, 150, 120), image.Rect(100, 170, 150, 220)}
	selected, err := nav.TextAdjacentControl(blocks, boxes, s)
	if err != nil || selected.Y != 70 {
		t.Fatalf("selection=%+v, %v", selected, err)
	}
	right := s
	right.Order, right.Adjacent = "bottommost", "right"
	if b, err := nav.TextAdjacentControl(blocks, []image.Rectangle{image.Rect(200, 170, 250, 220)}, right); err != nil || b.X != 200 || b.Y != 170 {
		t.Fatalf("right/bottom selection=%+v, %v", b, err)
	}
	for _, mode := range []string{"no box", "no anchor", "two plus two", "same row tie", "two adjacent", "wrong page"} {
		t.Run(mode, func(t *testing.T) {
			bs := append([]bridge.TextBlock(nil), blocks...)
			cs := append([]image.Rectangle(nil), boxes...)
			switch mode {
			case "no box":
				cs = nil
			case "no anchor":
				bs = bs[:2]
			case "two plus two":
				bs[2].Text = "×2"
				bs[3].Text = "×2"
			case "same row tie":
				bs = append(bs, bridge.TextBlock{Text: "4", Confidence: 1, X: 300, Y: 90, W: 20, H: 20})
			case "two adjacent":
				cs = append(cs, image.Rect(90, 65, 140, 115))
			case "wrong page":
				bs[0].Text = "Inventory"
			}
			if b, err := nav.TextAdjacentControl(bs, cs, s); err == nil {
				t.Fatalf("unsafe selection %+v", b)
			}
		})
	}
}

// This opt-in fixture test reads previously captured controller evidence only.
// No device, native OCR or network is used, and real player images stay local.
func TestTextAdjacentControlLiveFixture(t *testing.T) {
	dir := os.Getenv("ALICELOOP_CONTROL_FIXTURE_DIR")
	if dir == "" {
		t.Skip("set ALICELOOP_CONTROL_FIXTURE_DIR to captured evidence")
	}
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var fixture struct {
		Screenshot string `json:"screenshot"`
		State      struct {
			Blocks []bridge.TextBlock `json:"text_blocks"`
		} `json:"state"`
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 65536), 4<<20)
	for scan.Scan() {
		if err := json.Unmarshal(scan.Bytes(), &fixture); err != nil {
			t.Fatal(err)
		}
		if fixture.Screenshot != "" && len(fixture.State.Blocks) > 0 {
			break
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if fixture.Screenshot == "" {
		t.Fatal("missing captured screenshot")
	}
	p, err := os.Open(filepath.Join(dir, fixture.Screenshot))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	original, err := png.Decode(p)
	if err != nil {
		t.Fatal(err)
	}
	s := recipe.UISelector{AnchorPattern: `^[×x]?\s*4$`, Below: "推荐套装搭配", Above: "主要属性", Order: "topmost", Adjacent: "left", Shape: "square"}
	for _, width := range []int{960, 1600, 2560} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			scale := float64(width) / float64(original.Bounds().Dx())
			height := int(float64(original.Bounds().Dy()) * scale)
			img := image.NewRGBA(image.Rect(0, 0, width, height))
			draw.CatmullRom.Scale(img, img.Bounds(), original, original.Bounds(), draw.Src, nil)
			blocks := append([]bridge.TextBlock(nil), fixture.State.Blocks...)
			for i := range blocks {
				b := &blocks[i]
				b.X = int(float64(b.X) * scale)
				b.Y = int(float64(b.Y) * scale)
				b.W = int(float64(b.W) * scale)
				b.H = int(float64(b.H) * scale)
			}
			boxes, err := ocr.ClosedSquares(context.Background(), img)
			if err != nil {
				t.Fatal(err)
			}
			selected, err := nav.TextAdjacentControl(blocks, boxes, s)
			t.Logf("width=%d closed_controls=%d selection=%+v", width, len(boxes), selected)
			if err != nil {
				t.Fatal(err)
			}
			// The expected card center is an assertion on this saved image, never
			// an input coordinate or selector configuration.
			if !image.Pt(int(774*scale), int(110*scale)).In(image.Rect(selected.X, selected.Y, selected.X+selected.W, selected.Y+selected.H)) {
				t.Fatalf("selected wrong control: %+v", selected)
			}
			for _, bad := range []string{"wrong page", "two plus two", "no border"} {
				bs := append([]bridge.TextBlock(nil), blocks...)
				cs := boxes
				if bad == "wrong page" {
					for i := range bs {
						if bs[i].Text == "推荐套装搭配" {
							bs[i].Text = "Other page"
						}
					}
				}
				if bad == "two plus two" {
					for i := range bs {
						if bs[i].Text == "4" || bs[i].Text == "×4" {
							bs[i].Text = "×2"
						}
					}
				}
				if bad == "no border" {
					cs = nil
				}
				if _, err := nav.TextAdjacentControl(bs, cs, s); err == nil {
					t.Fatalf("accepted %s", bad)
				}
			}
		})
	}
	for _, negative := range strings.Split(os.Getenv("ALICELOOP_CONTROL_NEGATIVE_DIRS"), ";") {
		if negative == "" {
			continue
		}
		t.Run(filepath.Base(negative), func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(negative, "events.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			checked := 0
			for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
				var event struct {
					Kind       string `json:"kind"`
					Screenshot string `json:"screenshot"`
					State      struct {
						Blocks []bridge.TextBlock `json:"text_blocks"`
					} `json:"state"`
				}
				if err := json.Unmarshal(line, &event); err != nil {
					t.Fatal(err)
				}
				if event.Kind != "tick" || event.Screenshot == "" || len(event.State.Blocks) == 0 {
					continue
				}
				file, err := os.Open(filepath.Join(negative, event.Screenshot))
				if err != nil {
					t.Fatal(err)
				}
				img, err := png.Decode(file)
				file.Close()
				if err != nil {
					t.Fatal(err)
				}
				boxes, err := ocr.ClosedSquares(context.Background(), img)
				if err != nil {
					t.Fatal(err)
				}
				if selected, err := nav.TextAdjacentControl(event.State.Blocks, boxes, s); err == nil {
					t.Fatalf("wrong menu selected %+v", selected)
				}
				t.Logf("rejected saved wrong page %s", event.Screenshot)
				checked++
			}
			if checked == 0 {
				t.Fatal("no captured negative page")
			}
		})
	}
}
