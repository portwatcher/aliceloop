package maaext

import (
	"fmt"
	"strconv"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/node"
)

type bearingDetail struct {
	node.BearingReading
	From  node.Box `json:"from"`
	To    node.Box `json:"to"`
	Text  string   `json:"text,omitempty"`
	Error string   `json:"error,omitempty"`
}

// bearing is AliceBearing: the direction, distance or turn between two
// things on the frame Maa is judging, as a number reading. Both nodes must
// hit with exactly one box; the facing node's text must be a whole number.
func (c *Components) bearing(ctx *maa.Context, arg *maa.CustomRecognitionArg) (*maa.CustomRecognitionResult, bool) {
	var p node.BearingParams
	if err := decode(arg.CustomRecognitionParam, &p); err != nil {
		c.record(node.Bearing, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(bearingDetail{Error: err.Error()})
	}
	if err := p.Validate(); err != nil {
		c.record(node.Bearing, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(bearingDetail{Error: err.Error()})
	}
	observer := frameObserver{ctx, arg.Img}
	one := func(name string) (node.Box, error) {
		obs, err := observer.Observe(name)
		if err != nil {
			return node.Box{}, err
		}
		if !obs.Hit || len(obs.Boxes) != 1 {
			return node.Box{}, fmt.Errorf("%s has %d boxes on this frame, need exactly one", name, len(obs.Boxes))
		}
		return obs.Boxes[0], nil
	}
	from, err := one(p.From)
	var to node.Box
	if err == nil {
		to, err = one(p.To)
	}
	facing := 0
	if err == nil && p.Facing != "" {
		obs, oerr := observer.Observe(p.Facing)
		if oerr != nil {
			err = oerr
		} else if facing, err = strconv.Atoi(obs.Value(node.KindNumber)); err != nil {
			err = fmt.Errorf("%s facing %s is not a whole number: %v", node.Bearing, p.Facing, err)
		}
	}
	var r node.BearingReading
	if err == nil {
		r, err = p.Compute(from, to, facing)
	}
	detail := bearingDetail{BearingReading: r, From: from, To: to}
	if err != nil {
		detail.Error = err.Error()
		c.record(node.Bearing, arg.CurrentTaskName, false, detail, err, nil)
		return missResult(detail)
	}
	detail.Text = strconv.Itoa(r.Value)
	c.record(node.Bearing, arg.CurrentTaskName, true, detail, nil, nil)
	return hitResult(from, detail)
}
