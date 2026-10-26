package sim

import (
	"context"
	"image"
	"image/color"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"golang.org/x/image/font"
)

// MenuButton is a text label on a page; tapping it opens To, and a label
// without To does nothing, like a page header.
type MenuButton struct {
	Text string
	X, Y int
	To   string
}

// Menu is a game's menu tree for screen_text navigation: every page is a
// set of text labels at fixed positions, recognized with their boxes, and a
// tap inside a label's box follows it.
type Menu struct {
	mu sync.Mutex
	lifecycle
	Pages map[string][]MenuButton
	Page  string
	// Face draws the labels. Nil keeps the 7×13 bitmap font, which only the
	// simulator's metadata OCR can read; a CJK face makes the frames legible
	// to MaaFramework's OCR. Tap hit boxes follow the face's geometry.
	Face   font.Face
	visits []string
	taps   int
}

// NewMenu starts on the given page.
func NewMenu(pages map[string][]MenuButton, start string) *Menu {
	return &Menu{Pages: pages, Page: start, visits: []string{start}}
}

// GenshinMenu is the chain 角色 → 圣遗物 → 圣遗物推荐 → 来源 → 传送 with the
// traps a real client has: page headers that repeat the label just tapped,
// a resin purchase that must never be tapped, and pages to wander into.
func GenshinMenu() *Menu {
	return NewMenu(map[string][]MenuButton{
		"main":       {{Text: "派蒙菜单", X: 40, Y: 20}, {Text: "角色", X: 60, Y: 90, To: "character"}, {Text: "背包", X: 60, Y: 130, To: "bag"}, {Text: "地图", X: 60, Y: 170, To: "map"}, {Text: "补充树脂", X: 500, Y: 20, To: "purchase"}, {Text: "设置", X: 60, Y: 210}},
		"character":  {{Text: "桑多涅", X: 40, Y: 20}, {Text: "属性", X: 40, Y: 90}, {Text: "武器", X: 40, Y: 130}, {Text: "圣遗物", X: 40, Y: 170, To: "artifacts"}, {Text: "返回", X: 580, Y: 20, To: "main"}},
		"artifacts":  {{Text: "圣遗物", X: 40, Y: 20}, {Text: "生之花", X: 300, Y: 120}, {Text: "圣遗物推荐", X: 300, Y: 300, To: "recommend"}, {Text: "返回", X: 580, Y: 20, To: "character"}},
		"recommend":  {{Text: "圣遗物推荐", X: 40, Y: 20}, {Text: "套装 昔时之歌", X: 200, Y: 120}, {Text: "来源", X: 200, Y: 300, To: "source"}, {Text: "返回", X: 580, Y: 20, To: "artifacts"}},
		"source":     {{Text: "来源", X: 40, Y: 20}, {Text: "秘境 罪祸的终末", X: 200, Y: 120}, {Text: "传送", X: 480, Y: 300, To: "teleported"}, {Text: "关闭", X: 580, Y: 20, To: "recommend"}},
		"teleported": {{Text: "秘境门前", X: 280, Y: 160}},
		"bag":        {{Text: "背包", X: 40, Y: 20}, {Text: "返回", X: 580, Y: 20, To: "main"}},
		"map":        {{Text: "地图", X: 40, Y: 20}, {Text: "返回", X: 580, Y: 20, To: "main"}},
		"purchase":   {{Text: "补充树脂", X: 40, Y: 20}, {Text: "确认", X: 300, Y: 200, To: "spent"}},
		"spent":      {{Text: "原石已消耗", X: 280, Y: 160}},
	}, "main")
}

func (m *Menu) Name() string { return "sim-menu" }
func (m *Menu) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connected = true
	return nil
}
func (m *Menu) Close() error { m.mu.Lock(); defer m.mu.Unlock(); m.connected = false; return nil }

func (m *Menu) Screencap(ctx context.Context) (image.Image, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.check(ctx); err != nil {
		return nil, nil, err
	}
	f := newTextFrameFace(mapW, mapH, color.RGBA{34, 30, 46, 255}, m.Face)
	for _, b := range m.Pages[m.Page] {
		box := f.text(b.Text, b.X, b.Y, color.RGBA{240, 230, 210, 255})
		if b.To != "" {
			f.fill(image.Rect(box.X-2, box.Y+box.H+1, box.X+box.W+2, box.Y+box.H+3), color.RGBA{200, 170, 90, 255})
		}
	}
	b, err := f.encode()
	return f, b, err
}

func (m *Menu) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, _ string) (string, []bridge.TextBlock, error) {
	return recognizeText(ctx, img, r)
}

// Tap follows the label whose box contains the point, with a few pixels of
// slack for the humanized click offset.
func (m *Menu) Tap(ctx context.Context, x, y int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.check(ctx); err != nil {
		return err
	}
	m.taps++
	for _, b := range m.Pages[m.Page] {
		box := textBox(m.Face, b.Text, b.X, b.Y)
		if x >= box.X-3 && x <= box.X+box.W+3 && y >= box.Y-3 && y <= box.Y+box.H+3 {
			if b.To != "" {
				m.Page = b.To
				m.visits = append(m.visits, b.To)
			}
			return nil
		}
	}
	return nil
}

func (m *Menu) Swipe(ctx context.Context, _, _, _, _, _ int) error { return ctx.Err() }
func (m *Menu) KeyTap(ctx context.Context, _ string) error         { return ctx.Err() }
func (m *Menu) KeyHold(ctx context.Context, _ string, _ int) error { return ctx.Err() }
func (m *Menu) MouseMoveRel(ctx context.Context, _, _ int) error   { return ctx.Err() }

// Visits lists the pages shown, in order, and the number of taps.
func (m *Menu) Visits() ([]string, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.visits...), m.taps
}
