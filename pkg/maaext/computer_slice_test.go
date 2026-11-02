package maaext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	"github.com/portwatcher/aliceloop/pkg/operator"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// This controller records what the real Maa runtime delivers. It is a
// synthetic CAPTCHA surface, not evidence of success in a game or a paid LLM.
type captchaController struct {
	maa.BlankController
	mu       sync.Mutex
	inputs   []string
	captures int
}

func (c *captchaController) Screencap() (image.Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.captures++
	return image.NewRGBA(image.Rect(0, 0, 1600, 900)), true
}
func (c *captchaController) note(s string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inputs = append(c.inputs, s)
	return true
}
func (c *captchaController) Click(x, y int32) bool { return c.note(fmt.Sprintf("click %d,%d", x, y)) }
func (c *captchaController) Swipe(x, y, x2, y2, ms int32) bool {
	return c.note(fmt.Sprintf("drag %d,%d %d,%d %d", x, y, x2, y2, ms))
}
func (c *captchaController) InputText(text string) bool { return c.note("text " + text) }
func (c *captchaController) ClickKey(key int32) bool    { return c.note(fmt.Sprintf("key %d", key)) }

// Owns the native boundary risk: JSON model calls -> AliceResolve -> direct
// Maa Swipe/InputText/ClickKey actions -> the connected controller callbacks.
func TestComputerCaptchaActionsThroughMaa(t *testing.T) {
	rt := DefaultRuntime()
	rt.LogDir = t.TempDir()
	if lib := os.Getenv("ALICELOOP_MAA_TEST_LIB"); lib != "" {
		rt.LibraryPath = lib
	}
	if err := rt.Load(); err != nil {
		if errors.Is(err, ErrUnavailable) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	var actions []operator.Action
	if err := json.Unmarshal([]byte(`[
		{"action":"zoom","x":100,"y":50,"width":200,"height":100},
		{"action":"drag","x":20,"y":10,"x2":150,"y2":40,"duration_ms":650},
		{"action":"click","x":100,"y":200},
		{"action":"type","text":"0aB39Z"},
		{"action":"key","key":"ENTER"},
		{"action":"done"},{"action":"done"}]`), &actions); err != nil {
		t.Fatal(err)
	}
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls >= len(actions) {
			http.Error(w, "unexpected extra call", 500)
			return
		}
		args, _ := json.Marshal(actions[calls])
		calls++
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"tool_calls": []any{map[string]any{"id": "act", "function": map[string]any{"name": "act", "arguments": string(args)}}}}}}})
	}))
	defer server.Close()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "pipeline"), 0700); err != nil {
		t.Fatal(err)
	}
	pipeline := `{"Blocked":{"recognition":"DirectHit","action":{"type":"Custom","param":{"custom_action":"AliceResolve","custom_action_param":{"kind":"captcha"}}},"pre_delay":0,"post_delay":0}}`
	if err := os.WriteFile(filepath.Join(dir, "pipeline", "captcha.json"), []byte(pipeline), 0600); err != nil {
		t.Fatal(err)
	}
	computer := resolver.Computer{Operator: operator.LLM{BaseURL: server.URL, Model: "fixture"}, MaxWidth: 800, Settle: time.Nanosecond}
	controller := &captchaController{}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: controller,
		Components: &Components{Resolvers: resolver.Chain{Resolvers: []resolver.Resolver{computer}, Last: resolver.Stop{}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := s.Run(ctx, "Blocked"); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	defer controller.mu.Unlock()
	want := []string{"drag 220,110 350,140 650", "click 200,400", "text 0aB39Z", "key 13"}
	if !reflect.DeepEqual(controller.inputs, want) || calls != len(actions) || controller.captures < 6 {
		t.Fatalf("inputs %v; calls %d; captures %d", controller.inputs, calls, controller.captures)
	}
}
