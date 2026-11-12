// Package resolver handles runtime blockers — a captcha, a login prompt, an
// unknown screen, a popup no node handles — through an ordered chain. It
// replaces the old needs_user stop: each resolver either resolves the
// blocker, declines it as not its kind, or fails; the configurable last
// resolver decides what happens when nobody else could. The default last
// resolver pauses, notifies the user and resumes when the screen changes.
//
// The configured computer-use operator can attempt visible CAPTCHAs; owners
// may also register specialized resolvers ahead of the last one.
package resolver

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"time"
)

// Outcome is one resolver's answer.
type Outcome int

const (
	// NotMine passes the blocker to the next resolver.
	NotMine Outcome = iota
	// Resolved means the blocker is gone; the pipeline continues.
	Resolved
	// Failed stops the chain: the node fails and its on_error runs.
	Failed
)

func (o Outcome) String() string {
	switch o {
	case Resolved:
		return "resolved"
	case Failed:
		return "failed"
	}
	return "not_mine"
}

// The blocker kinds the engine raises itself.
const (
	// KindUnknownScreen is a next list that found nothing to do on a screen.
	KindUnknownScreen = "unknown_screen"
	// KindStartScreen is a game that is not on a screen the recipe starts from.
	KindStartScreen = "start_screen"
	// KindCaptcha is an explicitly recognized verification challenge.
	KindCaptcha = "captcha"
	// KindStalled is a task that made no progress for the state's stall
	// period (docs/state-design.md §8): the engine's stall candidate
	// raises it, a rung of the recovery ladder at a time (Blocker.Skip).
	KindStalled = "stalled"
)

// DefaultKinds are the kinds the model-backed resolvers handle unless told
// otherwise: a screen that is in the way or a task that stalled, which a
// recovery or the operator can change. A resource-delta blocker is a fact
// a model cannot.
var DefaultKinds = []string{KindUnknownScreen, KindStartScreen, KindStalled}

// Blocker describes what stopped the pipeline.
type Blocker struct {
	// Kind is a short class such as "captcha", "login", "unknown_screen".
	Kind   string    `json:"kind"`
	Node   string    `json:"node"`
	Screen string    `json:"screen,omitempty"`
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
	// Frame is the screenshot that showed the blocker.
	Frame image.Image `json:"-"`
	// Recoveries are the recipe's recovery nodes a model-backed resolver
	// may run; Actor runs them and observes the screen. Both are supplied
	// by the session that found the blocker and are nil for one found
	// outside a pipeline.
	Recoveries []Recovery `json:"recoveries,omitempty"`
	Actor      Actor      `json:"-"`
	// Inputs lets a computer-use resolver drive the screen; nil for a
	// session that offers none.
	Inputs Inputs `json:"-"`
	// Nested marks a blocker raised by a sub-task a resolver is running: a
	// model-backed resolver declines it, so one blocker cannot spend on
	// its own recovery's blockers.
	Nested bool `json:"nested,omitempty"`
	// Tried collects the recoveries the chain ran on this blocker, so a
	// later resolver knows what did not help. The session sets it.
	Tried *[]string `json:"-"`
	// Skip are the resolvers the chain passes over: on a stall, the rungs
	// that resolved it before without the task progressing since, so the
	// ladder climbs. The last resolver is never skipped.
	Skip []string `json:"skip,omitempty"`
}

// Recovery is one recipe node a model may choose to run on a blocker, with
// the description it chooses by (recipe.Recovery).
type Recovery struct {
	Node        string `json:"node"`
	Description string `json:"description"`
}

// Actor is what a resolver may do to the game: run one recipe node as a
// sub-task, and capture and classify the current screen. The session
// supplies it; the resolver never sends input itself.
type Actor interface {
	Act(ctx context.Context, node string) error
	Observe(ctx context.Context) (Observation, error)
}

// Resolver handles one class of blockers. Detail is kept as evidence.
type Resolver interface {
	Name() string
	Resolve(ctx context.Context, b Blocker) (Outcome, string, error)
}

// Step is one resolver's answer in a chain run.
type Step struct {
	Resolver string `json:"resolver"`
	Outcome  string `json:"outcome"`
	Detail   string `json:"detail,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Chain tries Resolvers in order, then Last. A nil Last is a resolver that
// fails, so an unhandled blocker stops the node instead of waiting forever.
type Chain struct {
	Resolvers []Resolver
	Last      Resolver
}

// ErrUnresolved reports that no resolver resolved the blocker.
var ErrUnresolved = errors.New("blocker unresolved")

// Resolve runs the chain. An error from a resolver counts as Failed; the
// context's cancellation stops the chain at once.
func (c Chain) Resolve(ctx context.Context, b Blocker) ([]Step, error) {
	last := c.Last
	if last == nil {
		last = Stop{}
	}
	var steps []Step
	for _, r := range append(append([]Resolver(nil), c.Resolvers...), last) {
		if err := ctx.Err(); err != nil {
			return steps, err
		}
		if r != last && slices.Contains(b.Skip, r.Name()) {
			steps = append(steps, Step{Resolver: r.Name(), Outcome: NotMine.String(), Detail: "skipped: it resolved this stall before and the task did not progress"})
			continue
		}
		outcome, detail, err := r.Resolve(ctx, b)
		step := Step{Resolver: r.Name(), Outcome: outcome.String(), Detail: detail}
		if err != nil {
			step.Error, step.Outcome = err.Error(), Failed.String()
			outcome = Failed
		}
		steps = append(steps, step)
		switch outcome {
		case Resolved:
			return steps, nil
		case Failed:
			if ctx.Err() != nil {
				return steps, ctx.Err()
			}
			return steps, fmt.Errorf("%w: %s failed: %s", ErrUnresolved, r.Name(), firstNonEmpty(step.Error, detail))
		}
	}
	return steps, fmt.Errorf("%w: no resolver accepted %s", ErrUnresolved, b.Kind)
}

// Stop is a last resolver that fails immediately: unattended runs stop with
// the blocker in their evidence.
type Stop struct{}

func (Stop) Name() string { return "stop" }
func (Stop) Resolve(context.Context, Blocker) (Outcome, string, error) {
	return Failed, "no resolver handles this blocker; stopping", nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
