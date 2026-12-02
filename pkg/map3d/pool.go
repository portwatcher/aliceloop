package map3d

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// Pool starts one model service per route map on first use and keeps it for
// a run: legs of the same map share it, and Close ends them all.
type Pool struct {
	Python string
	// Root is the maps root (default MapsRoot).
	Root string
	// Log receives the services' stderr; default a service.log in each
	// map's live directory.
	Log io.Writer

	mu       sync.Mutex
	services map[string]*Service
	logs     []io.Closer
	closed   bool
}

// NewPool is a pool over the configured interpreter and the default root.
func NewPool(python string) *Pool { return &Pool{Python: python} }

// Client returns the running service of map name, starting it when needed,
// and the map's directory.
func (p *Pool) Client(ctx context.Context, name string) (*Client, string, error) {
	dir, err := Dir(p.Root, name)
	if err != nil {
		return nil, "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, "", errors.New("map3d: the pool is closed")
	}
	if s, ok := p.services[name]; ok {
		return s.Client, dir, nil
	}
	log := p.Log
	if log == nil {
		if err := os.MkdirAll(filepath.Join(dir, "live"), 0o755); err != nil {
			return nil, "", err
		}
		f, err := os.Create(filepath.Join(dir, "live", "service.log"))
		if err != nil {
			return nil, "", err
		}
		p.logs = append(p.logs, f)
		log = f
	}
	s, err := Start(ctx, Options{Python: p.Python, MapDir: dir, Log: log})
	if err != nil {
		return nil, "", err
	}
	if p.services == nil {
		p.services = map[string]*Service{}
	}
	p.services[name] = s
	return s.Client, dir, nil
}

// Close stops every service the pool started.
func (p *Pool) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	var errs []error
	for _, s := range p.services {
		errs = append(errs, s.Close())
	}
	for _, l := range p.logs {
		errs = append(errs, l.Close())
	}
	p.services, p.logs = nil, nil
	return errors.Join(errs...)
}
