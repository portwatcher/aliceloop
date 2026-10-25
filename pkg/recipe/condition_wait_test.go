package recipe

import "testing"

func TestValidateObservationWait(t *testing.T) {
	for _, s := range []Step{
		{Action: "wait_until", TimeoutMS: 100},
		{Action: "wait_until", Until: &Condition{ROI: "counter", NotEmpty: true}},
		{Action: "wait_until", Until: &Condition{}, TimeoutMS: 100},
		{Action: "wait_until", Until: &Condition{ROI: "counter", NotEmpty: true, Empty: true}, TimeoutMS: 100},
		{Action: "wait_until", Until: &Condition{ROI: "counter", NotEmpty: true}, TimeoutMS: 300001},
		{Action: "wait", Until: &Condition{ROI: "counter", NotEmpty: true}, TimeoutMS: 100},
	} {
		if s.Validate() == nil {
			t.Fatalf("invalid observation wait accepted: %+v", s)
		}
	}
	r, err := Load("../../examples/gacha_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r.Choices[0].Steps = []Step{{Action: "wait_until", Until: &Condition{ROI: "missing", NotEmpty: true}, TimeoutMS: 100}}
	if r.Validate() == nil {
		t.Fatal("wait referencing an unknown ROI was accepted")
	}
}
