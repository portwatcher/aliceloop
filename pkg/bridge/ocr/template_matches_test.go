package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func repeatedIcon() *image.RGBA {
	icon := image.NewRGBA(image.Rect(0, 0, 10, 12))
	draw.Draw(icon, icon.Bounds(), image.NewUniform(color.RGBA{235, 235, 240, 255}), image.Point{}, draw.Src)
	draw.Draw(icon, image.Rect(2, 2, 8, 8), image.NewUniform(color.RGBA{20, 130, 220, 255}), image.Point{}, draw.Src)
	return icon
}

func TestTemplateMatchesKeepsWeakerDistinctOccurrences(t *testing.T) {
	icon := repeatedIcon()
	frame := image.NewRGBA(image.Rect(10, 20, 170, 100))
	draw.Draw(frame, frame.Bounds(), image.NewUniform(color.RGBA{20, 30, 40, 255}), image.Point{}, draw.Src)
	want := []image.Rectangle{image.Rect(20, 30, 30, 42), image.Rect(80, 45, 90, 57), image.Rect(140, 70, 150, 82)}
	for _, box := range want {
		draw.Draw(frame, box, icon, image.Point{}, draw.Src)
	}
	// A slightly weaker occurrence still belongs to the candidate set. Best-
	// score-only matching would make a spatially nearest selection impossible.
	frame.Set(80, 45, color.RGBA{205, 215, 220, 255})
	got, err := MatchTemplatesContext(context.Background(), frame, icon, frame.Bounds(), .94, 4)
	if err != nil || len(got) != len(want) {
		t.Fatalf("matches=%+v err=%v", got, err)
	}
	for _, box := range want {
		found := false
		for _, match := range got {
			found = found || match.Box == box
		}
		if !found {
			t.Fatalf("missing %v in %+v", box, got)
		}
	}
	if _, err := MatchTemplatesContext(context.Background(), frame, icon, frame.Bounds(), .94, 2); err == nil {
		t.Fatal("silently truncated distinct matches")
	}
	got, err = MatchTemplatesContext(context.Background(), frame, icon, image.Rect(60, 20, 110, 80), .94, 4)
	if err != nil || len(got) != 1 || got[0].Box != want[1] {
		t.Fatalf("ROI bounds were not retained: %+v %v", got, err)
	}
}

func TestTemplateMatchesRejectsAbsentAndTransparentTargets(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 50, 50))
	got, err := MatchTemplatesContext(context.Background(), frame, repeatedIcon(), frame.Bounds(), .95, 4)
	if err != nil || len(got) != 0 {
		t.Fatalf("absent target matched: %+v %v", got, err)
	}
	if _, err := MatchTemplatesContext(context.Background(), frame, image.NewRGBA(image.Rect(0, 0, 5, 5)), frame.Bounds(), .95, 4); err == nil {
		t.Fatal("accepted an entirely transparent template")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := MatchTemplatesContext(ctx, frame, repeatedIcon(), frame.Bounds(), .95, 4); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search: %v", err)
	}
}

func TestTemplateMatchSuppressionKeepsSeparateIcons(t *testing.T) {
	matches := []TemplateMatch{
		{.98, image.Rect(10, 10, 30, 30)},
		{.99, image.Rect(11, 10, 31, 30)},
		{.97, image.Rect(50, 10, 70, 30)},
	}
	got, err := suppressMatches(context.Background(), matches, 4)
	if err != nil || len(got) != 2 || got[0].Score != .99 || got[1].Box.Min.X != 50 {
		t.Fatalf("NMS=%+v %v", got, err)
	}
}
