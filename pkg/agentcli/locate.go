package agentcli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Where the agents are found, and what a status check can tell without
// a request: the CLI, its version, and whether a login is on disk.

// binary is the CLI's command name.
func binary(kind Kind) string {
	if kind == KindCodex {
		return "codex"
	}
	return "claude"
}

// Install is how to get the CLI, for an error or the Settings page.
func Install(kind Kind) string {
	if kind == KindCodex {
		return "npm install -g @openai/codex, then codex login"
	}
	return "npm install -g @anthropic-ai/claude-code (or the native installer), then claude login"
}

// Locate finds the CLI: the configured path (~ expanded), else the
// command on PATH, else the usual install locations.
func Locate(kind Kind, configured string) (string, error) {
	if configured != "" {
		path := expandHome(configured)
		if !strings.ContainsAny(path, `/\`) {
			if found, err := exec.LookPath(path); err == nil {
				return found, nil
			}
		}
		if st, err := os.Stat(path); err != nil || st.IsDir() {
			return "", fmt.Errorf("agent_path %s: not a file", configured)
		}
		return path, nil
	}
	if found, err := exec.LookPath(binary(kind)); err == nil {
		return found, nil
	}
	for _, candidate := range candidates(kind) {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s is not installed or not on PATH: %s; or set agent_path", binary(kind), Install(kind))
}

// candidates are the install locations tried after PATH: the native
// installers', npm's, Homebrew's, and on Windows the CLI the Claude and
// Codex desktop apps bundle (under versioned directories; the newest wins).
func candidates(kind Kind) []string {
	home, _ := os.UserHomeDir()
	name := binary(kind)
	var out []string
	if runtime.GOOS == "windows" {
		out = append(out, filepath.Join(home, ".local", "bin", name+".exe"), filepath.Join(os.Getenv("APPDATA"), "npm", name+".cmd"))
		local := os.Getenv("LOCALAPPDATA")
		if kind == KindClaudeCode {
			out = append(out, filepath.Join(home, ".claude", "local", "claude.exe"))
			out = append(out, newest(filepath.Join(local, "Claude-Data", "*", "claude-code", "*", "*", "claude.exe"))...)
		} else {
			out = append(out, newest(filepath.Join(local, "OpenAI", "Codex", "bin", "*", "codex.exe"))...)
		}
		return out
	}
	out = append(out, filepath.Join(home, ".local", "bin", name), "/usr/local/bin/"+name, "/opt/homebrew/bin/"+name)
	if kind == KindClaudeCode {
		out = append(out, filepath.Join(home, ".claude", "local", "claude"))
	} else {
		out = append(out, filepath.Join(home, ".codex", "bin", "codex"))
	}
	return out
}

// newest is the glob's matches, the newest file first, so a bundled CLI
// under versioned directories resolves to the latest version.
func newest(pattern string) []string {
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return nil
	}
	sort.Slice(matches, func(i, j int) bool {
		a, aerr := os.Stat(matches[i])
		b, berr := os.Stat(matches[j])
		if aerr != nil || berr != nil {
			return matches[i] > matches[j]
		}
		return a.ModTime().After(b.ModTime())
	})
	return matches
}

// command is the program to start for the CLI at path and its leading
// arguments. An npm shim (claude.cmd, codex.cmd) is run through node on
// the package's entry script, so no cmd.exe sits between AliceLoop and
// the agent to mangle the arguments; any other path runs as it is.
func command(kind Kind, path string) (string, []string) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".cmd" && ext != ".bat" {
		return path, nil
	}
	dir := filepath.Dir(path)
	entry := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
	if kind == KindCodex {
		entry = filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	}
	if _, err := os.Stat(entry); err != nil {
		return path, nil
	}
	node := filepath.Join(dir, "node.exe")
	if _, err := os.Stat(node); err != nil {
		if found, lerr := exec.LookPath("node"); lerr == nil {
			node = found
		} else {
			return path, nil
		}
	}
	return node, []string{entry}
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

// Status is what Detect found: the CLI, its version, and whether a
// login is on disk ("yes", "no" or "unknown", where the login lives in a
// keychain this check does not read). It never calls the model.
type Status struct {
	Kind     Kind   `json:"kind"`
	Path     string `json:"path,omitempty"`
	Version  string `json:"version,omitempty"`
	SignedIn string `json:"signed_in"`
	Install  string `json:"install"`
	Error    string `json:"error,omitempty"`
}

// Detect locates the CLI, asks it for its version (at most 20 s) and
// looks for its login.
func Detect(ctx context.Context, kind Kind, configured string) Status {
	s := Status{Kind: kind, SignedIn: signedIn(kind), Install: Install(kind)}
	path, err := Locate(kind, configured)
	if err != nil {
		s.Error = err.Error()
		return s
	}
	s.Path = path
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	program, args := command(kind, path)
	out, stderr, err := run(ctx, "", invocation{program: program, args: append(args, "--version")})
	if err != nil {
		s.Error = cliError("version check failed", err, stderr).Error()
		return s
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	s.Version = strings.TrimSpace(first)
	return s
}

// SignedIn is the login check alone ("yes", "no", "expired" or
// "unknown"), without starting the CLI.
func SignedIn(kind Kind) string { return signedIn(kind) }

// signedIn looks for the agent's login where its CLI keeps it: Claude
// Code in ~/.claude/.credentials.json (a keychain on macOS, which is
// "unknown" here), Codex in ~/.codex/auth.json; an API key in the
// environment counts as a login too.
func signedIn(kind Kind) string {
	home, _ := os.UserHomeDir()
	if kind == KindCodex {
		dir := os.Getenv("CODEX_HOME")
		if dir == "" {
			dir = filepath.Join(home, ".codex")
		}
		if exists(filepath.Join(dir, "auth.json")) || os.Getenv("CODEX_API_KEY") != "" || os.Getenv("OPENAI_API_KEY") != "" {
			return "yes"
		}
		return "no"
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home, ".claude")
	}
	switch {
	case os.Getenv("ANTHROPIC_API_KEY") != "":
		return "yes"
	case exists(filepath.Join(dir, ".credentials.json")):
		return claudeCredentials(filepath.Join(dir, ".credentials.json"))
	case runtime.GOOS == "darwin":
		return "unknown"
	}
	return "no"
}

// claudeCredentials reads only the expiry of Claude Code's OAuth login:
// "expired" when the access token's time is past (the CLI may still
// refresh it; `claude login` is the fix when it cannot), "yes" when it is
// ahead, "unknown" when the file has no such time.
func claudeCredentials(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "unknown"
	}
	var creds struct {
		OAuth struct {
			ExpiresAt int64 `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(b, &creds) != nil || creds.OAuth.ExpiresAt == 0 {
		return "unknown"
	}
	if time.UnixMilli(creds.OAuth.ExpiresAt).Before(time.Now()) {
		return "expired"
	}
	return "yes"
}

func exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
