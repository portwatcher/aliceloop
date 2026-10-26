package bettergi

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestGameImageConversionFollowsBetterGIFormulas(t *testing.T) {
	if TeyvatOriginX != 32768 || TeyvatOriginY != 24576 || TeyvatScale != 2 {
		t.Fatalf("constants: origin (%d, %d) scale %d", TeyvatOriginX, TeyvatOriginY, TeyvatScale)
	}
	cases := [][4]float64{
		// game x, game y, image x, image y: image = origin − 2 × game.
		{0, 0, 32768, 24576},
		{100, -50, 32568, 24676},
		{-2470.25, -3640.5, 37708.5, 31857},
		{16384, 12288, 0, 0},
	}
	for _, c := range cases {
		px, py := GameToImage(c[0], c[1])
		if !near(px, c[2]) || !near(py, c[3]) {
			t.Errorf("GameToImage(%v, %v) = (%v, %v), want (%v, %v)", c[0], c[1], px, py, c[2], c[3])
		}
		// game = (origin − image_px) / 2 on both axes.
		gx, gy := ImageToGame(c[2], c[3])
		if !near(gx, c[0]) || !near(gy, c[1]) || !near(gx, (32768-c[2])/2) || !near(gy, (24576-c[3])/2) {
			t.Errorf("ImageToGame(%v, %v) = (%v, %v), want (%v, %v)", c[2], c[3], gx, gy, c[0], c[1])
		}
	}
}

func TestTeyvatFrameAgreesWithBetterGIBothWays(t *testing.T) {
	f := TeyvatFrame()
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, g := range [][2]float64{{0, 0}, {1200.5, -800}, {-2470.25, -3640.5}, {9000, 7000}} {
		fx, fy := GameToFrame(g[0], g[1])
		px, py := f.Pixel(fx, fy)
		wx, wy := GameToImage(g[0], g[1])
		if !near(px, wx) || !near(py, wy) {
			t.Errorf("frame pixel of game %v = (%v, %v), BetterGI says (%v, %v)", g, px, py, wx, wy)
		}
		cx, cy := f.Coordinate(wx, wy)
		gx, gy := FrameToGame(cx, cy)
		if !near(gx, g[0]) || !near(gy, g[1]) {
			t.Errorf("game of image (%v, %v) through the frame = (%v, %v), want %v", wx, wy, gx, gy, g)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"0.45.0", FrameSourceVersion, -1, true},
		{"0.66.3", FrameSourceVersion, 1, true},
		{"0.66.3-alpha.1", FrameSourceVersion, 0, true},
		{"0.99.0", FrameSourceVersion, 1, true},
		{"0.54.1-alpha.3", "0.54.1", -1, true},
		{"", FrameSourceVersion, 0, false},
		{"latest", FrameSourceVersion, 0, false},
	}
	for _, c := range cases {
		got, ok := compareVersions(c.a, c.b)
		if got != c.want || ok != c.ok {
			t.Errorf("compareVersions(%q, %q) = %d, %v; want %d, %v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}
