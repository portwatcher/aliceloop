package bridge

import (
	"math"
	"testing"
)

func TestKeyTapBatchBudgetIncludesPulsesAndRejectsOverflow(t *testing.T) {
	for _, tc := range []struct {
		intervals []int
		want      int
	}{
		{[]int{300, 300}, 720}, {[]int{920}, 1000}, {[]int{0}, 80},
		{nil, 0}, {[]int{-1}, 0}, {[]int{921}, 0}, {[]int{math.MaxInt}, 0}, {make([]int, 25), 0},
	} {
		got, err := KeyTapBatchDuration(tc.intervals)
		if got != tc.want || (err != nil) != (tc.want == 0) {
			t.Fatalf("%v: got %d/%v want %d", tc.intervals, got, err, tc.want)
		}
	}
}
