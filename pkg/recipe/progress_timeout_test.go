package recipe

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestProgressTimeoutSchemaAndRoundTrip(t *testing.T) {
	for _, limit := range []int{0, 1, 120000, 3600000, -1, 3600001} {
		r := matchRecipe()
		r.Escalation = &Escalation{StageTimeoutMS: 600000, ProgressTimeoutMS: limit, NoChangeRepeats: 3}
		err := r.Validate()
		if limit < 0 || limit > 3600000 {
			if err == nil || !strings.Contains(err.Error(), "progress_timeout_ms") {
				t.Fatalf("accepted %d: %v", limit, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := yaml.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := Parse(data)
		if err != nil || parsed.Escalation.Effective().ProgressTimeoutMS != limit || parsed.Escalation.StageTimeoutMS != 600000 || parsed.Escalation.NoChangeRepeats != 3 {
			t.Fatalf("round trip %d: %+v %v", limit, parsed, err)
		}
	}
	if got := (*Escalation)(nil).Effective().ProgressTimeoutMS; got != 0 {
		t.Fatalf("new default: %d", got)
	}
}
