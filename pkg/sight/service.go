package sight

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed server.py
var serverPy []byte

// ServerScript is the embedded service, for a caller that runs it itself.
func ServerScript() []byte { return append([]byte(nil), serverPy...) }

// Options start a service.
type Options struct {
	// Python is the interpreter (config model_python).
	Python string
	// Model is the detector, an ONNX file.
	Model string
	// Provider is onnxruntime's execution provider: auto (the default),
	// cuda, tensorrt, dml, coreml or cpu.
	Provider string
	// Dir is where the script is written (default ~/.aliceloop/sight).
	Dir string
	// Log receives the service's stderr (model loading, warnings).
	Log io.Writer
	// ReadyTimeout bounds loading the model (default 2 minutes; TensorRT
	// builds its engine on the first start and needs more).
	ReadyTimeout time.Duration
	// command builds the process; tests replace it.
	command func(ctx context.Context, name string, args ...string) *exec.Cmd
}

// Service is a started detection service process.
type Service struct {
	*Client
	cmd  *exec.Cmd
	done chan struct{}
	once sync.Once
	err  error
}

// Start writes the embedded script, starts it with the configured
// interpreter and waits for its ready line. The process ends with Close
// only, not with ctx, which bounds the wait.
func Start(ctx context.Context, o Options) (*Service, error) {
	if strings.TrimSpace(o.Python) == "" {
		return nil, ErrNoPython
	}
	if _, err := os.Stat(o.Model); err != nil {
		return nil, fmt.Errorf("sight: the detector's model: %w", err)
	}
	script, err := writeScript(o.Dir)
	if err != nil {
		return nil, err
	}
	if o.ReadyTimeout <= 0 {
		o.ReadyTimeout = 2 * time.Minute
	}
	command := o.command
	if command == nil {
		command = exec.CommandContext
	}
	args := []string{"-I", script, "--model", o.Model, "--port", "0"}
	if o.Provider != "" {
		args = append(args, "--provider", o.Provider)
	}
	// ctx bounds the wait for the ready line only: the process lives until
	// Close, so a caller whose context ends (one fight of a run) does not
	// take the service from the next.
	cmd := command(context.WithoutCancel(ctx), o.Python, args...)
	cmd.Stderr = o.Log
	if cmd.Stderr == nil {
		cmd.Stderr = io.Discard
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	prepare(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sight: start %s: %w", o.Python, err)
	}
	s := &Service{cmd: cmd, done: make(chan struct{})}
	go func() { s.err = cmd.Wait(); close(s.done) }()
	type readyLine struct {
		Health
		Ready bool `json:"ready"`
	}
	ready := make(chan readyLine, 1)
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var h readyLine
			if json.Unmarshal(sc.Bytes(), &h) == nil && h.Ready {
				ready <- h
				_, _ = io.Copy(io.Discard, out)
				return
			}
		}
		ready <- readyLine{}
	}()
	var h readyLine
	select {
	case h = <-ready:
		if !h.Ready {
			err = errors.New("sight: the service exited before it was ready (see its log)")
		}
	case <-time.After(o.ReadyTimeout):
		err = fmt.Errorf("sight: the service was not ready within %s", o.ReadyTimeout)
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err == nil && (h.Port <= 0 || h.Input[0] <= 0 || h.Input[1] <= 0) {
		err = errors.New("sight: the service reported no port or no input size")
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	s.Client = NewClient(fmt.Sprintf("http://127.0.0.1:%d", h.Port))
	s.Client.Health = h.Health
	return s, nil
}

// Close stops the process and waits for it.
func (s *Service) Close() error {
	s.once.Do(func() {
		_ = killTree(s.cmd)
		select {
		case <-s.done:
		case <-time.After(10 * time.Second):
		}
	})
	return nil
}

// writeScript puts server.py under dir, rewriting it only when it changed,
// and returns its path.
func writeScript(dir string) (string, error) {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".aliceloop", "sight")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256(serverPy)
	path := filepath.Join(dir, "server-"+hex.EncodeToString(sum[:4])+".py")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, serverPy) {
		return path, nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, serverPy, 0o644); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}
