package maaext

import (
	"strconv"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/node"
)

type headingDetail struct {
	node.HeadingReading
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
}

// heading is AliceHeading: the HUD marker's facing on the frame Maa is
// judging. The hit's text is the whole degree, so a number reading of this
// node can gate a camera turn.
func (c *Components) heading(_ *maa.Context, arg *maa.CustomRecognitionArg) (*maa.CustomRecognitionResult, bool) {
	var p node.HeadingParams
	if err := decode(arg.CustomRecognitionParam, &p); err != nil {
		c.record(node.Heading, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(headingDetail{Error: err.Error()})
	}
	if err := p.Validate(); err != nil {
		c.record(node.Heading, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(headingDetail{Error: err.Error()})
	}
	r, ok := p.Read(arg.Img)
	detail := headingDetail{HeadingReading: r}
	if ok {
		detail.Text = strconv.Itoa(r.Degrees)
	}
	c.record(node.Heading, arg.CurrentTaskName, ok, detail, nil, nil)
	if !ok {
		return missResult(detail)
	}
	return hitResult(r.Box, detail)
}
