package loop

import (
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestLiveReflexSkipsOCRWithoutFlash(t *testing.T) {
	c := recipe.Condition{All: []recipe.Condition{{ROI: "flash", NotEmpty: true}, {ROI: "hp", Contains: "/"}}}
	for _, flash := range []string{"", "gold"} {
		readings := map[string]string{}
		reads := map[string]int{}
		ok, err := matchLiveCondition(c, readings, "combo", func(name string) (string, error) {
			reads[name]++
			if name == "flash" {
				return flash, nil
			}
			return "100/100", nil
		})
		if err != nil || ok != (flash != "") {
			t.Fatalf("match=%t err=%v", ok, err)
		}
		if flash == "" && reads["hp"] != 0 {
			t.Fatal("OCR ran despite absent flash")
		}
	}
}
