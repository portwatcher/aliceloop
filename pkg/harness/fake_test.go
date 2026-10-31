package harness

import (
	"context"
	"errors"
	"fmt"
	"image"
	"regexp"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// fakeBackend drives pkg/bridge/sim's menu world without MaaFramework: OCR
// reads the simulator's text metadata, and RunEntry interprets the small
// subset of the pipeline the menu chain uses (first hit of a next list,
// Click on the node's box, AliceRequire clicking its target reading,
// AliceScreen against the catalog). It stands in for Maa only in tests.
type fakeBackend struct {
	menu      *sim.Menu
	connected bool
	recipe    *recipe.Recipe
	reloads   int
	// frames maps captured frames by pixels, so frames decoded from disk
	// after a restart still read like simulator frames.
	frames map[uint64]image.Image
	keys   []string
	// runs overrides RunEntry when set.
	runs func(entry string, run *evidence.Run) (EntryRun, error)
	// connectErr fails every Connect when set; connects counts them.
	connectErr error
	connects   int
	// features answers MatchFeatures when set.
	features func(template, scene image.Image, detector string, count int) ([]nav.FeatureHit, error)
}

func newFake() *fakeBackend {
	return &fakeBackend{menu: sim.GenshinMenu(), frames: map[uint64]image.Image{}}
}

func (f *fakeBackend) Connect(ctx context.Context, title string) (Window, error) {
	f.connects++
	if f.connectErr != nil {
		return Window{}, f.connectErr
	}
	if !strings.Contains("sim", title) {
		return Window{}, fmt.Errorf("no window titled %q", title)
	}
	if err := f.menu.Connect(ctx); err != nil {
		return Window{}, err
	}
	f.connected = true
	return Window{Title: "sim", Width: 640, Height: 360}, nil
}

func (f *fakeBackend) Capture(ctx context.Context) (image.Image, error) {
	if !f.connected {
		return nil, ErrNotConnected
	}
	img, _, err := f.menu.Screencap(ctx)
	if err == nil {
		f.frames[pixelKey(img)] = img
	}
	return img, err
}

func (f *fakeBackend) Click(ctx context.Context, x, y int) error { return f.menu.Tap(ctx, x, y) }
func (f *fakeBackend) Key(_ context.Context, k string) error     { f.keys = append(f.keys, k); return nil }
func (f *fakeBackend) Scroll(context.Context, int, int, int) error {
	f.keys = append(f.keys, "wheel")
	return nil
}
func (f *fakeBackend) KeyHold(_ context.Context, k string, _ int) error {
	f.keys = append(f.keys, "hold "+k)
	return nil
}
func (f *fakeBackend) Drag(_ context.Context, x1, y1, x2, y2, _ int) error {
	f.keys = append(f.keys, fmt.Sprintf("drag %d,%d>%d,%d", x1, y1, x2, y2))
	return nil
}
func (f *fakeBackend) Close() error { return nil }

func (f *fakeBackend) MatchFeatures(_ context.Context, template, scene image.Image, detector string, count int) ([]nav.FeatureHit, error) {
	if f.features == nil {
		return nil, errors.New("the fake backend has no feature matcher")
	}
	return f.features(template, scene, detector, count)
}

func (f *fakeBackend) Reload(_ context.Context, dir string) error {
	l, err := recipe.Load(dir)
	if err != nil {
		return err
	}
	f.recipe, f.reloads = &l.Recipe, f.reloads+1
	return nil
}

func (f *fakeBackend) ocr(ctx context.Context, img image.Image, roi *[4]int, p *recipe.OCRParams) (Recognized, error) {
	r := [4]float64{0, 0, 1, 1}
	if roi != nil {
		r = [4]float64{float64(roi[0]), float64(roi[1]), float64(roi[2]), float64(roi[3])}
	}
	if original := f.frames[pixelKey(img)]; original != nil {
		img = original
	}
	_, blocks, err := f.menu.RecognizeROI(ctx, img, r, "")
	if err != nil {
		return Recognized{}, err
	}
	var out Recognized
	for _, b := range blocks {
		ok := len(p.Expected) == 0
		for _, e := range p.Expected {
			ok = ok || regexp.MustCompile(e).MatchString(b.Text)
		}
		if ok {
			out.Hits = append(out.Hits, Hit{Box: [4]int{b.X, b.Y, b.W, b.H}, Text: b.Text, Score: 1})
		}
	}
	out.Hit = len(out.Hits) > 0
	return out, nil
}

func (f *fakeBackend) Recognize(ctx context.Context, img image.Image, r recipe.Recognition) (Recognized, error) {
	switch r.Type {
	case recipe.OCR:
		return f.ocr(ctx, img, r.ROI, r.OCR)
	case recipe.ColorMatch:
		b := img.Bounds()
		if r.ROI != nil {
			b = image.Rect(r.ROI[0], r.ROI[1], r.ROI[0]+r.ROI[2], r.ROI[1]+r.ROI[3])
		}
		count := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				cr, cg, cb, _ := img.At(x, y).RGBA()
				px := []int{int(cr >> 8), int(cg >> 8), int(cb >> 8)}
				in := true
				for i := range px {
					in = in && px[i] >= r.Color.Lower[0][i] && px[i] <= r.Color.Upper[0][i]
				}
				if in {
					count++
				}
			}
		}
		hit := count >= max(1, r.Color.Count)
		if !hit {
			return Recognized{}, nil
		}
		return Recognized{Hit: true, Hits: []Hit{{Box: [4]int{b.Min.X, b.Min.Y, b.Dx(), b.Dy()}, Count: count}}}, nil
	}
	return Recognized{}, fmt.Errorf("the fake backend has no %s", r.Type)
}

func (f *fakeBackend) node(ctx context.Context, img image.Image, name string) (NodeResult, error) {
	if f.recipe == nil {
		return NodeResult{}, errors.New("no recipe loaded")
	}
	n := index(f.recipe)[name]
	if n == nil {
		return NodeResult{Node: name, Error: "no such node"}, nil
	}
	res := NodeResult{Node: name}
	switch r := n.Recognition; r.Type {
	case recipe.DirectHit:
		box := [4]int{0, 0, img.Bounds().Dx(), img.Bounds().Dy()}
		if r.ROI != nil {
			box = *r.ROI
		}
		res.Hit, res.Hits = true, []Hit{{Box: box}}
	case recipe.OCR:
		got, err := f.ocr(ctx, img, r.ROI, r.OCR)
		if err != nil {
			return res, err
		}
		res.Hit, res.Hits = got.Hit, got.Hits
	case recipe.And:
		res.Hit = true
		for _, c := range r.AllOf {
			sub, err := f.node(ctx, img, c)
			if err != nil {
				return res, err
			}
			res.Hit = res.Hit && sub.Hit
		}
	case node.Screen:
		screen, err := f.Classify(ctx, img)
		if err != nil {
			return res, err
		}
		res.Screen = screen
		for _, e := range r.Screen.Expect {
			res.Hit = res.Hit || e == screen
		}
	default:
		res.Error = "the fake backend has no " + r.Type
	}
	return res, nil
}

func (f *fakeBackend) TestNodes(ctx context.Context, img image.Image, nodes []string) ([]NodeResult, error) {
	var out []NodeResult
	for _, n := range nodes {
		r, err := f.node(ctx, img, n)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (f *fakeBackend) Classify(ctx context.Context, img image.Image) (string, error) {
	if f.recipe == nil {
		return "", errors.New("no recipe loaded")
	}
	var hits []string
	for _, s := range f.recipe.Screens {
		r, err := f.node(ctx, img, s.Signature)
		if err != nil {
			return "", err
		}
		if r.Hit {
			hits = append(hits, s.Name)
		}
	}
	switch len(hits) {
	case 0:
		return node.ScreenUnknown, nil
	case 1:
		return hits[0], nil
	}
	return node.ScreenAmbiguous, nil
}

func center(b [4]int) (int, int) { return b[0] + b[2]/2, b[1] + b[3]/2 }

// RunEntry interprets the menu-chain subset of a pipeline.
func (f *fakeBackend) RunEntry(ctx context.Context, entry string, _ bool, run *evidence.Run) (EntryRun, error) {
	if f.runs != nil {
		return f.runs(entry, run)
	}
	idx := index(f.recipe)
	var out EntryRun
	cur := idx[entry]
	out.Nodes = append(out.Nodes, EntryNode{Name: entry, Hit: true, Action: cur.Action.Type, ActionOK: true})
	last := ""
	for step := 0; step < 40; step++ {
		if len(cur.Next) == 0 {
			out.Success = true
			return out, nil
		}
		img, err := f.Capture(ctx)
		if err != nil {
			return out, err
		}
		var hit *recipe.Node
		var res NodeResult
		for _, ref := range cur.Next {
			if res, err = f.node(ctx, img, ref.Node); err != nil {
				return out, err
			}
			if res.Screen != "" {
				e := evidence.Event{Kind: node.Screen, Node: ref.Node, OK: res.Hit, Detail: map[string]any{"screen": res.Screen}}
				if res.Screen != last {
					e.Frame, _ = run.SaveFrame(res.Screen, img)
					last = res.Screen
				}
				run.Record(e)
			}
			if res.Hit {
				hit = idx[ref.Node]
				break
			}
		}
		if hit == nil {
			run.Record(evidence.Event{Kind: "AliceResolve", Node: "Blocked", Error: "no menu step matched"})
			out.FailedNode, out.FailedKind, out.FailedText = "Blocked", "AliceResolve", "no menu step matched"
			return out, errors.New("task ended with status failed")
		}
		switch hit.Action.Type {
		case recipe.Click:
			x, y := center(res.Hits[0].Box)
			err = f.menu.Tap(ctx, x, y)
		case node.Require:
			target := ""
			for _, rd := range hit.Action.Require.Readings {
				if rd.Name == hit.Action.Require.Click {
					target = rd.Node
				}
			}
			var t NodeResult
			if t, err = f.node(ctx, img, target); err == nil && t.Hit {
				x, y := center(t.Hits[0].Box)
				err = f.menu.Tap(ctx, x, y)
				run.Record(evidence.Event{Kind: node.Require, Node: hit.Name, OK: err == nil})
			}
		}
		if err != nil {
			return out, err
		}
		out.Nodes = append(out.Nodes, EntryNode{Name: hit.Name, Hit: true, Action: hit.Action.Type, ActionOK: true})
		cur = hit
	}
	return out, errors.New("the entry did not end within 40 steps")
}

var _ bridge.OCRRecognizer = (*sim.Menu)(nil)
