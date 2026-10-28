package planner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// Assumption is a fact the compiler did not have and filled in itself, so
// compilation never waits for a person. The outer loop checks each one on
// the device and recompiles when an assumption turns out wrong.
type Assumption struct {
	Assumption string `json:"assumption" yaml:"assumption"`
	Basis      string `json:"basis" yaml:"basis"`
	Source     string `json:"source,omitempty" yaml:"source,omitempty"`
	Reason     string `json:"reason" yaml:"reason"`
	Verify     string `json:"verify" yaml:"verify"`
}

// Assumption bases; web_search facts carry their source.
const (
	BasisWebSearch = "web_search"
	BasisDefault   = "default"
	BasisInference = "inference"
)

// questionRound is the model's side of a clarification round; the planner assigns
// the round number.
type questionRound struct {
	Reason    string             `json:"reason"`
	Questions []clarify.Question `json:"questions"`
}

// finalReply is the only reply shape when no person can answer: the model
// must return a result. T is the compile target type.
type finalReply[T any] struct {
	Assumptions []Assumption `json:"assumptions"`
	Result      T            `json:"result"`
}

// askingReply additionally lets the model ask; exactly one of AskUser and
// Result is set.
type askingReply[T any] struct {
	AskUser     *questionRound `json:"ask_user,omitempty"`
	Assumptions []Assumption   `json:"assumptions"`
	Result      *T             `json:"result,omitempty"`
}

// outputContract is one variant of the compile reply schema.
type outputContract struct {
	contract *jsonschema.Contract
	format   *transport.Format
	asking   bool
}

// reply is a decoded compile reply; Result is canonical JSON of the target.
type reply struct {
	AskUser     *questionRound  `json:"ask_user"`
	Assumptions []Assumption    `json:"assumptions"`
	Result      json.RawMessage `json:"result"`
}

// envelopeAnnotations describe the reply envelope every target shares.
var envelopeAnnotations = jsonschema.Annotations{
	"finalReply.assumptions":  {Description: "Every fact you assumed instead of having it: defaults, inferences and web-searched facts. Empty only when the request, attachments and answers supplied everything."},
	"askingReply.assumptions": {Description: "Assumptions made so far; with ask_user, those the questions do not cover."},
	"askingReply.ask_user":    {Description: "Questions for the user, or null when returning result."},
	"askingReply.result":      {Description: "The compiled output, or null when asking."},
	"Assumption.assumption":   {Description: "The assumed fact or value, specific enough to check."},
	"Assumption.basis":        {Enum: []any{BasisWebSearch, BasisDefault, BasisInference}, Description: "web_search: found by search; default: a conventional default; inference: deduced from the request or evidence."},
	"Assumption.source":       {Description: "For web_search, the source site or URL; otherwise null."},
	"Assumption.reason":       {Description: "Why this was assumed and what depends on it."},
	"Assumption.verify":       {Description: "How the outer loop can verify it on the device: the observation, screen, reading or calibration that confirms or refutes it."},
	"questionRound.reason":    {Description: "One sentence."},
	"questionRound.questions": {MinItems: jsonschema.Int(1), MaxItems: jsonschema.Int(clarify.MaxQuestions)},
	"Question.id":             {Pattern: "^[a-z0-9_]{1,64}$"},
	"Question.header":         {Description: "At most 12 characters."},
	"Question.question":       {Description: "One specific question about one fact."},
	"Question.options":        {MaxItems: jsonschema.Int(clarify.MaxOptions), Description: "Suggestions; free text is always accepted."},
}

type contractKey struct {
	name  string
	reply reflect.Type
}

var (
	contractsMu sync.Mutex
	contracts   = map[contractKey]*outputContract{}
)

// compileContract returns the target's reply schema, with or without a
// clarification branch. Variants are generated once per target name.
func compileContract[T any](target Target[T], asking bool) (*outputContract, error) {
	t := reflect.TypeOf(finalReply[T]{})
	if asking {
		t = reflect.TypeOf(askingReply[T]{})
	}
	key := contractKey{target.Name, t}
	contractsMu.Lock()
	defer contractsMu.Unlock()
	if c, ok := contracts[key]; ok {
		return c, nil
	}
	annotations := jsonschema.Annotations{}
	for k, v := range target.Annotations {
		annotations[k] = v
	}
	for k, v := range envelopeAnnotations {
		annotations[k] = v
	}
	c, err := newOutputContract(t, target.Name, annotations)
	if err != nil {
		return nil, err
	}
	c.asking = asking
	contracts[key] = c
	return c, nil
}

func newOutputContract(t reflect.Type, name string, annotations jsonschema.Annotations) (*outputContract, error) {
	contract, err := jsonschema.New(t, annotations)
	if err != nil {
		return nil, err
	}
	schema, err := jsonschema.Marshal(contract.Schema)
	if err != nil {
		return nil, err
	}
	return &outputContract{contract: contract, format: &transport.Format{Name: name, Schema: schema}}, nil
}

// errSchema marks replies rejected by the output schema, before any domain
// validation read them.
type errSchema struct{ err error }

func (e errSchema) Error() string {
	return "planner reply violates the output schema: " + e.err.Error()
}
func (e errSchema) Unwrap() error { return e.err }

// decode checks a reply against the schema and splits it into a question
// round or a result. Assumptions are checked here because every target
// shares them.
func (c *outputContract) decode(text string) (reply, error) {
	var out reply
	canonical, err := c.contract.Decode([]byte(text))
	if err != nil {
		return out, errSchema{err}
	}
	d := json.NewDecoder(bytes.NewReader(canonical))
	d.DisallowUnknownFields()
	if err = d.Decode(&out); err != nil {
		return out, errSchema{err}
	}
	if c.asking && (out.AskUser == nil) == (out.Result == nil) {
		return out, errSchema{fmt.Errorf("set exactly one of ask_user and result")}
	}
	for i, a := range out.Assumptions {
		if err = a.validate(); err != nil {
			return out, errSchema{fmt.Errorf("assumptions[%d]: %w", i, err)}
		}
	}
	return out, nil
}

func (a Assumption) validate() error {
	for name, value := range map[string]string{"assumption": a.Assumption, "reason": a.Reason, "verify": a.Verify} {
		if len(bytes.TrimSpace([]byte(value))) == 0 {
			return fmt.Errorf("%s is empty", name)
		}
	}
	if a.Basis == BasisWebSearch && a.Source == "" {
		return fmt.Errorf("a web_search assumption needs its source")
	}
	return nil
}
