package node

import (
	"fmt"
	"math"
)

// BearingParams is AliceBearing: geometry between two things found on the
// frame Maa is judging, as one whole number in the hit's text. From and To
// name recognition nodes whose first box is used (a map's player marker,
// a map icon). Output picks the number: "bearing", the compass direction
// from From to To in degrees clockwise from up (a north-up map); "distance",
// the pixels between the box centres; or "turn", the signed degrees from
// the facing to the bearing (−180..180, positive clockwise), where Facing
// names a node whose text is a heading in the same convention (an
// AliceHeading of the marker itself).
//
//	{"from": "Map.Player", "to": "Map.Bench", "facing": "Map.Player", "output": "turn"}
type BearingParams struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Facing string `json:"facing,omitempty"`
	Output string `json:"output"`
	// ToOffset shifts the target from To's centre by (dx, dy) pixels: a
	// waypoint beside an icon, around what stands between.
	ToOffset [2]int `json:"to_offset,omitempty"`
}

const (
	BearingOutputBearing  = "bearing"
	BearingOutputDistance = "distance"
	BearingOutputTurn     = "turn"
)

func (p BearingParams) Validate() error {
	if p.From == "" || p.To == "" || p.From == p.To {
		return fmt.Errorf("%s needs two different nodes, from and to", Bearing)
	}
	switch p.Output {
	case BearingOutputBearing, BearingOutputDistance:
		if p.Facing != "" {
			return fmt.Errorf("%s facing is only used by output turn", Bearing)
		}
	case BearingOutputTurn:
		if p.Facing == "" {
			return fmt.Errorf("%s output turn needs a facing node", Bearing)
		}
	default:
		return fmt.Errorf("%s output must be bearing, distance or turn", Bearing)
	}
	return nil
}

// Nodes lists the recognition nodes the parameters refer to.
func (p BearingParams) Nodes() []string {
	out := []string{p.From, p.To}
	if p.Facing != "" {
		out = append(out, p.Facing)
	}
	return out
}

// BearingReading is one computation.
type BearingReading struct {
	Bearing  int `json:"bearing"`
	Distance int `json:"distance"`
	Turn     int `json:"turn,omitempty"`
	Value    int `json:"value"`
}

// Compute derives the reading from the two boxes and, for output turn, the
// facing in degrees. The boxes must have a size; equal centres have no
// bearing and are refused.
func (p BearingParams) Compute(from, to Box, facing int) (BearingReading, error) {
	if from.W <= 0 || from.H <= 0 || to.W <= 0 || to.H <= 0 {
		return BearingReading{}, fmt.Errorf("%s needs two boxes with a size", Bearing)
	}
	fx, fy := from.Center()
	tx, ty := to.Center()
	tx, ty = tx+p.ToOffset[0], ty+p.ToOffset[1]
	dx, dy := float64(tx-fx), float64(ty-fy)
	if dx == 0 && dy == 0 {
		return BearingReading{}, fmt.Errorf("%s: the two boxes share a centre", Bearing)
	}
	deg := math.Atan2(dx, -dy) * 180 / math.Pi
	if deg < 0 {
		deg += 360
	}
	r := BearingReading{Bearing: int(math.Round(deg)) % 360, Distance: int(math.Round(math.Hypot(dx, dy)))}
	switch p.Output {
	case BearingOutputBearing:
		r.Value = r.Bearing
	case BearingOutputDistance:
		r.Value = r.Distance
	case BearingOutputTurn:
		turn := ((r.Bearing-facing)%360+540)%360 - 180
		r.Turn, r.Value = turn, turn
	}
	return r, nil
}
