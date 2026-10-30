package agentcli

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

// The tests run the real process path against this test binary as the
// CLI: TestMain plays Claude Code or Codex when ALICELOOP_FAKE_AGENT is
// set, checks the arguments and stdin it got, and answers as the real
// one does (a stream-json result event, or Codex's JSONL plus the -o file).

func TestMain(m *testing.M) {
	switch os.Getenv("ALICELOOP_FAKE_AGENT") {
	case "claude":
		os.Exit(fakeClaude())
	case "codex":
		os.Exit(fakeCodex())
	}
	os.Exit(m.Run())
}

func fail(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	return 3
}

func argValue(name string) string {
	for i, a := range os.Args {
		if a == name && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return ""
}

func hasArg(name string) bool {
	for _, a := range os.Args {
		if a == name {
			return true
		}
	}
	return false
}

// fakeClaude answers like `claude -p --input-format stream-json
// --output-format stream-json`: it reads the one user message, and its
// result carries the usage and the structured output.
func fakeClaude() int {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("2.1.309 (Claude Code)")
		return 0
	}
	if !hasArg("-p") || argValue("--input-format") != "stream-json" || argValue("--output-format") != "stream-json" || argValue("--tools") != "" || !hasArg("--no-session-persistence") {
		return fail("missing headless flags: %v", os.Args)
	}
	if os.Getenv("CLAUDECODE") != "" {
		return fail("nested-session marker not stripped")
	}
	sys, err := os.ReadFile(argValue("--system-prompt-file"))
	if err != nil || !strings.Contains(string(sys), "### noop") || !strings.Contains(string(sys), "Connection test system") {
		return fail("system prompt file: %v %q", err, sys)
	}
	var schema map[string]any
	if json.Unmarshal([]byte(argValue("--json-schema")), &schema) != nil || schema["type"] != "object" {
		return fail("schema: %s", argValue("--json-schema"))
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	var msg struct {
		Type    string `json:"type"`
		Message struct {
			Content []map[string]any `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(line), &msg) != nil || msg.Type != "user" {
		return fail("stdin: %q", line)
	}
	images, text := 0, ""
	for _, block := range msg.Message.Content {
		if block["type"] == "image" {
			images++
		} else {
			text += block["text"].(string)
		}
	}
	if images != 1 || !strings.Contains(text, "[result call_a1]") || !strings.Contains(text, "## Transcript") {
		return fail("content: images %d text %q", images, text)
	}
	reply := map[string]any{"text": "model " + argValue("--model") + " effort " + argValue("--effort"), "calls": []any{map[string]any{"name": "noop", "arguments": `{"n":1}`}}}
	fmt.Println(`{"type":"system","subtype":"init","session_id":"s1"}`)
	out, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "(text)", "structured_output": reply,
		"usage": map[string]int{"input_tokens": 10, "output_tokens": 5, "cache_read_input_tokens": 100, "cache_creation_input_tokens": 20}, "total_cost_usd": 0.01})
	fmt.Println(string(out))
	return 0
}

// fakeCodex answers like `codex exec --json`: the prompt arrives on
// stdin, the images as -i files, and the final message goes to -o.
func fakeCodex() int {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("codex-cli 0.120.0")
		return 0
	}
	if len(os.Args) < 2 || os.Args[1] != "exec" || !hasArg("--json") || !hasArg("--skip-git-repo-check") || argValue("--sandbox") != "read-only" || os.Args[len(os.Args)-1] != "-" {
		return fail("missing exec flags: %v", os.Args)
	}
	var schema map[string]any
	if b, err := os.ReadFile(argValue("--output-schema")); err != nil || json.Unmarshal(b, &schema) != nil {
		return fail("schema file")
	}
	prompt, _ := os.ReadFile("/dev/stdin")
	if len(prompt) == 0 {
		b, _ := readAll(os.Stdin)
		prompt = b
	}
	text := string(prompt)
	if !strings.Contains(text, "# System") || !strings.Contains(text, "### noop") || !strings.Contains(text, "(attached as image 1)") {
		return fail("prompt: %q", text)
	}
	if st, err := os.Stat(argValue("-i")); err != nil || st.Size() == 0 {
		return fail("image file: %v", err)
	}
	replyBytes, _ := json.Marshal(map[string]any{"text": "model " + argValue("-m") + " effort " + strings.Join(configValues(), ","), "calls": []any{map[string]any{"name": "noop", "arguments": `{"n":2}`}}})
	reply := string(replyBytes)
	fmt.Println(`{"type":"thread.started","thread_id":"t1"}`)
	fmt.Println(`{"type":"turn.started"}`)
	fmt.Printf("{\"type\":\"item.completed\",\"item\":{\"id\":\"i1\",\"type\":\"agent_message\",\"text\":%q}}\n", reply)
	fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":30,"cached_input_tokens":12,"output_tokens":7,"reasoning_output_tokens":3}}`)
	if err := os.WriteFile(argValue("-o"), []byte(reply), 0o600); err != nil {
		return fail("write -o: %v", err)
	}
	return 0
}

func configValues() []string {
	var out []string
	for i, a := range os.Args {
		if a == "-c" && i+1 < len(os.Args) {
			out = append(out, os.Args[i+1])
		}
	}
	return out
}

func readAll(f *os.File) ([]byte, error) {
	var out []byte
	buf := make([]byte, 4096)
	for {
		n, err := f.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			return out, nil
		}
	}
}

// png is a 1x1 PNG.
var png = func() string {
	b, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
}()

func request() transport.TurnRequest {
	return transport.TurnRequest{System: "Connection test system.",
		Messages: []transport.TurnMessage{
			{Role: "user", Text: "Start."},
			{Role: "assistant", Text: "Calling.", Calls: []transport.ToolCall{{ID: "call_a1", Name: "noop", Arguments: `{}`}}},
			{Role: "tool", CallID: "call_a1", Text: `{"ok":true}`},
			{Role: "user", Text: "Images from round 1:", Images: []transport.TurnImage{{Label: "img-0001", DataURL: png}}},
		},
		Tools:           []transport.FunctionTool{{Name: "noop", Description: "Does nothing.", Parameters: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}`)}},
		MaxOutputTokens: 400}
}

func fakeAgent(t *testing.T, kind Kind) Agent {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALICELOOP_FAKE_AGENT", strings.TrimPrefix(string(kind), "claude_"))
	if kind == KindClaudeCode {
		t.Setenv("ALICELOOP_FAKE_AGENT", "claude")
	}
	t.Setenv("CLAUDECODE", "1")
	return Agent{Kind: kind, Path: exe, Model: "test-model", Effort: "low", Dir: t.TempDir(), Timeout: 30 * time.Second}
}

func TestClaudeCodeTurnRendersAndParses(t *testing.T) {
	var usage transport.Usage
	a := fakeAgent(t, KindClaudeCode)
	a.OnUsage = func(u transport.Usage) { usage = u }
	reply, err := a.Turn(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if reply.Text != "model test-model effort low" || len(reply.Calls) != 1 || reply.Calls[0].Name != "noop" || reply.Calls[0].Arguments != `{"n":1}` || !strings.HasPrefix(reply.Calls[0].ID, "call_") {
		t.Fatalf("reply %+v", reply)
	}
	if usage.InputTokens != 130 || usage.OutputTokens != 5 || usage.InputDetails.CachedTokens != 100 || reply.Usage != usage {
		t.Fatalf("usage %+v", usage)
	}
	if a.Name() != "claude_code/test-model" {
		t.Fatal(a.Name())
	}
	if entries, _ := os.ReadDir(a.Dir); len(entries) != 0 {
		t.Fatalf("turn directory not removed: %v", entries)
	}
}

func TestCodexTurnRendersAndParses(t *testing.T) {
	a := fakeAgent(t, KindCodex)
	reply, err := a.Turn(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if reply.Text != `model test-model effort approval_policy="never",model_reasoning_effort="low"` || len(reply.Calls) != 1 || reply.Calls[0].Arguments != `{"n":2}` {
		t.Fatalf("reply %+v", reply)
	}
	if reply.Usage.InputTokens != 30 || reply.Usage.OutputTokens != 10 || reply.Usage.InputDetails.CachedTokens != 12 {
		t.Fatalf("usage %+v", reply.Usage)
	}
}

func TestDetectReportsVersionAndLogin(t *testing.T) {
	a := fakeAgent(t, KindCodex)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CODEX_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	s := Detect(context.Background(), KindCodex, a.Path)
	if s.Error != "" || s.Version != "codex-cli 0.120.0" || s.SignedIn != "no" || s.Path != a.Path {
		t.Fatalf("%+v", s)
	}
	os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "auth.json"), []byte("{}"), 0o600)
	if s := Detect(context.Background(), KindCodex, a.Path); s.SignedIn != "yes" {
		t.Fatalf("%+v", s)
	}
	if s := Detect(context.Background(), KindClaudeCode, filepath.Join(t.TempDir(), "absent")); s.Error == "" || s.Path != "" {
		t.Fatalf("%+v", s)
	}
	// Claude Code's login: its file, and whether the token's time is past.
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("ANTHROPIC_API_KEY", "")
	creds := filepath.Join(dir, ".credentials.json")
	for file, want := range map[string]string{"": "no", `{"claudeAiOauth":{"expiresAt":1}}`: "expired", `{"claudeAiOauth":{"expiresAt":4102444800000}}`: "yes", `{}`: "unknown"} {
		if file == "" {
			os.Remove(creds)
		} else {
			os.WriteFile(creds, []byte(file), 0o600)
		}
		if got := signedIn(KindClaudeCode); got != want && !(file == "" && runtime.GOOS == "darwin") {
			t.Fatalf("%s: %s, want %s", file, got, want)
		}
	}
}

func TestParseReplyAcceptsFencesAndRefusesUnknownFunctions(t *testing.T) {
	tools := request().Tools
	r, err := parseReply("```json\n{\"text\":\"hi\",\"calls\":[{\"name\":\"noop\",\"arguments\":{\"n\":3}}]}\n```", tools)
	if err != nil || r.Text != "hi" || r.Calls[0].Arguments != `{"n":3}` {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := parseReply(`{"text":"","calls":[{"name":"rm","arguments":"{}"}]}`, tools); err == nil {
		t.Fatal("unknown function accepted")
	}
	if _, err := parseReply("I cannot do that.", tools); err == nil {
		t.Fatal("prose accepted")
	}
	if string(envelopeSchema(nil)) != `{"type":"object","properties":{"text":{"type":"string","description":"what you say this turn; may be empty"}},"required":["text"],"additionalProperties":false}` {
		t.Fatal(string(envelopeSchema(nil)))
	}
}

func TestCommandResolvesNpmShims(t *testing.T) {
	dir := t.TempDir()
	shim := filepath.Join(dir, "claude.cmd")
	os.WriteFile(shim, []byte("@echo off\n"), 0o700)
	if p, args := command(KindClaudeCode, shim); p != shim || args != nil {
		t.Fatalf("shim without a package ran as %s %v", p, args)
	}
	entry := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
	os.MkdirAll(filepath.Dir(entry), 0o700)
	os.WriteFile(entry, []byte("//"), 0o600)
	node := filepath.Join(dir, "node.exe")
	os.WriteFile(node, []byte(""), 0o700)
	if p, args := command(KindClaudeCode, shim); p != node || len(args) != 1 || args[0] != entry {
		t.Fatalf("%s %v", p, args)
	}
	if p, _ := command(KindCodex, filepath.Join(dir, "codex")); p != filepath.Join(dir, "codex") {
		t.Fatal(p)
	}
	if runtime.GOOS == "windows" {
		if _, err := Locate(KindCodex, filepath.Join(dir, "missing.exe")); err == nil {
			t.Fatal("missing agent_path accepted")
		}
	}
	// A desktop app's bundled CLI under versioned directories: the newest file wins.
	old := filepath.Join(dir, "bin", "aaaa", "codex.exe")
	fresh := filepath.Join(dir, "bin", "0000", "codex.exe")
	for _, p := range []string{old, fresh} {
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte(""), 0o700)
	}
	os.Chtimes(old, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	if got := newest(filepath.Join(dir, "bin", "*", "codex.exe")); len(got) != 2 || got[0] != fresh {
		t.Fatalf("newest %v", got)
	}
}

func TestTurnTimesOut(t *testing.T) {
	a := fakeAgent(t, KindClaudeCode)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Turn(ctx, request()); err == nil || !strings.Contains(err.Error(), "did not answer in time") {
		t.Fatalf("err %v", err)
	}
}
