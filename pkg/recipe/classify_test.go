package recipe

import (
	"encoding/json"
	"strings"
	"testing"
)

func withClassify(c *ClassifyParams, roi *[4]int) Recipe {
	b := MenuChain()
	b.Nodes = append(b.Nodes, Node{Name: "Flash", Recognition: Recognition{Type: NeuralNetworkClassify, ROI: roi, Classify: c}, Action: Action{Type: DoNothing}})
	return b
}

// A classify node becomes Maa's NeuralNetworkClassify with the model's
// file name, its labels and the expected labels as class indices; an ROI
// is optional.
func TestClassifyBecomesNeuralNetworkClassify(t *testing.T) {
	for name, c := range map[string]struct {
		params ClassifyParams
		roi    *[4]int
		want   string
	}{
		"table labels":   {ClassifyParams{Model: "zzz_flash", Expected: []string{"yellow"}}, nil, `{"expected":[2],"labels":["none","red","yellow"],"model":"zzz_flash.onnx"}`},
		"several, roi":   {ClassifyParams{Model: "zzz_flash", Expected: []string{"red", "yellow"}}, &[4]int{0, 0, 640, 360}, `{"expected":[1,2],"labels":["none","red","yellow"],"model":"zzz_flash.onnx","roi":[0,0,640,360]}`},
		"own labels":     {ClassifyParams{Model: "my-model", Labels: []string{"off", "on"}, Expected: []string{"on"}}, nil, `{"expected":[1],"labels":["off","on"],"model":"my-model.onnx"}`},
		"override table": {ClassifyParams{Model: "zzz_flash", Labels: []string{"a", "b", "c"}, Expected: []string{"a"}}, nil, `{"expected":[0],"labels":["a","b","c"],"model":"zzz_flash.onnx"}`},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := withClassify(&c.params, c.roi).MaaPipeline()
			if err != nil {
				t.Fatal(err)
			}
			var p map[string]struct {
				Recognition struct {
					Type  string          `json:"type"`
					Param json.RawMessage `json:"param"`
				} `json:"recognition"`
			}
			if err := json.Unmarshal(raw, &p); err != nil {
				t.Fatal(err)
			}
			r := p["Flash"].Recognition
			var param any // re-marshalled: sorted keys, no indentation
			json.Unmarshal(r.Param, &param)
			got, _ := json.Marshal(param)
			if r.Type != "NeuralNetworkClassify" || string(got) != c.want {
				t.Fatalf("recognition = %s %s, want %s", r.Type, got, c.want)
			}
		})
	}
}

func TestClassifyValidation(t *testing.T) {
	for name, c := range map[string]struct {
		params *ClassifyParams
		typ    string
		want   string
	}{
		"no block":        {nil, NeuralNetworkClassify, "missing classify parameters"},
		"block elsewhere": {&ClassifyParams{Model: "zzz_flash", Expected: []string{"red"}}, ColorMatch, "unexpected classify parameters"},
		"unknown model":   {&ClassifyParams{Model: "other", Expected: []string{"red"}}, NeuralNetworkClassify, "not one AliceLoop installs: give its labels"},
		"path as model":   {&ClassifyParams{Model: "../zzz_flash", Expected: []string{"red"}}, NeuralNetworkClassify, "must be a name"},
		"file as model":   {&ClassifyParams{Model: "zzz_flash.onnx", Expected: []string{"red"}}, NeuralNetworkClassify, "must be a name"},
		"no expected":     {&ClassifyParams{Model: "zzz_flash"}, NeuralNetworkClassify, "needs expected labels"},
		"unknown label":   {&ClassifyParams{Model: "zzz_flash", Expected: []string{"gold"}}, NeuralNetworkClassify, `"gold" is not a label of zzz_flash`},
		"label twice":     {&ClassifyParams{Model: "zzz_flash", Expected: []string{"red", "red"}}, NeuralNetworkClassify, "twice"},
		"duplicate label": {&ClassifyParams{Model: "m", Labels: []string{"a", "a"}, Expected: []string{"a"}}, NeuralNetworkClassify, "distinct"},
		"blank label":     {&ClassifyParams{Model: "m", Labels: []string{"a", ""}, Expected: []string{"a"}}, NeuralNetworkClassify, "distinct and not blank"},
	} {
		t.Run(name, func(t *testing.T) {
			b := withClassify(c.params, nil)
			last := &b.Nodes[len(b.Nodes)-1].Recognition
			last.Type = c.typ
			if c.typ == ColorMatch {
				last.Color = &ColorParams{Lower: [][]int{{0, 0, 0}}, Upper: [][]int{{1, 1, 1}}}
			}
			err := b.Validate()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestClassifierModels(t *testing.T) {
	b := withClassify(&ClassifyParams{Model: "zzz_flash", Expected: []string{"red"}}, nil)
	b.Nodes = append(b.Nodes,
		Node{Name: "Flash2", Recognition: Recognition{Type: NeuralNetworkClassify, Classify: &ClassifyParams{Model: "zzz_flash", Expected: []string{"yellow"}}}, Action: Action{Type: DoNothing}},
		Node{Name: "Other", Recognition: Recognition{Type: NeuralNetworkClassify, Classify: &ClassifyParams{Model: "a_model", Labels: []string{"x"}, Expected: []string{"x"}}}, Action: Action{Type: DoNothing}})
	if got := strings.Join(b.ClassifierModels(), ","); got != "a_model,zzz_flash" {
		t.Fatalf("models = %s", got)
	}
	if got := MenuChain().ClassifierModels(); len(got) != 0 {
		t.Fatalf("the menu chain needs %v", got)
	}
}
