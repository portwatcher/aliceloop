package decider

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
)

// MaxOpenRouterImage bounds the frame OpenRouter's Decisions endpoint is
// sent: it refuses an image over about 300 KB before encoding with 413.
const MaxOpenRouterImage = 280 << 10

// openRouterState is the run's state as OpenRouter's state array: the
// state object as one JSON text part, then the frame as an image_url part
// with a JPEG data URL, halved until it fits MaxOpenRouterImage.
func openRouterState(state map[string]any, frame []byte, includeFrame bool) ([]any, error) {
	text, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	parts := []any{string(text)}
	if !includeFrame || len(frame) == 0 {
		return parts, nil
	}
	data, err := openRouterJPEG(frame)
	if err != nil {
		return nil, err
	}
	return append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)}}), nil
}

func openRouterJPEG(frame []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(frame))
	if err != nil {
		return nil, fmt.Errorf("decision frame: %w", err)
	}
	for {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 80}); err != nil {
			return nil, err
		}
		b := img.Bounds()
		if out.Len() <= MaxOpenRouterImage || b.Dx() <= 256 {
			return out.Bytes(), nil
		}
		img = halve(img)
	}
}

// halve is img at half its size, each pixel the top-left of its 2x2 block:
// enough for a frame that is only shrunk to fit an upload limit.
func halve(img image.Image) image.Image {
	b := img.Bounds()
	src := image.NewRGBA(b)
	draw.Draw(src, b, img, b.Min, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx()/2, b.Dy()/2))
	for y := 0; y < dst.Rect.Dy(); y++ {
		for x := 0; x < dst.Rect.Dx(); x++ {
			dst.Set(x, y, src.At(b.Min.X+2*x, b.Min.Y+2*y))
		}
	}
	return dst
}
