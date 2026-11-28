package maaext

import (
	"encoding/json"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// An Or node read as a reading stands for its first branch that hit: that
// branch's own observation, an OCR branch's filtered boxes with their text.
// So a recipe can give a count a second crop to fall back on when the
// first misreads a lone digit (2026-11-29: a craft panel's 0 read as "o"
// by one crop and as 0 by another; neither crop read every saved panel).
// Maa reports an Or's branches in DetailJson, a branch that missed with a
// null box; the binding's decoded branches cannot be built outside it, so
// the JSON is read here, where a test can hand it over.

// branch is one entry of an And/Or recognition's DetailJson.
type branch struct {
	Algorithm string          `json:"algorithm"`
	Box       *[4]int         `json:"box"`
	Detail    json.RawMessage `json:"detail"`
}

// ocrDetail is an OCR branch's detail; only its filtered results count, as
// for a plain OCR node.
type ocrDetail struct {
	Filtered []struct {
		Box  [4]int `json:"box"`
		Text string `json:"text"`
	} `json:"filtered"`
}

// orBranchBoxes returns the boxes of an Or's first branch that hit, read
// from the Or's DetailJson: an OCR branch's filtered boxes with their text,
// a nested Or's own first branch, any other algorithm's box alone. ok is
// false when no branch hit or the detail does not decode, and the caller
// keeps the Or's combined box.
func orBranchBoxes(detail string) (boxes []node.Box, ok bool) {
	var branches []branch
	if json.Unmarshal([]byte(detail), &branches) != nil {
		return nil, false
	}
	for _, b := range branches {
		if b.Box == nil {
			continue
		}
		whole := []node.Box{{X: b.Box[0], Y: b.Box[1], W: b.Box[2], H: b.Box[3]}}
		switch b.Algorithm {
		case "OCR":
			var d ocrDetail
			if json.Unmarshal(b.Detail, &d) != nil || len(d.Filtered) == 0 {
				return whole, true
			}
			for _, r := range d.Filtered {
				boxes = append(boxes, node.Box{X: r.Box[0], Y: r.Box[1], W: r.Box[2], H: r.Box[3], Text: r.Text})
			}
			return boxes, true
		case "Or":
			if nested, ok := orBranchBoxes(string(b.Detail)); ok {
				return nested, true
			}
			return whole, true
		default:
			return whole, true
		}
	}
	return nil, false
}
