// Package agentcli drives a locally installed coding agent, Claude Code
// or Codex, as AliceLoop's model, so a coding plan (the agent's own
// subscription) serves build and run's fallback in place of an API key
// and an endpoint. This is the idea of yetone/magpie, a subscription as
// a provider, without its gateway: no server, no token, no price.
//
// Each turn runs the agent's CLI once, headless, in an empty directory
// of its own: the system prompt and the tools travel as the agent's
// system prompt, the conversation (the messages, the calls made, their
// results, the images) as one user message, and the agent answers through
// a structured reply, text and the calls to make now, which comes back as
// a transport.TurnReply. The program on the other side executes the calls
// as it would with an API; the agent never runs a command, reads a file or
// uses a tool of its own. Nothing is billed by the spend ledger: the plan's
// rate limits are the cost, and the build's tool-call and time caps, and
// the run's call cap, still bound every use.
package agentcli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

// Kind names a supported agent.
type Kind string

const (
	KindClaudeCode Kind = "claude_code"
	KindCodex      Kind = "codex"
)

// Kinds lists the supported agents.
var Kinds = []Kind{KindClaudeCode, KindCodex}

// Agent is one coding agent as a model: harness.Model and, through Turn,
// the decider's and the operator's turn function.
type Agent struct {
	Kind Kind
	// Path is the CLI; "" locates it (Locate).
	Path string
	// Model is the model the agent is asked for; "" is the agent's own
	// default. Effort is the reasoning effort when the agent takes one.
	Model, Effort string
	// Dir is where the CLI runs: an empty directory of its own, so no
	// project settings, CLAUDE.md or AGENTS.md leak into the request
	// (default: a directory under the temporary directory).
	Dir string
	// Timeout bounds one turn, the CLI's start included (default 5 min).
	Timeout time.Duration
	OnUsage func(transport.Usage)
}

// DefaultTimeout is a turn's ceiling when Agent.Timeout is unset: an
// agent starts in seconds and may think for a minute on a long transcript.
const DefaultTimeout = 5 * time.Minute

// Name is the log name: the agent, and the model when one is configured.
func (a Agent) Name() string {
	if a.Model == "" {
		return string(a.Kind)
	}
	return string(a.Kind) + "/" + a.Model
}

// invocation is one prepared CLI run: the program and its arguments, the
// bytes for its stdin, and the files it should write (-o and the like).
type invocation struct {
	program string
	args    []string
	stdin   []byte
}

// Turn runs the agent once on the request and returns its reply.
func (a Agent) Turn(ctx context.Context, req transport.TurnRequest) (transport.TurnReply, error) {
	if a.Kind != KindClaudeCode && a.Kind != KindCodex {
		return transport.TurnReply{}, fmt.Errorf("unknown coding agent %q", a.Kind)
	}
	path, err := Locate(a.Kind, a.Path)
	if err != nil {
		return transport.TurnReply{}, err
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	work, err := a.turnDir()
	if err != nil {
		return transport.TurnReply{}, err
	}
	defer os.RemoveAll(work)
	p, err := render(req)
	if err != nil {
		return transport.TurnReply{}, err
	}
	var raw string
	var usage transport.Usage
	switch a.Kind {
	case KindClaudeCode:
		raw, usage, err = a.claude(ctx, path, work, p)
	case KindCodex:
		raw, usage, err = a.codex(ctx, path, work, p)
	}
	if a.OnUsage != nil && (err == nil || usage != (transport.Usage{})) {
		a.OnUsage(usage)
	}
	if err != nil {
		return transport.TurnReply{Usage: usage}, err
	}
	reply, err := parseReply(raw, req.Tools)
	reply.Usage = usage
	return reply, err
}

// turnDir makes the turn's own empty working directory under Dir.
func (a Agent) turnDir() (string, error) {
	base := a.Dir
	if base == "" {
		base = filepath.Join(os.TempDir(), "aliceloop-agent")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, "turn-")
}

// run starts the invocation in dir with a hidden window, kills its
// process tree when ctx ends, and returns stdout and the stderr tail.
func run(ctx context.Context, dir string, inv invocation) (stdout []byte, stderr string, err error) {
	cmd := exec.CommandContext(ctx, inv.program, inv.args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(string(inv.stdin))
	cmd.Env = childEnv(os.Environ())
	prepare(cmd)
	var out, errb limitedBuffer
	out.limit, errb.limit = 8<<20, 64<<10
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	stderr = strings.TrimSpace(errb.String())
	if ctx.Err() != nil {
		return out.Bytes(), stderr, fmt.Errorf("%s did not answer in time: %w", filepath.Base(inv.program), ctx.Err())
	}
	return out.Bytes(), stderr, err
}

// childEnv is the environment the CLI gets: the process's own, without
// the markers of a Claude Code session, which would refuse a nested run.
func childEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT":
			continue
		}
		out = append(out, kv)
	}
	return out
}

// limitedBuffer keeps the first limit bytes of what is written to it.
type limitedBuffer struct {
	strings.Builder
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		if len(p) > room {
			b.Builder.Write(p[:room])
		} else {
			b.Builder.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte { return []byte(b.String()) }

// cliError is a failed run, with the stderr tail the user needs (a login
// prompt, a missing model), never the prompt.
func cliError(what string, err error, stderr string) error {
	msg := what
	if err != nil {
		msg += ": " + err.Error()
	}
	if stderr != "" {
		if len(stderr) > 600 {
			stderr = "…" + stderr[len(stderr)-600:]
		}
		msg += " (" + stderr + ")"
	}
	return errors.New(msg)
}

// callID is a fresh id for one call of a reply.
func callID() string {
	var b [4]byte
	rand.Read(b[:])
	return "call_" + hex.EncodeToString(b[:])
}

// writeJSON writes v to name in dir and returns the path.
func writeJSON(dir, name string, v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, b, 0o600)
}
