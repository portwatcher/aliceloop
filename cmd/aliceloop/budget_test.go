package main

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/internal/webui"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

func TestBudgetFlagsAndLedgerFailure(t *testing.T) {
	for _, value := range []string{"0", "-1", "NaN", "+Inf"} {
		t.Run(value, func(t *testing.T) {
			c := config.Config{BudgetUSD: 18}
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			spendFlags(fs, &c)
			if err := fs.Parse([]string{"--budget-usd", value}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := spendingContext(context.Background(), fs, c); err == nil {
				t.Fatalf("accepted budget %s", value)
			}
		})
	}
	t.Run("unreadable ledger", func(t *testing.T) {
		c := config.Config{BudgetUSD: 18, SpendLedger: t.TempDir()}
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		spendFlags(fs, &c)
		if _, _, err := spendingContext(context.Background(), fs, c); err == nil {
			t.Fatal("accepted a directory as a ledger")
		}
	})
	t.Run("home expansion and cap persistence", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		c := config.Config{BudgetUSD: 20}
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		spendFlags(fs, &c)
		if err := fs.Parse([]string{"--budget-usd", "18", "--spend-ledger", "~/job.json"}); err != nil {
			t.Fatal(err)
		}
		_, report, err := spendingContext(context.Background(), fs, c)
		if err != nil {
			t.Fatal(err)
		}
		report()
		g, err := spend.Open(filepath.Join(home, "job.json"), 20)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := g.Snapshot(context.Background())
		if err != nil || snapshot.BudgetUSD != 18 {
			t.Fatalf("cap not retained: %+v %v", snapshot, err)
		}
	})
}

func TestCompileBudgetRejectsBeforeNetwork(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "request escaped budget", 500)
	}))
	defer model.Close()
	dir := t.TempDir()
	prompt := filepath.Join(dir, "task.txt")
	if err := os.WriteFile(prompt, []byte("Complete the task."), 0600); err != nil {
		t.Fatal(err)
	}
	err := compile(context.Background(), []string{"-i", prompt, "-o", filepath.Join(dir, "recipe.yaml"), "--no-interactive", "--budget-usd", "0.001", "--spend-ledger", filepath.Join(dir, "spend.json")}, config.Config{BaseURL: model.URL, Model: "gpt-6-astra", LLMAPI: "responses", TimeoutSeconds: 1})
	if err == nil || !strings.Contains(err.Error(), "budget") || calls.Load() != 0 {
		t.Fatalf("compile budget: err=%v network calls=%d", err, calls.Load())
	}
}

func TestRunBudgetAccountsDecisionContext(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"answers":[{"type":"choice","name":"action","choice":"finish","probabilities":[{"value":"finish","probability":1},{"value":"wait","probability":0}]}],"usage":{"input_tokens":100,"output_tokens":0}}`))
	}))
	defer model.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "recipe.yaml")
	data := `version: "1.0"
name: budget-context
target: {driver: sim}
perception: {tick_interval_ms: 10, rois: {}}
choices:
  - {id: finish, description: Finish the test, complete: true, steps: [{action: wait, duration_ms: 1}]}
  - {id: wait, description: Wait for the test, steps: [{action: wait, duration_ms: 1}]}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(dir, "spend.json")
	err := run(context.Background(), []string{path, "--no-recovery", "--max-ticks", "1", "--budget-usd", "18", "--spend-ledger", ledger}, config.Config{BaseURL: model.URL, DecisionProvider: "openai_decisions", DecisionModel: "gpt-6-luna", TimeoutSeconds: 1})
	if err != nil || calls.Load() != 1 {
		t.Fatalf("run: err=%v calls=%d", err, calls.Load())
	}
	g, err := spend.Open(ledger, 18)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := g.Snapshot(context.Background())
	if err != nil || snapshot.Requests != 1 || snapshot.ChargedUSD <= 0 {
		t.Fatalf("decision not accounted: %+v %v", snapshot, err)
	}
}

func TestConsoleCompileInheritsCommandBudget(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "request escaped budget", 500)
	}))
	defer model.Close()
	c := config.Config{BaseURL: model.URL, Model: "gpt-6-astra", LLMAPI: "responses", TimeoutSeconds: 1}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	spendFlags(fs, &c)
	if err := fs.Parse([]string{"--budget-usd", "0.001", "--spend-ledger", filepath.Join(t.TempDir(), "spend.json")}); err != nil {
		t.Fatal(err)
	}
	ctx, report, err := spendingContext(context.Background(), fs, c)
	if err != nil {
		t.Fatal(err)
	}
	defer report()
	s := webui.New(ctx, c)
	defer s.Close()
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	resp, err := http.Post(server.URL+"/api/compile", "application/json", strings.NewReader(`{"prompt":"Complete the task."}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("compile status %d", resp.StatusCode)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get(server.URL + "/api/compile")
		if err != nil {
			t.Fatal(err)
		}
		var status struct {
			Running bool   `json:"running"`
			Error   string `json:"error"`
		}
		err = json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !status.Running {
			if !strings.Contains(status.Error, "budget") || calls.Load() != 0 {
				t.Fatalf("console budget: error=%q calls=%d", status.Error, calls.Load())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("budget rejection did not complete")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
