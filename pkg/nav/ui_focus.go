package nav

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// KeyHintRows proposes text to the right of a detected key cap using only
// measured text height and cap size. It does not identify the key itself.
func KeyHintRows(blocks []bridge.TextBlock, cap image.Rectangle) []bridge.TextBlock {
	var out []bridge.TextBlock
	for _, a := range blocks {
		if !(a.Confidence >= .8 && a.Confidence <= 1) || a.W <= 0 || a.H <= 0 || strings.TrimSpace(a.Text) == "" {
			continue
		}
		cy, gap := float64(a.Y)+float64(a.H)/2, a.X-cap.Max.X
		if gap < 0 || gap > 4*max(a.H, cap.Dy()) || cap.Dy() < a.H/2 || cap.Dy() > 2*a.H || cy < float64(cap.Min.Y)-float64(a.H)/4 || cy > float64(cap.Max.Y)+float64(a.H)/4 {
			continue
		}
		out = append(out, a)
	}
	return out
}

// UIFocusGroup associates a verified key hint's selected label with the
// neighboring aligned menu rows, and requires the intended target in that
// same group. Distant world text cannot substitute for a missing menu item.
func UIFocusGroup(blocks []bridge.TextBlock, selected bridge.TextBlock, target string) ([]bridge.TextBlock, error) {
	var aligned []bridge.TextBlock
	for _, a := range blocks {
		if !(a.Confidence >= .8 && a.Confidence <= 1) || a.W <= 0 || a.H <= 0 || strings.TrimSpace(a.Text) == "" {
			continue
		}
		if math.Abs(float64(a.X-selected.X)) > .5*float64(max(a.H, selected.H)) || a.H*2 < selected.H || a.H > selected.H*2 {
			continue
		}
		aligned = append(aligned, a)
	}
	sort.Slice(aligned, func(i, j int) bool { return aligned[i].Y+aligned[i].H/2 < aligned[j].Y+aligned[j].H/2 })
	at := -1
	for i, a := range aligned {
		if a == selected {
			at = i
		}
	}
	if at < 0 {
		return nil, fmt.Errorf("selected key hint row is absent")
	}
	adjacent := func(a, b bridge.TextBlock) bool {
		gap := b.Y + b.H/2 - a.Y - a.H/2
		return gap <= 4*max(a.H, b.H)
	}
	lo, hi := at, at+1
	for lo > 0 && adjacent(aligned[lo-1], aligned[lo]) {
		lo--
	}
	for hi < len(aligned) && adjacent(aligned[hi-1], aligned[hi]) {
		hi++
	}
	group := aligned[lo:hi]
	if len(group) > 32 {
		return nil, fmt.Errorf("too many menu focus rows")
	}
	found := 0
	for i, a := range group {
		if i > 0 && a.Y < group[i-1].Y+group[i-1].H {
			return nil, fmt.Errorf("overlapping menu focus rows")
		}
		if strings.TrimSpace(a.Text) == strings.TrimSpace(target) {
			found++
		}
	}
	if found != 1 {
		return nil, fmt.Errorf("focus target must occur once in the selected row's menu; found %d", found)
	}
	return group, nil
}
