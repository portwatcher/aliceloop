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
// The default bitmap font draws only ASCII glyphs, so only the boxes carry
// CJK text; a frame drawn with a real font face can be read by real OCR.
type textFrame struct {
	*image.RGBA
	items []bridge.TextBlock
	face  font.Face
}

func newTextFrame(w, h int, bg color.RGBA) *textFrame {
	return newTextFrameFace(w, h, bg, nil)
}

// newTextFrameFace draws labels with face; nil is the 7×13 bitmap font.
func newTextFrameFace(w, h int, bg color.RGBA, face font.Face) *textFrame {
	if face == nil {
		face = basicfont.Face7x13
	}
	f := &textFrame{RGBA: image.NewRGBA(image.Rect(0, 0, w, h)), face: face}
	draw.Draw(f, f.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	return f
}

// textBox is the box a label occupies with its top-left corner at x, y.
func textBox(face font.Face, s string, x, y int) bridge.TextBlock {
	if face == nil {
		face = basicfont.Face7x13
	}
	w := font.MeasureString(face, s).Ceil()
	return bridge.TextBlock{Text: s, Confidence: 1, X: x, Y: y, W: w, H: face.Metrics().Height.Ceil()}
}

// text places a label with its top-left corner at x, y.
func (f *textFrame) text(s string, x, y int, c color.RGBA) bridge.TextBlock {
	b := textBox(f.face, s, x, y)
	f.items = append(f.items, b)
	d := font.Drawer{Dst: f, Src: image.NewUniform(c), Face: f.face, Dot: fixed.P(x, y+f.face.Metrics().Ascent.Ceil())}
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
