package recipe

import (
	"encoding/json"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// MaaPipeline converts a validated recipe to Maa pipeline v2 JSON: one
// object per node with recognition/action {type, param}. Custom node
// parameters become custom_recognition_param / custom_action_param,
// recipe-level avoid labels are merged into every AliceRequire, and a
// state that declares progress adds the engine's stall candidate
// (StallNode).
func (b Recipe) MaaPipeline() ([]byte, error) {
	if err := b.Validate(); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(b.Nodes)+1)
	for _, n := range b.withStall() {
		obj := map[string]any{"recognition": b.recognition(n.Recognition), "action": b.action(n.Action)}
		if len(n.Next) > 0 {
			obj["next"] = refs(n.Next)
		}
		if len(n.OnError) > 0 {
			obj["on_error"] = refs(n.OnError)
		}
		for key, v := range map[string]*int{"timeout": n.TimeoutMS, "rate_limit": n.RateLimitMS, "pre_delay": n.PreDelayMS, "post_delay": n.PostDelayMS, "max_hit": n.MaxHit} {
			if v != nil {
				obj[key] = *v
			}
		}
		if n.Inverse {
			obj["inverse"] = true
		}
		if len(n.Anchor) > 0 {
			obj["anchor"] = n.Anchor
		}
		out[n.Name] = obj
	}
	return json.MarshalIndent(out, "", "  ")
}

func refs(rs []Ref) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		prefix := ""
		if r.JumpBack {
			prefix += "[JumpBack]"
		}
		if r.Anchor {
			prefix += "[Anchor]"
		}
		out[i] = prefix + r.Node
	}
	return out
}

func (b Recipe) recognition(r Recognition) map[string]any {
	param := map[string]any{}
	if r.ROI != nil {
		param["roi"] = r.ROI[:]
	}
	typ := r.Type
	switch r.Type {
	case OCR:
		o := r.OCR
		set(param, "expected", o.Expected, len(o.Expected) > 0)
		set(param, "threshold", o.Threshold, o.Threshold != 0)
		set(param, "replace", o.Replace, len(o.Replace) > 0)
		set(param, "order_by", o.OrderBy, o.OrderBy != "")
		set(param, "index", o.Index, o.Index != 0)
		set(param, "only_rec", true, o.OnlyRec)
		set(param, "color_filter", o.ColorFilter, o.ColorFilter != "")
	case TemplateMatch, FeatureMatch:
		im := r.Image
		param["template"] = im.Templates
		set(param, "threshold", im.Threshold, len(im.Threshold) > 0)
		set(param, "method", im.Method, im.Method != 0)
		set(param, "green_mask", true, im.GreenMask)
		set(param, "count", im.Count, im.Count != 0)
		set(param, "detector", im.Detector, im.Detector != "")
		set(param, "ratio", im.Ratio, im.Ratio != 0)
		set(param, "order_by", im.OrderBy, im.OrderBy != "")
		set(param, "index", im.Index, im.Index != 0)
	case ColorMatch:
		c := r.Color
		param["lower"], param["upper"] = c.Lower, c.Upper
		set(param, "method", c.Method, c.Method != 0)
		set(param, "count", c.Count, c.Count != 0)
		set(param, "connected", true, c.Connected)
	case NeuralNetworkClassify:
		c := r.Classify
		labels, _ := c.labels()
		expected, _ := c.indices()
		// Maa resolves the model under model/classify of its resources.
		param["model"] = c.Model + ".onnx"
		param["labels"] = labels
		param["expected"] = expected
	case And:
		param["all_of"] = r.AllOf
	case Or:
		param["any_of"] = r.AnyOf
	case node.State:
		typ = "Custom"
		param["custom_recognition"] = r.Type
		param["custom_recognition_param"] = r.State
	case node.Screen, node.Compare, node.Decide, node.Heading, node.Bearing, node.Absent:
		typ = "Custom"
		param["custom_recognition"] = r.Type
		param["custom_recognition_param"] = firstNonNil(r.Screen, r.Compare, r.Decide, r.Heading, r.Bearing, r.Absent)
	}
	return map[string]any{"type": typ, "param": param}
}

func (b Recipe) action(a Action) map[string]any {
	param := map[string]any{}
	typ := a.Type
	if a.Target != nil {
		key := "target"
		if a.Type == Swipe {
			key = "begin"
		}
		target(param, key, *a.Target)
	}
	if a.End != nil {
		target(param, "end", *a.End)
	}
	switch a.Type {
	case LongPress, Swipe, LongPressKey:
		set(param, "duration", a.DurationMS, a.DurationMS > 0)
	}
	switch a.Type {
	case ClickKey, LongPressKey:
		param["key"] = a.Keys
	case KeyDown, KeyUp:
		param["key"] = a.Keys[0]
		set(param, "auto_up", true, a.Type == KeyDown)
	case InputText:
		param["input_text"] = a.Text
	case Scroll:
		set(param, "dx", a.DX, a.DX != 0)
		set(param, "dy", a.DY, a.DY != 0)
	case node.Require:
		p := *a.Require
		p.Avoid = append(append([]string(nil), p.Avoid...), b.Avoid...)
		typ, param["custom_action"], param["custom_action_param"] = "Custom", a.Type, p
	case node.Snapshot, node.VerifyDelta, node.Navigate, node.Combat, node.Resolve:
		typ, param["custom_action"] = "Custom", a.Type
		param["custom_action_param"] = firstNonNil(a.Snapshot, a.VerifyDelta, a.Navigate, a.Combat, a.Resolve)
		if a.Type == node.Combat && a.Fight != nil {
			param["custom_action_param"] = map[string]any{"fight": a.Fight}
		}
	}
	return map[string]any{"type": typ, "param": param}
}

func target(param map[string]any, key string, t Target) {
	switch {
	case t.Node != "":
		param[key] = t.Node
	case t.Rect != nil:
		param[key] = t.Rect[:]
	}
	if t.Offset != nil {
		param[key+"_offset"] = t.Offset[:]
	}
}

func set(param map[string]any, key string, v any, present bool) {
	if present {
		param[key] = v
	}
}

// firstNonNil returns the one present parameter block; validation
// guarantees exactly one.
func firstNonNil(vs ...any) any {
	for _, v := range vs {
		if !isNil(v) {
			return v
		}
	}
	return nil
}

func isNil(v any) bool {
	switch p := v.(type) {
	case *node.ScreenParams:
		return p == nil
	case *node.CompareParams:
		return p == nil
	case *node.DecideParams:
		return p == nil
	case *node.HeadingParams:
		return p == nil
	case *node.BearingParams:
		return p == nil
	case *node.AbsentParams:
		return p == nil
	case *node.SnapshotParams:
		return p == nil
	case *node.VerifyDeltaParams:
		return p == nil
	case *node.NavigateParams:
		return p == nil
	case *node.CombatParams:
		return p == nil
	case *node.ResolveParams:
		return p == nil
	}
	panic(fmt.Sprintf("unexpected parameter block %T", v))
}
