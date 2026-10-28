// Package webui serves the local console. It is a stub for now: one static
// page that points to the CLI, behind the loopback and same-origin rules
// every console route keeps. The Run, Library and Build pages replace it.
package webui

import (
	"context"
	"embed"
	"io/fs"
	"net"
	"net/http"
	"net/url"

	"github.com/portwatcher/aliceloop/pkg/config"
)

//go:embed static/*
var assets embed.FS

type Server struct {
	Config config.Config
	ctx    context.Context
	stop   context.CancelFunc
}

func New(ctx context.Context, c config.Config) *Server {
	ctx, cancel := context.WithCancel(ctx)
	return &Server{Config: c, ctx: ctx, stop: cancel}
}

func (s *Server) Close() { s.stop() }

// Handler serves the console. Requests must name a loopback host, so a DNS
// rebinding page cannot reach it, and a browser-sent Origin must be this
// console's own.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("/", http.FileServer(http.FS(static)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, e := net.SplitHostPort(host); e == nil {
			host = h
		}
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "loopback host required", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Host != r.Host || u.Scheme != "http" {
				http.Error(w, "same-origin request required", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}
