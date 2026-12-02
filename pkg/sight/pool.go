package sight

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Pool starts one detection service per model on first use and keeps it
// for a run: fights with the same detector share it, and Close ends them
// all.
type Pool struct {
	Python string
	// Root is where models named without a path are (default ModelsRoot).
	Root string
	// Log receives the services' stderr; default a service.log beside the
	// models.
	Log io.Writer

	mu       sync.Mutex
	services map[string]*Service
	logs     []io.Closer
	closed   bool
	start    func(context.Context, Options) (*Service, error) // tests replace it
}

// NewPool is a pool over the configured interpreter and the default root.
func NewPool(python string) *Pool { return &Pool{Python: python} }

// ModelsRoot is ~/.aliceloop/sight/models.
func ModelsRoot() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".aliceloop", "sight", "models")
	}
	return filepath.Join(home, ".aliceloop", "sight", "models")
}

// ModelPath is a model's file: a name under root (ModelsRoot when empty),
// or the file a path names.
func ModelPath(root, model string) string {
	if strings.ContainsAny(model, `/\`) || strings.HasSuffix(strings.ToLower(model), ".onnx") {
		return model
	}
	if root == "" {
		root = ModelsRoot()
	}
	return filepath.Join(root, model+".onnx")
}

// Client returns the running service of a model, starting it when needed.
func (p *Pool) Client(ctx context.Context, model string) (*Client, error) {
	if strings.TrimSpace(p.Python) == "" {
		return nil, ErrNoPython
	}
	path := ModelPath(p.Root, model)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, errors.New("sight: the pool is closed")
	}
	if s, ok := p.services[path]; ok {
		return s.Client, nil
	}
	log := p.Log
	if log == nil {
		if f, err := os.Create(filepath.Join(filepath.Dir(path), "service.log")); err == nil {
			p.logs = append(p.logs, f)
			log = f
		}
	}
	start := p.start
	if start == nil {
		start = Start
	}
	s, err := start(ctx, Options{Python: p.Python, Model: path, Log: log})
	if err != nil {
		return nil, err
	}
	if p.services == nil {
		p.services = map[string]*Service{}
	}
	p.services[path] = s
	return s.Client, nil
}

// Close ends every service the pool started.
func (p *Pool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, s := range p.services {
		s.Close()
	}
	p.services = nil
	for _, l := range p.logs {
		l.Close()
	}
	p.logs = nil
	return nil
}
