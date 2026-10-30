package agentcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

// Claude Code, headless: `claude -p` with the conversation as one
// stream-json user message on stdin (text blocks and inline image blocks),
// the system prompt from a file, every built-in tool and MCP server off,
// no session saved, and the envelope as --json-schema; the reply is the
// result event's structured_output. The subscription login is used as it
// is for an interactive session (--bare would not use it).

// claudeEfforts are the --effort values Claude Code accepts.
var claudeEfforts = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}

func (a Agent) claude(ctx context.Context, path, dir string, p prompt) (string, transport.Usage, error) {
	sysPath, err := writeText(dir, "system.md", p.System)
	if err != nil {
		return "", transport.Usage{}, err
	}
	program, args := command(KindClaudeCode, path)
	args = append(args, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--system-prompt-file", sysPath, "--json-schema", string(p.Schema),
		"--tools", "", "--strict-mcp-config", "--no-session-persistence", "--max-turns", "4")
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	if claudeEfforts[a.Effort] {
		args = append(args, "--effort", a.Effort)
	}
	content := make([]any, 0, len(p.Parts))
	for _, x := range p.Parts {
		if len(x.Image) > 0 {
			content = append(content, map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": x.MediaType, "data": base64.StdEncoding.EncodeToString(x.Image)}})
			continue
		}
		content = append(content, map[string]string{"type": "text", "text": x.Text})
	}
	line, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}, "parent_tool_use_id": nil})
	if err != nil {
		return "", transport.Usage{}, err
	}
	stdout, stderr, runErr := run(ctx, dir, invocation{program: program, args: args, stdin: append(line, '\n')})
	result, found := claudeResult(stdout)
	usage := transport.Usage{InputTokens: result.Usage.InputTokens + result.Usage.CacheRead + result.Usage.CacheCreation, OutputTokens: result.Usage.OutputTokens}
	usage.InputDetails.CachedTokens = result.Usage.CacheRead
	usage.InputDetails.CacheWriteTokens = result.Usage.CacheCreation
	switch {
	case !found && runErr != nil:
		return "", usage, cliError("claude failed", runErr, stderr)
	case !found:
		return "", usage, cliError("claude returned no result", nil, firstNonEmpty(stderr, shorten(string(stdout), 300)))
	case result.IsError || (result.Subtype != "" && result.Subtype != "success"):
		what := "claude run failed"
		if result.Subtype != "" && result.Subtype != "success" {
			what += " (" + result.Subtype + ")"
		}
		return "", usage, cliError(what, nil, firstNonEmpty(result.Result, stderr))
	}
	if len(result.StructuredOutput) > 0 && string(result.StructuredOutput) != "null" {
		return string(result.StructuredOutput), usage, nil
	}
	return result.Result, usage, nil
}

// claudeResultEvent is the result line of stream-json output.
type claudeResultEvent struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	Usage            struct {
		InputTokens   int `json:"input_tokens"`
		OutputTokens  int `json:"output_tokens"`
		CacheRead     int `json:"cache_read_input_tokens"`
		CacheCreation int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// claudeResult finds the result event among the output lines.
func claudeResult(stdout []byte) (claudeResultEvent, bool) {
	var found claudeResultEvent
	ok := false
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if !bytes.HasPrefix(line, []byte("{")) {
			continue
		}
		var ev claudeResultEvent
		if json.Unmarshal(line, &ev) == nil && ev.Type == "result" {
			found, ok = ev, true
		}
	}
	return found, ok
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// writeText writes s to name in dir and returns the path.
func writeText(dir, name, s string) (string, error) {
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, []byte(s), 0o600)
}
