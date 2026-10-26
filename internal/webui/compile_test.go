package webui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestConsoleCompilesWithClarification(t *testing.T) {
	example, err := recipe.Load("../../examples/gacha_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	attach := t.TempDir()
	if err = os.WriteFile(filepath.Join(attach, "map.png"), []byte("SECRET-ATTACHMENT-BYTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(attach, planner.ManifestFile), []byte(`{"attachments":[{"name":"map","kind":"map","path":"map.png","description":"World map.","coverage":"All regions"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	assumption := planner.Assumption{Assumption: "Sprint is RMB.", Basis: planner.BasisInference, Reason: "The user chose RMB.", Verify: "Hold RMB while moving and watch stamina drop."}
	var answersSeen, manifestSeen string
	requests := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		json.Unmarshal(raw, &body)
		manifestSeen, _ = body.Messages[1]["content"].(string)
		if len(body.Messages) > 3 {
			answersSeen, _ = body.Messages[len(body.Messages)-1]["content"].(string)
		}
		requests++
		var reply []byte
		var err error
		if requests == 1 {
			reply, err = planner.StrictQuestions(raw, "Need the sprint key.", []clarify.Question{{ID: "sprint", Question: "Which key sprints?", Options: []clarify.Option{{Label: "Shift"}, {Label: "RMB"}}}})
		} else {
			reply, err = planner.StrictReply(raw, planner.Compilation{Recipe: example, Assumptions: []planner.Assumption{assumption}})
		}
		if err != nil {
			t.Error(err)
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(reply)}}}})
	}))
	defer model.Close()
	s := New(context.Background(), config.Config{BaseURL: model.URL, Model: "local", TimeoutSeconds: 5})
	defer s.Close()
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()
	post := func(path, body string, want int) {
		t.Helper()
		r, e := http.Post(httpServer.URL+path, "application/json", strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		if r.StatusCode != want {
			t.Fatalf("%s status %d", path, r.StatusCode)
		}
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	post("/api/compile", `{"prompt":""}`, 400)
	post("/api/compile", `{"prompt":"Daily task","use_base":true}`, 400)
	post("/api/answer", `{"round":1,"answers":[]}`, 409)
	post("/api/compile", `{"prompt":"Daily task","attach":"`+filepath.ToSlash(filepath.Join(attach, "missing"))+`"}`, 400)
	post("/api/compile", `{"prompt":"Daily task","attach":"`+filepath.ToSlash(attach)+`"}`, 202)
	post("/api/compile", `{"prompt":"Daily task"}`, 409)
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var event struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
		Clarify *struct {
			Round     int `json:"round"`
			Questions []struct {
				ID string `json:"id"`
			} `json:"questions"`
		} `json:"clarify"`
	}
	for event.Kind != "question" {
		if err := ws.ReadJSON(&event); err != nil {
			t.Fatal(err)
		}
	}
	if event.Clarify == nil || event.Clarify.Round != 1 || event.Clarify.Questions[0].ID != "sprint" || !strings.Contains(event.Message, "sprint key") {
		t.Fatalf("question event: %+v", event)
	}
	resp, err := http.Get(httpServer.URL + "/api/compile")
	if err != nil {
		t.Fatal(err)
	}
	var status struct {
		Running  bool            `json:"running"`
		Question json.RawMessage `json:"question"`
		Recipe   string          `json:"recipe"`
		Name     string          `json:"name"`
		Plan     []struct {
			Status string `json:"status"`
		} `json:"plan"`
		Assumptions []planner.Assumption `json:"assumptions"`
		Error       string               `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&status)
	resp.Body.Close()
	if !status.Running || !strings.Contains(string(status.Question), `"sprint"`) {
		t.Fatalf("pending status: %+v", status)
	}
	post("/api/answer", `{"round":2,"answers":[]}`, 409)
	post("/api/answer", `{"round":1,"answers":[{"id":"sprint","selected":["RMB"]}]}`, 200)
	for event.Kind != "compiled" {
		if err := ws.ReadJSON(&event); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.HasPrefix(event.Message, "Compiled gacha_daily") || !strings.Contains(event.Message, "1 assumptions") {
		t.Fatalf("compiled event: %+v", event)
	}
	if !strings.Contains(answersSeen, `"selected":["RMB"]`) {
		t.Fatalf("answers never reached the model: %s", answersSeen)
	}
	if !strings.Contains(manifestSeen, "map (map) ref: ") || strings.Contains(manifestSeen, "SECRET-ATTACHMENT-BYTES") {
		t.Fatalf("attachment manifest not sent as metadata: %s", manifestSeen)
	}
	resp, err = http.Get(httpServer.URL + "/api/compile")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&status)
	resp.Body.Close()
	if status.Running || status.Name != "gacha_daily" || !strings.Contains(status.Recipe, "name: gacha_daily") || len(status.Plan) != 3 || status.Plan[0].Status != "in_progress" || status.Plan[1].Status != "pending" || status.Error != "" || len(status.Assumptions) != 1 || status.Assumptions[0] != assumption {
		t.Fatalf("final status: %+v", status)
	}
	post("/api/recipe", status.Recipe, 200)
	post("/api/answer", `{"round":1,"answers":[]}`, 409)
}

func TestConsoleCompileRequiresPlannerAndCancels(t *testing.T) {
	s := New(context.Background(), config.Config{TimeoutSeconds: 1})
	defer s.Close()
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()
	r, err := http.Post(httpServer.URL+"/api/compile", "application/json", strings.NewReader(`{"prompt":"task"}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 400 {
		t.Fatalf("compile without a planner: %d", r.StatusCode)
	}
	blocked := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-blocked:
		case <-r.Context().Done():
		}
	}))
	defer model.Close()
	defer close(blocked)
	slow := New(context.Background(), config.Config{BaseURL: model.URL, Model: "local", TimeoutSeconds: 30})
	defer slow.Close()
	slowServer := httptest.NewServer(slow.Handler())
	defer slowServer.Close()
	r, err = http.Post(slowServer.URL+"/api/compile", "application/json", strings.NewReader(`{"prompt":"task"}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 202 {
		t.Fatalf("compile start: %d", r.StatusCode)
	}
	r, err = http.Post(slowServer.URL+"/api/compile/cancel", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get(slowServer.URL + "/api/compile")
		if err != nil {
			t.Fatal(err)
		}
		var status struct {
			Running bool   `json:"running"`
			Error   string `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()
		if !status.Running {
			if status.Error == "" {
				t.Fatal("cancelled compile reported no error")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("compile did not stop after cancel")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
