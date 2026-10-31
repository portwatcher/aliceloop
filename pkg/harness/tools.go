package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// maxResultBytes bounds one tool result as the model reads it.
const maxResultBytes = 16 << 10

// tool is one function the model may call: a Go argument type with its
// strict schema, decoded strictly before run sees it.
type tool struct {
	name        string
	description string
	params      json.RawMessage
	contract    *jsonschema.Contract
	// window: needs a connected window; input: sends input to the game.
	window, input bool
	run           func(ctx context.Context, call *Call, raw []byte) (any, string, error)
}

// refusal is a call the harness declined; the model reads why.
type refusal struct{ msg string }

func (r refusal) Error() string { return r.msg }

func refuse(format string, a ...any) error { return refusal{fmt.Sprintf(format, a...)} }

// define registers a tool whose arguments are T.
func define[T any](b *Build, name, description string, annotations jsonschema.Annotations, window, input bool,
	run func(ctx context.Context, call *Call, args T) (any, string, error)) {
	var zero T
	contract, err := jsonschema.New(reflect.TypeOf(zero), annotations)
	if err != nil {
		panic(fmt.Sprintf("tool %s: %v", name, err))
	}
	params, err := jsonschema.Marshal(contract.Schema)
	if err != nil {
		panic(fmt.Sprintf("tool %s: %v", name, err))
	}
	t := &tool{name: name, description: description, params: params, contract: contract, window: window, input: input}
	t.run = func(ctx context.Context, call *Call, raw []byte) (any, string, error) {
		var args T
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(&args); err != nil {
			return nil, "", refuse("arguments: %v", err)
		}
		return run(ctx, call, args)
	}
	b.tools = append(b.tools, t)
	if b.byName == nil {
		b.byName = map[string]*tool{}
	}
	b.byName[name] = t
}

// Empty is the argument type of tools without arguments.
type Empty struct{}

func (b *Build) registerTools() {
	b.tools, b.byName = nil, nil
	b.setupTools()
	b.observeTools()
	b.recipeTools()
	b.liveTools()
	b.mapTools()
}

// functionTools lists the tools for a request.
func (b *Build) functionTools() []transport.FunctionTool {
	out := make([]transport.FunctionTool, len(b.tools))
	for i, t := range b.tools {
		out[i] = transport.FunctionTool{Name: t.name, Description: t.description, Parameters: t.params}
	}
	return out
}

// execute runs one call and records its result in c. It returns an error
// only for what ends the build: cancellation or the timeout.
func (b *Build) execute(ctx context.Context, c *Call) error {
	start := time.Now()
	c.At = start.UTC()
	value, summary, err := b.dispatch(ctx, c)
	c.Duration = time.Since(start).Seconds()
	c.Executed = true
	var r refusal
	switch {
	case err == nil:
		data, merr := json.Marshal(value)
		if merr != nil {
			data, _ = json.Marshal(map[string]string{"error": merr.Error()})
		}
		if len(data) > maxResultBytes {
			data, _ = json.Marshal(map[string]any{"truncated": true, "bytes": len(data), "head": string(data[:maxResultBytes-512])})
		}
		c.Result, c.Summary = string(data), summary
	case errors.As(err, &r):
		c.Refused, c.Summary = true, "refused: "+r.msg
		data, _ := json.Marshal(map[string]string{"refused": r.msg})
		c.Result = string(data)
	default:
		if ctx.Err() != nil {
			c.Failed, c.Summary = true, "interrupted: "+err.Error()
			c.Result = `{"error":"interrupted"}`
			return ctx.Err()
		}
		c.Failed, c.Summary = true, "error: "+err.Error()
		data, _ := json.Marshal(map[string]string{"error": err.Error()})
		c.Result = string(data)
	}
	return nil
}

func (b *Build) dispatch(ctx context.Context, c *Call) (any, string, error) {
	t := b.byName[c.Name]
	if t == nil {
		return nil, "", refuse("no tool named %q", c.Name)
	}
	canonical, err := t.contract.Decode([]byte(c.Args))
	if err != nil {
		return nil, "", refuse("arguments violate the schema: %v", err)
	}
	if t.window && b.S.Window == "" {
		return nil, "", refuse("no window is connected: call find_window first")
	}
	if t.input {
		if err := b.inputAllowed(); err != nil {
			return nil, "", err
		}
	}
	return t.run(ctx, c, canonical)
}

// inputAllowed refuses input before the start screen was classified on a
// live frame, and once the input cap is reached.
func (b *Build) inputAllowed() error {
	if b.S.StartScreenSeen == "" {
		start := "game.start_screen"
		if b.recipe != nil && b.recipe.Game.StartScreen != "" {
			start = fmt.Sprintf("%q", b.recipe.Game.StartScreen)
		}
		return refuse("input tools are disabled until a live frame is classified as %s: write the screen catalog and the start screen, then take a screenshot of it", start)
	}
	if b.S.Counters.Inputs >= b.caps.MaxInputs {
		return refuse("the input cap (%d) is reached", b.caps.MaxInputs)
	}
	return nil
}

// showImage sends a stored image (or a crop) to the model after this round.
func (b *Build) showImage(id string, crop *[4]int) {
	key := id
	if crop != nil {
		key = fmt.Sprintf("%s@%s", id, rectKey(*crop))
	}
	b.show = append(b.show, key)
}
