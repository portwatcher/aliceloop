package recipe

import (
	"strings"
	"testing"
)

const branchRecipeYAML = `version: "1.0"
name: guarded_cleanup
target: {driver: sim}
perception: {rois: {screen: {type: screen_text, rect: [0,0,1,1]}}}
choices:
  - id: cleanup
    reflex: true
    stop_after: true
    stop_timeout_ms: 1000
    when: {roi: screen, contains: Dialog}
    steps:
      - action: choose
        cases:
          - when: {roi: screen, contains: Confirm}
            steps:
              - action: tap_text
                text: Confirm
                roi: screen
                require: {all: [{roi: screen, contains: Dialog}, {roi: screen, contains: Confirm}]}
          - when: {roi: screen, contains: Exit}
            steps: [{action: tap_text, text: Exit, roi: screen, require: {roi: screen, contains: Failed}}]
`

func branchStep() Step {
	return Step{Action: "choose", Cases: []StepCase{
		{When: Condition{ROI: "screen", Equals: "Confirm"}, Steps: []Step{{Action: "key_tap", Key: "A"}}},
		{When: Condition{ROI: "screen", Equals: "Exit"}, Steps: []Step{{Action: "key_tap", Key: "B"}}},
	}}
}

func TestChooseAndRequiredTextParseWithStrictNestedValidation(t *testing.T) {
	r, err := Parse([]byte(branchRecipeYAML))
	if err != nil || len(r.Choices[0].Steps[0].Cases) != 2 || r.Choices[0].Steps[0].Cases[0].Steps[0].Require == nil {
		t.Fatalf("recipe=%+v err=%v", r, err)
	}
	for name, edit := range map[string]func(*Recipe){
		"unknown case ROI": func(r *Recipe) { r.Choices[0].Steps[0].Cases[1].When.ROI = "absent" },
		"unknown require ROI": func(r *Recipe) {
			r.Choices[0].Steps[0].Cases[0].Steps[0].Require = &Condition{ROI: "absent", NotEmpty: true}
		},
		"unknown nested wait ROI": func(r *Recipe) {
			r.Choices[0].Steps[0].Cases[1].Steps = []Step{{Action: "wait_until", TimeoutMS: 10, Until: &Condition{ROI: "absent", NotEmpty: true}}}
		},
		"nested platform input": func(r *Recipe) {
			r.Target.Platform = "android"
			r.Target.Driver = "adb"
			r.Choices[0].Steps[0].Cases[1].Steps = []Step{{Action: "mouse_down"}}
		},
		"missing positive guard": func(r *Recipe) { r.Choices[0].Steps[0].Cases[0].When = Condition{ROI: "screen", NotContains: "Failed"} },
		"history":                func(r *Recipe) { r.Choices[0].Steps[0].Cases[0].When.LastAction = "none" },
	} {
		t.Run(name, func(t *testing.T) {
			r, err := Parse([]byte(branchRecipeYAML))
			if err != nil {
				t.Fatal(err)
			}
			edit(r)
			if err := r.Validate(); err == nil {
				t.Fatal("accepted invalid nested input")
			}
		})
	}
	if _, err := Parse([]byte(strings.Replace(branchRecipeYAML, "cases:", "otherwise:", 1))); err == nil {
		t.Fatal("unknown fallback branch field accepted")
	}
}

func TestChooseRejectsUnboundedOrAmbiguousStructure(t *testing.T) {
	for name, step := range map[string]Step{
		"no cases":             {Action: "choose"},
		"one case":             {Action: "choose", Cases: branchStep().Cases[:1]},
		"nine cases":           {Action: "choose", Cases: make([]StepCase, 9)},
		"coordinates":          {Action: "choose", X: 1, Cases: branchStep().Cases},
		"repeat":               {Action: "choose", Repeat: 2, Cases: branchStep().Cases},
		"wrong action":         {Action: "wait", Cases: branchStep().Cases},
		"wrong require action": {Action: "key_tap", Key: "F", Require: &Condition{ROI: "screen", NotEmpty: true}},
	} {
		t.Run(name, func(t *testing.T) {
			if step.Validate() == nil {
				t.Fatal("invalid step accepted")
			}
		})
	}
	s := branchStep()
	s.Cases[0].Steps = nil
	if s.Validate() == nil {
		t.Fatal("empty case accepted")
	}
	s = branchStep()
	for depth := 1; depth < MaxBranchDepth; depth++ {
		next := branchStep()
		next.Cases[0].Steps = []Step{s}
		s = next
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	next := branchStep()
	next.Cases[0].Steps = []Step{s}
	if next.Validate() == nil {
		t.Fatal("depth overflow accepted")
	}
	s = branchStep()
	s.Cases[1].Steps = make([]Step, MaxMacroSteps)
	for i := range s.Cases[1].Steps {
		s.Cases[1].Steps[i] = Step{Action: "wait", DurationMS: 1}
	}
	if s.Validate() == nil {
		t.Fatal("unselected branch evaded total step bound")
	}
}

func TestInputGuardsNeedFreshCompleteEvidence(t *testing.T) {
	rois := map[string]ROI{"screen": {Type: "screen_text"}, "amount": {Type: "ocr_number"}}
	guard := Condition{All: []Condition{{ROI: "screen", Contains: "Dialog"}, {ROI: "screen", NotContains: "Purchase"}}}
	for _, value := range []string{"", "   "} {
		if _, err := guard.EvaluateInputGuard(map[string]string{"screen": value}, rois); err == nil {
			t.Fatal("empty reading accepted")
		}
	}
	for _, value := range []string{"Dialog Confirm", "Another page"} {
		got, err := guard.EvaluateInputGuard(map[string]string{"screen": value}, rois)
		if err != nil || got != strings.HasPrefix(value, "Dialog") {
			t.Fatalf("got=%v err=%v", got, err)
		}
	}
	for _, c := range []Condition{
		{ROI: "screen", Empty: true}, {LastAction: "none"}, {ROI: StuckReading, NotEmpty: true},
		{Any: []Condition{{ROI: "screen", Contains: "Dialog"}, {ROI: "screen", NotContains: "Purchase"}}},
	} {
		if c.ValidateInputGuard(rois) == nil {
			t.Fatalf("unsafe guard accepted: %+v", c)
		}
	}
	min := 2.0
	numeric := Condition{ROI: "amount", Min: &min}
	for _, value := range []string{"2/4", "NaN", "2 units"} {
		if _, err := numeric.EvaluateInputGuard(map[string]string{"amount": value}, rois); err == nil {
			t.Fatalf("malformed quantity %q accepted", value)
		}
	}
	if ok, err := numeric.EvaluateInputGuard(map[string]string{"amount": "2.00"}, rois); err != nil || !ok {
		t.Fatalf("exact amount=%t err=%v", ok, err)
	}
}
