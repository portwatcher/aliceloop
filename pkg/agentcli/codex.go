package agentcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

// Codex, headless: `codex exec` reading the prompt (the system prompt,
// the protocol, the transcript) from stdin, the images as -i attachments
// to that first message, the read-only sandbox in an empty directory, no
// session file, the envelope as --output-schema, and the final message
// written to a file; --json gives the usage and the errors.

// codexEfforts are the model_reasoning_effort values Codex accepts.
var codexEfforts = map[string]bool{"minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}

func (a Agent) codex(ctx context.Context, path, dir string, p prompt) (string, transport.Usage, error) {
	schemaPath, err := writeJSON(dir, "schema.json", p.Schema)
	if err != nil {
		return "", transport.Usage{}, err
	}
	outPath := filepath.Join(dir, "reply.json")
	program, args := command(KindCodex, path)
	args = append(args, "exec", "--json", "--skip-git-repo-check", "--ephemeral", "--sandbox", "read-only", "--color", "never",
		"-C", dir, "--output-schema", schemaPath, "-o", outPath, "-c", `approval_policy="never"`)
	if a.Model != "" {
		args = append(args, "-m", a.Model)
	}
	if codexEfforts[a.Effort] {
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", a.Effort))
	}
	for i, img := range p.images() {
		ext := ".png"
		if strings.Contains(img.MediaType, "jpeg") || strings.Contains(img.MediaType, "jpg") {
			ext = ".jpg"
		}
		file := filepath.Join(dir, fmt.Sprintf("image-%d%s", i+1, ext))
		if err := os.WriteFile(file, img.Image, 0o600); err != nil {
			return "", transport.Usage{}, err
		}
		args = append(args, "-i", file)
	}
	args = append(args, "-")
	stdin := "# System\n" + p.System + "\n\n" + p.text()
	stdout, stderr, runErr := run(ctx, dir, invocation{program: program, args: args, stdin: []byte(stdin)})
	ev := codexEvents(stdout)
	usage := transport.Usage{InputTokens: ev.usage.InputTokens, OutputTokens: ev.usage.OutputTokens + ev.usage.ReasoningOutputTokens}
	usage.InputDetails.CachedTokens = ev.usage.CachedInputTokens
	final := ev.lastMessage
	if b, err := os.ReadFile(outPath); err == nil && strings.TrimSpace(string(b)) != "" {
		final = string(b)
	}
	switch {
	case ev.failure != "":
		return "", usage, cliError("codex run failed", nil, ev.failure)
	case runErr != nil && final == "":
		return "", usage, cliError("codex failed", runErr, stderr)
	case final == "":
		return "", usage, cliError("codex returned no message", nil, firstNonEmpty(stderr, shorten(string(stdout), 300)))
	}
	return final, usage, nil
}

// codexRun is what the --json events said.
type codexRun struct {
	lastMessage string
	failure     string
	usage       struct {
		InputTokens           int `json:"input_tokens"`
		CachedInputTokens     int `json:"cached_input_tokens"`
		OutputTokens          int `json:"output_tokens"`
		ReasoningOutputTokens int `json:"reasoning_output_tokens"`
	}
}

// codexEvents reads the JSONL stream: the last agent message, the turn's
// usage, and the first failure.
func codexEvents(stdout []byte) codexRun {
	var r codexRun
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if !bytes.HasPrefix(line, []byte("{")) {
			continue
		}
		var ev struct {
			Type    string          `json:"type"`
			Message string          `json:"message"`
			Usage   json.RawMessage `json:"usage"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "item.completed":
			if ev.Item.Type == "agent_message" && ev.Item.Text != "" {
				r.lastMessage = ev.Item.Text
			}
		case "turn.completed":
			if len(ev.Usage) > 0 {
				json.Unmarshal(ev.Usage, &r.usage)
			}
		case "turn.failed", "error":
			if r.failure == "" {
				r.failure = firstNonEmpty(ev.Error.Message, ev.Message, ev.Type)
			}
		}
	}
	return r
}
