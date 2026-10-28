package clarify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleRequest() Request {
	return Request{Round: 1, Reason: "team unknown", Questions: []Question{
		{ID: "team", Header: "队伍", Question: "四人队伍及站位顺序？", Options: []Option{{Label: "A"}, {Label: "B", Description: "备用"}}, MultiSelect: true},
		{ID: "sprint", Question: "冲刺键？", Options: []Option{{Label: "Shift"}, {Label: "RMB"}}},
		{ID: "route", Question: "合成台路线？"},
	}}
}

func TestRequestValidationAndNormalization(t *testing.T) {
	if err := sampleRequest().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Request){
		"no questions":  func(r *Request) { r.Questions = nil },
		"too many":      func(r *Request) { r.Questions = append(r.Questions, r.Questions[0], r.Questions[0]) },
		"duplicate id":  func(r *Request) { r.Questions[1].ID = "team" },
		"empty text":    func(r *Request) { r.Questions[2].Question = " " },
		"blank option":  func(r *Request) { r.Questions[1].Options[0].Label = "" },
		"too many opts": func(r *Request) { r.Questions[1].Options = make([]Option, MaxOptions+1) },
	} {
		r := sampleRequest()
		mutate(&r)
		if r.Validate() == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	answers := Normalize(sampleRequest(), []Answer{
		{ID: "sprint", Selected: []string{"Shift", "RMB"}},
		{ID: "team", Selected: []string{"B", "C"}, Text: "C 在三号位"},
		{ID: "unknown", Text: "ignored"},
	})
	if len(answers) != 3 || answers[0].ID != "team" || answers[1].ID != "sprint" || answers[2].ID != "route" {
		t.Fatalf("order lost: %+v", answers)
	}
	if len(answers[0].Selected) != 1 || answers[0].Selected[0] != "B" || answers[0].Text != "C C 在三号位" {
		t.Fatalf("unmatched labels were not kept as text: %+v", answers[0])
	}
	if len(answers[1].Selected) != 1 || answers[1].Selected[0] != "Shift" {
		t.Fatalf("single select kept several: %+v", answers[1])
	}
	if !answers[2].Skipped {
		t.Fatal("missing answer was not marked skipped")
	}
	formatted := FormatAnswers(sampleRequest(), answers)
	if !strings.Contains(formatted, `"skipped":true`) || !strings.Contains(formatted, "round 1") || !strings.Contains(formatted, "do not ask it again") {
		t.Fatalf("formatted answers: %s", formatted)
	}
}

func TestParseAnswersAcceptsObjectAndArray(t *testing.T) {
	answers, err := ParseAnswers([]byte(`{"team":["A","B"],"sprint":"Shift","route":{"skipped":true}}`))
	if err != nil || len(answers["team"].Selected) != 2 || answers["sprint"].Text != "Shift" || !answers["route"].Skipped || answers["route"].ID != "route" {
		t.Fatalf("object answers=%+v err=%v", answers, err)
	}
	answers, err = ParseAnswers([]byte(`[{"id":"team","text":"A"}]`))
	if err != nil || answers["team"].Text != "A" {
		t.Fatalf("array answers=%+v err=%v", answers, err)
	}
	for _, bad := range []string{`[{"text":"no id"}]`, `{"team":7}`, `"text"`} {
		if _, err := ParseAnswers([]byte(bad)); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	got, err := Scripted{Answers: answers}.Ask(context.Background(), sampleRequest())
	if err != nil || got[0].Text != "A" || !got[1].Skipped || !got[2].Skipped {
		t.Fatalf("scripted=%+v err=%v", got, err)
	}
}

func TestConsoleParsesNumbersTextAndSkips(t *testing.T) {
	var out strings.Builder
	in := strings.NewReader("9\n2, 1\nRMB extra words\n\n")
	answers, err := (&Console{In: in, Out: &out}).Ask(context.Background(), sampleRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got := answers[0].Selected; len(got) != 2 || got[0] != "B" || got[1] != "A" {
		t.Fatalf("multi-select=%+v", answers[0])
	}
	if answers[1].Text != "RMB extra words" || len(answers[1].Selected) != 0 {
		t.Fatalf("free text=%+v", answers[1])
	}
	if !answers[2].Skipped {
		t.Fatalf("empty line did not skip: %+v", answers[2])
	}
	if !strings.Contains(out.String(), "Use numbers 1–2") || !strings.Contains(out.String(), "[队伍]") || !strings.Contains(out.String(), "— 备用") {
		t.Fatalf("prompt output: %s", out.String())
	}
	single := Request{Round: 1, Questions: []Question{{ID: "sprint", Question: "冲刺键？", Options: []Option{{Label: "Shift"}, {Label: "RMB"}}}}}
	answers, err = (&Console{In: strings.NewReader("1,2\n2\n"), Out: &out}).Ask(context.Background(), single)
	if err != nil || answers[0].Selected[0] != "RMB" {
		t.Fatalf("single select re-prompt: %+v %v", answers, err)
	}
	if _, err = (&Console{In: strings.NewReader(""), Out: &out}).Ask(context.Background(), single); err == nil {
		t.Fatal("closed input was not reported")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = (&Console{In: blockingReader{}, Out: &out}).Ask(ctx, single); err == nil {
		t.Fatal("cancellation was ignored")
	}
}

type blockingReader struct{}

func (blockingReader) Read([]byte) (int, error) { select {} }

func TestBrokerDeliversMatchingRoundOnly(t *testing.T) {
	var published []Request
	b := &Broker{OnRequest: func(r Request) { published = append(published, r) }}
	if err := b.Submit(1, nil); err == nil {
		t.Fatal("submit without a pending round succeeded")
	}
	type result struct {
		answers []Answer
		err     error
	}
	done := make(chan result, 1)
	go func() {
		a, err := b.Ask(context.Background(), sampleRequest())
		done <- result{a, err}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for b.Pending() == nil {
		if time.Now().After(deadline) {
			t.Fatal("request never became pending")
		}
		time.Sleep(time.Millisecond)
	}
	if err := b.Submit(2, nil); err == nil {
		t.Fatal("stale round accepted")
	}
	if err := b.Submit(1, []Answer{{ID: "sprint", Selected: []string{"RMB"}}}); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || len(r.answers) != 3 || r.answers[1].Selected[0] != "RMB" || !r.answers[0].Skipped {
		t.Fatalf("broker result=%+v err=%v", r.answers, r.err)
	}
	if b.Pending() != nil || len(published) != 1 || published[0].Round != 1 {
		t.Fatalf("pending=%v published=%v", b.Pending(), published)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Ask(ctx, sampleRequest()); err == nil {
		t.Fatal("cancelled ask returned answers")
	}
	if b.Pending() != nil {
		t.Fatal("cancelled request stayed pending")
	}
}

func TestConsolePathQuestionWantsAnExistingFile(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Game.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := Request{Round: 1, Questions: []Question{{ID: "exe", Question: "Where is the game's executable?", Kind: KindPath}}}
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	in := strings.NewReader(filepath.Join(filepath.Dir(exe), "missing.exe") + "\n\"" + exe + "\"\n")
	answers, err := (&Console{In: in, Out: &out}).Ask(context.Background(), req)
	if err != nil || answers[0].Text != exe {
		t.Fatalf("answers %+v: %v", answers, err)
	}
	if !strings.Contains(out.String(), "No such file") {
		t.Fatalf("missing file accepted: %s", out.String())
	}
	bad := Request{Round: 1, Questions: []Question{{ID: "x", Question: "?", Kind: "colour"}}}
	if bad.Validate() == nil {
		t.Fatal("unknown kind accepted")
	}
}
