package loop

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestMissingOCRFailsBeforeConnectingToTarget(t *testing.T) {
	t.Setenv("ALICELOOP_BASE_URL", "")
	r, err := recipe.Load("../../examples/zzz_daily_battery.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c := config.Config{BaseURL: "https://api.openai.com/v1", RuntimeDir: t.TempDir()}
	driver, err := NewDriver(r, c, func(string) { t.Fatal("attempted connection before OCR preflight") })
	if driver != nil || err == nil || !strings.Contains(err.Error(), "runtime install") {
		t.Fatalf("missing OCR preflight: driver=%v error=%v", driver, err)
	}
	// Color-only recipes must retain the CGO-free native fallback.
	r.Perception.ROIs = map[string]recipe.ROI{"flash": {Type: "color", Rect: [4]float64{0, 0, 1, 1}, Color: "gold_flash"}}
	if _, err := NewDriver(r, c, nil); err != nil {
		t.Fatal(err)
	}
}
