package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// locateLine is one fix as the terminal shows it.
func locateLine(r locateRow) string {
	at := fmt.Sprintf("%7.1fs", r.T)
	if r.Source != "" {
		at += " " + r.Source
	}
	if len(r.Position) != 3 {
		return fmt.Sprintf("%s %-9s %-8s inliers %5d  %4.0f ms", at, r.State, r.Mode, r.Inliers, r.RoundMS)
	}
	return fmt.Sprintf("%s %-9s %-8s inliers %5d  pos (%6.1f %6.1f %6.1f) yaw %6.1f pitch %5.1f  route %s off %.1f  %4.0f ms",
		at, r.State, r.Mode, r.Inliers, r.Position[0], r.Position[1], r.Position[2], r.YawDeg, r.PitchDeg,
		clock(r.RouteT), r.RouteOffset, r.RoundMS)
}

// clock writes route seconds as m:ss.s.
func clock(s float64) string {
	return fmt.Sprintf("%d:%04.1f", int(s)/60, s-float64(int(s)/60*60))
}

// locateSummary counts the states and the latency of a locate session.
func locateSummary(rows []locateRow) string {
	if len(rows) == 0 {
		return "no frames\n"
	}
	var b strings.Builder
	states := map[string]int{}
	var service, round, track []float64
	retrieved := 0
	for _, r := range rows {
		states[r.State]++
		service = append(service, r.MS["total"])
		round = append(round, r.RoundMS)
		if _, ok := r.MS["retrieve"]; ok {
			retrieved++
		} else {
			track = append(track, r.MS["total"])
		}
	}
	fmt.Fprintf(&b, "%d frames: %d located, %d uncertain, %d lost; AnyLoc retrieval on %d\n", len(rows),
		states[map3d.StateLocated], states[map3d.StateUncertain], states[map3d.StateLost], retrieved)
	fmt.Fprintf(&b, "service ms p50 %.0f p95 %.0f; round trip p50 %.0f p95 %.0f", pct(service, 50), pct(service, 95), pct(round, 50), pct(round, 95))
	if len(track) > 0 {
		fmt.Fprintf(&b, "; tracked frames p50 %.0f", pct(track, 50))
	}
	b.WriteString("\n")
	return b.String()
}

func pct(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := int(p / 100 * float64(len(s)-1))
	return s[i]
}
