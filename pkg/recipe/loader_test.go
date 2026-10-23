package recipe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExamplesAndRoundTrip(t *testing.T) {
	for _, name := range []string{"aion2_gathering", "gacha_daily"} {
		t.Run(name, func(t *testing.T) {
			r, e := Load(filepath.Join("../../examples", name+".alice.yaml"))
			if e != nil {
				t.Fatal(e)
			}
			file := filepath.Join(t.TempDir(), "roundtrip.yaml")
			if e = Save(file, r); e != nil {
				t.Fatal(e)
			}
			again, e := Load(file)
			if e != nil || again.Name != r.Name || len(again.Choices) != len(r.Choices) {
				t.Fatalf("recipe did not round trip: %v", e)
			}
		})
	}
}
func TestRejectMalformedRecipes(t *testing.T) {
	b, e := os.ReadFile("../../examples/gacha_daily.alice.yaml")
	if e != nil {
		t.Fatal(e)
	}
	base := string(b)
	cases := map[string]string{"unknown field": base + "\nunknown_field: true\n", "unsupported action": strings.Replace(base, "action: tap", "action: execute_shell", 1), "unknown task": strings.Replace(base, "tasks: [open_daily,", "tasks: [missing,", 1), "multiple documents": base + "\n---\nname: other\n", "negative duration": strings.Replace(base, "duration_ms: 1000", "duration_ms: -1", 1), "duplicate choice": strings.Replace(base, "id: collect_daily", "id: open_daily", 1)}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, e := Parse([]byte(body)); e == nil {
				t.Fatal("invalid recipe accepted")
			}
		})
	}
}
