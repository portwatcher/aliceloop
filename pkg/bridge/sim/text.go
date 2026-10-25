package sim

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// textFrame is a rendered frame that also carries the text placed on it,
// with boxes, so simulated OCR returns what lies inside an ROI the way a
// real recognizer would, including positions for screen text navigation.
// The simulated glyphs are only drawn for ASCII; the boxes carry the text.
type textFrame struct {
	*image.RGBA
	items []bridge.TextBlock
}

func newTextFrame(w, h int, bg color.RGBA) *textFrame {
	f := &textFrame{RGBA: image.NewRGBA(image.Rect(0, 0, w, h))}
	draw.Draw(f, f.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	return f
}

// text places a label with its top-left corner at x, y.
func (f *textFrame) text(s string, x, y int, c color.RGBA) bridge.TextBlock {
	w := 7 * len([]rune(s))
	b := bridge.TextBlock{Text: s, Confidence: 1, X: x, Y: y, W: w, H: 13}
	f.items = append(f.items, b)
	d := font.Drawer{Dst: f, Src: image.NewUniform(c), Face: basicfont.Face7x13, Dot: fixed.P(x, y+11)}
	d.DrawString(s)
	return b
}

func (f *textFrame) fill(r image.Rectangle, c color.RGBA) {
	draw.Draw(f, r.Intersect(f.Bounds()), &image.Uniform{c}, image.Point{}, draw.Src)
}

func (f *textFrame) encode() ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, f)
	return b.Bytes(), err
}

// recognizeText returns the text items whose centers lie inside the ROI.
func recognizeText(ctx context.Context, img image.Image, r [4]float64) (string, []bridge.TextBlock, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	f, ok := img.(*textFrame)
	if !ok {
		return "", nil, fmt.Errorf("simulated OCR requires a simulator frame")
	}
	rect, err := bridge.PixelRect(img, r)
	if err != nil {
		return "", nil, err
	}
	var blocks []bridge.TextBlock
	var texts []string
	for _, b := range f.items {
		if image.Pt(b.X+b.W/2, b.Y+b.H/2).In(rect) {
			blocks = append(blocks, b)
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, " "), blocks, nil
}

// lifecycle is the connection state the scenario drivers share.
type lifecycle struct{ connected bool }

func (l *lifecycle) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !l.connected {
		return fmt.Errorf("simulator is disconnected")
	}
	return nil
}
