package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"sync"
)

// ScriptStep is one scripted model reply: optional text and the calls.
type ScriptStep struct {
	Text  string
	Calls []ScriptCall
}

// ScriptCall is one scripted tool call; Args is marshalled to JSON.
type ScriptCall struct {
	Name string
	Args any
}

// ScriptServer is a loopback HTTP server that answers Responses and Chat
// Completions tool-use requests from a fixed script, for the dry run and
// offline tests. It picks each reply by the round number of the status
// message ("Round: N."), so a resumed build continues the script, and
// reports token counts derived from the request size, which the spend
// guard settles like real usage.
type ScriptServer struct {
	URL   string
	Steps []ScriptStep

	srv      *http.Server
	mu       sync.Mutex
	requests int
	bodies   [][]byte
}

var (
	roundPattern = regexp.MustCompile(`Round: (\d+)\.`)
	dataURL      = regexp.MustCompile(`data:image/[A-Za-z0-9+/=;,]+`)
)

// StartScript serves steps on 127.0.0.1 until Close.
func StartScript(steps []ScriptStep) (*ScriptServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &ScriptServer{URL: "http://" + ln.Addr().String() + "/v1", Steps: steps}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/responses", func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, false) })
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, true) })
	s.srv = &http.Server{Handler: mux}
	go s.srv.Serve(ln)
	return s, nil
}

// Close stops the server.
func (s *ScriptServer) Close() error { return s.srv.Shutdown(context.Background()) }

// Requests counts the requests served.
func (s *ScriptServer) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// LastBody is the body of the last request.
func (s *ScriptServer) LastBody() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.bodies) == 0 {
		return nil
	}
	return s.bodies[len(s.bodies)-1]
}

func (s *ScriptServer) serve(w http.ResponseWriter, r *http.Request, chat bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.requests++
	s.bodies = append(s.bodies, body)
	s.mu.Unlock()
	// The status message is the request's last user text.
	matches := roundPattern.FindAllSubmatch(body, -1)
	round := 0
	if len(matches) > 0 {
		round, _ = strconv.Atoi(string(matches[len(matches)-1][1]))
	}
	step := ScriptStep{Text: "The script has no step for this round."}
	if round >= 1 && round <= len(s.Steps) {
		step = s.Steps[round-1]
	}
	// Images count 1000 tokens each, inside the guard's per-image bound;
	// the rest is a quarter token per byte, inside its byte bound.
	images := len(dataURL.FindAll(body, -1))
	input, output := len(dataURL.ReplaceAll(body, nil))/4+64+1000*images, 32
	type call struct{ id, name, args string }
	var calls []call
	for i, c := range step.Calls {
		args, err := json.Marshal(c.Args)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		calls = append(calls, call{fmt.Sprintf("call_r%d_%d", round, i+1), c.Name, string(args)})
		output += len(args)/3 + 16
	}
	output += len(step.Text) / 3
	w.Header().Set("Content-Type", "application/json")
	if chat {
		var toolCalls []any
		for _, c := range calls {
			toolCalls = append(toolCalls, map[string]any{"id": c.id, "type": "function", "function": map[string]string{"name": c.name, "arguments": c.args}})
		}
		msg := map[string]any{"role": "assistant", "content": step.Text}
		if len(toolCalls) > 0 {
			msg["tool_calls"] = toolCalls
		}
		json.NewEncoder(w).Encode(map[string]any{"usage": map[string]int{"prompt_tokens": input, "completion_tokens": output},
			"choices": []any{map[string]any{"finish_reason": "tool_calls", "message": msg}}})
		return
	}
	items := []any{}
	if step.Text != "" {
		items = append(items, map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": step.Text}}})
	}
	for _, c := range calls {
		items = append(items, map[string]string{"type": "function_call", "call_id": c.id, "name": c.name, "arguments": c.args})
	}
	json.NewEncoder(w).Encode(map[string]any{"status": "completed", "usage": map[string]int{"input_tokens": input, "output_tokens": output}, "output": items})
}
