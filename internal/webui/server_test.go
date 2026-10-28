package webui

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestConsoleServesThePage(t *testing.T) {
	s := New(context.Background(), config.Config{})
	defer s.Close()
	r := httptest.NewRequest("GET", "http://127.0.0.1:7788/", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "aliceloop recipe check") {
		t.Fatalf("page: %d %q", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("no content security policy")
	}
}

func TestConsoleRejectsCrossOriginAndRebinding(t *testing.T) {
	s := New(context.Background(), config.Config{})
	defer s.Close()
	for _, tc := range []struct{ host, origin string }{{"attacker.example:7788", ""}, {"127.0.0.1:7788", "https://attacker.example"}} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:7788/", nil)
		r.Host = tc.host
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("cross-origin request accepted: %d", w.Code)
		}
	}
}
