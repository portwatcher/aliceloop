package planner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/recipe"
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

// recipePatch mirrors the patch document recipe.ApplyPatch accepts.
type recipePatch struct {
	Choices       []recipe.Choice       `json:"choices,omitempty" yaml:"choices,omitempty"`
	RemoveChoices []string              `json:"remove_choices,omitempty" yaml:"remove_choices,omitempty"`
	ROIs          map[string]recipe.ROI `json:"rois,omitempty" yaml:"rois,omitempty"`
	Knowledge     *recipe.Knowledge     `json:"knowledge,omitempty" yaml:"knowledge,omitempty"`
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

var (
	contractsMu sync.Mutex
	contracts   = map[[2]bool]*outputContract{}
)

// compileContract returns the reply schema for a full recipe or a patch,
// with or without a clarification branch. Variants are generated once.
func compileContract(patch, asking bool) (*outputContract, error) {
	contractsMu.Lock()
	defer contractsMu.Unlock()
	key := [2]bool{patch, asking}
	if c, ok := contracts[key]; ok {
		return c, nil
	}
	var t reflect.Type
	name := "aliceloop_recipe"
	switch {
	case patch && asking:
		t, name = reflect.TypeOf(askingReply[recipePatch]{}), "aliceloop_recipe_patch"
	case patch:
		t, name = reflect.TypeOf(finalReply[recipePatch]{}), "aliceloop_recipe_patch"
	case asking:
		t = reflect.TypeOf(askingReply[recipe.Recipe]{})
	default:
		t = reflect.TypeOf(finalReply[recipe.Recipe]{})
	}
	c, err := newOutputContract(t, name, recipeAnnotations)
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
