package maaext

import (
	"encoding/json"
	"hash/fnv"
	"image"
	"image/draw"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// missResult reports a miss while keeping the evidence in Maa's own
// recognition detail.
func missResult(detail any) (*maa.CustomRecognitionResult, bool) {
	b, err := json.Marshal(detail)
	if err != nil {
		b = []byte(`{}`)
	}
	return &maa.CustomRecognitionResult{Detail: string(b)}, false
}

type screenDetail struct {
	node.Classification
	Expect []string `json:"expect"`
	Error  string   `json:"error,omitempty"`
}

// screen is AliceScreen. Several AliceScreen nodes in one next list judge
// the same screenshot, so one classification per frame is reused.
func (c *Components) screen(ctx *maa.Context, arg *maa.CustomRecognitionArg) (*maa.CustomRecognitionResult, bool) {
	var p node.ScreenParams
	if err := decode(arg.CustomRecognitionParam, &p); err != nil {
		c.record(node.Screen, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(screenDetail{Error: err.Error()})
	}
	if err := p.Validate(c.Catalog); err != nil {
		c.record(node.Screen, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(screenDetail{Expect: p.Expect, Error: err.Error()})
	}
	got, err := c.classify(ctx, arg.Img)
	detail := screenDetail{Classification: got, Expect: p.Expect}
	hit := false
	if err == nil {
		for _, e := range p.Expect {
			hit = hit || e == got.Screen
		}
	} else {
		detail.Error = err.Error()
	}
	var frame image.Image
	if err == nil && c.screenChanged(got.Screen) {
		frame = arg.Img
	}
	c.record(node.Screen, arg.CurrentTaskName, hit, detail, err, frame)
	if !hit {
		return missResult(detail)
	}
	return hitResult(fullBox(arg.Img), detail)
}

func (c *Components) classify(ctx *maa.Context, img image.Image) (node.Classification, error) {
	key := frameKey(img)
	c.screenMemo.Lock()
	if c.screenMemo.key == key && c.screenMemo.ok {
		got := c.screenMemo.got
		c.screenMemo.Unlock()
		return got, nil
	}
	c.screenMemo.Unlock()
	got, err := c.Catalog.Classify(frameObserver{ctx, img})
	if err != nil {
		return got, err
	}
	c.screenMemo.Lock()
	c.screenMemo.key, c.screenMemo.got, c.screenMemo.ok = key, got, true
	c.screenMemo.Unlock()
	return got, nil
}

// screenChanged reports whether screen differs from the previous
// classification, so the frame of every observed screen transition is kept
// as evidence without saving each repeated judgment of the same screen.
func (c *Components) screenChanged(screen string) bool {
	c.screenMemo.Lock()
	defer c.screenMemo.Unlock()
	changed := !c.screenMemo.seen || c.screenMemo.last != screen
	c.screenMemo.seen, c.screenMemo.last = true, screen
	return changed
}

// frameKey identifies identical pixels; the binding converts every native
// image into a new Go image, so pointer identity cannot be used.
func frameKey(img image.Image) uint64 {
	if img == nil {
		return 0
	}
	rgba, ok := img.(*image.RGBA)
	if !ok {
		rgba = image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	}
	h := fnv.New64a()
	b := rgba.Bounds()
	h.Write([]byte{byte(b.Dx()), byte(b.Dx() >> 8), byte(b.Dy()), byte(b.Dy() >> 8)})
	h.Write(rgba.Pix)
	return h.Sum64()
}

type compareDetail struct {
	Values map[string]string `json:"values"`
	Error  string            `json:"error,omitempty"`
}

// compare is AliceCompare.
func (c *Components) compare(ctx *maa.Context, arg *maa.CustomRecognitionArg) (*maa.CustomRecognitionResult, bool) {
	var p node.CompareParams
	if err := decode(arg.CustomRecognitionParam, &p); err != nil {
		c.record(node.Compare, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(compareDetail{Error: err.Error()})
	}
	readings := []node.Reading{p.Left}
	if p.Right != nil {
		readings = append(readings, *p.Right)
	}
	o, err := node.ObserveAll(readings, frameObserver{ctx, arg.Img})
	hit := false
	if err == nil {
		hit, err = p.Hit(o)
	}
	detail := compareDetail{Values: o.Values}
	if err != nil {
		detail.Error = err.Error()
	}
	c.record(node.Compare, arg.CurrentTaskName, hit, detail, err, nil)
	if !hit {
		return missResult(detail)
	}
	return hitResult(fullBox(arg.Img), detail)
}

type decideDetail struct {
	node.Decision
	Error string `json:"error,omitempty"`
}

// decide is AliceDecide. On a hit it narrows the current node's next list
// to the chosen candidate for this task, so Maa continues there.
func (c *Components) decide(ctx *maa.Context, arg *maa.CustomRecognitionArg) (*maa.CustomRecognitionResult, bool) {
	var p node.DecideParams
	if err := decode(arg.CustomRecognitionParam, &p); err != nil {
		c.record(node.Decide, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(decideDetail{Error: err.Error()})
	}
	state := map[string]any{"node": arg.CurrentTaskName}
	if len(c.Catalog.Screens) > 0 {
		if got, err := c.classify(ctx, arg.Img); err == nil {
			state["screen"] = got.Screen
		}
	}
	d, err := p.Choose(c.context(), frameObserver{ctx, arg.Img}, c.Decider, state)
	if err == nil && d.Chosen != "" {
		err = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: d.Chosen}})
	}
	detail := decideDetail{Decision: d}
	if err != nil {
		detail.Error = err.Error()
	}
	hit := err == nil && d.Chosen != ""
	c.record(node.Decide, arg.CurrentTaskName, hit, detail, err, nil)
	if !hit {
		return missResult(detail)
	}
	return hitResult(fullBox(arg.Img), detail)
}

type absentDetail struct {
	Node  string `json:"node"`
	Boxes int    `json:"boxes,omitempty"`
	Error string `json:"error,omitempty"`
}

// absent is AliceAbsent: a hit when the named node misses on the frame.
func (c *Components) absent(ctx *maa.Context, arg *maa.CustomRecognitionArg) (*maa.CustomRecognitionResult, bool) {
	var p node.AbsentParams
	if err := decode(arg.CustomRecognitionParam, &p); err != nil {
		c.record(node.Absent, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(absentDetail{Error: err.Error()})
	}
	hit, obs, err := p.Hit(frameObserver{ctx, arg.Img})
	detail := absentDetail{Node: p.Node, Boxes: len(obs.Boxes)}
	if err != nil {
		detail.Error = err.Error()
	}
	c.record(node.Absent, arg.CurrentTaskName, hit, detail, err, nil)
	if !hit {
		return missResult(detail)
	}
	return hitResult(fullBox(arg.Img), detail)
}
