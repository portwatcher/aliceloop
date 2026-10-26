package planner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/spend"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

type repairBudgetFixture struct {
	t         *testing.T
	ledger    string
	withUsage bool
	mu        sync.Mutex
	bodies    [][]byte
	atSend    []spend.Snapshot
}

func (f *repairBudgetFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
		http.Error(w, "read request", http.StatusBadRequest)
		return
	}
	// Reopening independently proves the reservation reached disk before the
	// server received the request, including the second repair request.
	guard, err := spend.Open(f.ledger, 1)
	if err != nil {
		f.t.Error(err)
		http.Error(w, "open ledger", http.StatusInternalServerError)
		return
	}
	snapshot, err := guard.Snapshot(context.Background())
	if err != nil {
		f.t.Error(err)
		http.Error(w, "read ledger", http.StatusInternalServerError)
		return
	}
	f.mu.Lock()
	f.bodies = append(f.bodies, body)
	f.atSend = append(f.atSend, snapshot)
	n := len(f.bodies)
	f.mu.Unlock()
	reply := "version: ["
	if n > 1 {
		reply = repairValidRecipe
	}
	response := map[string]any{"status": "completed", "output": []any{textItem(strictReply(f.t, body, reply))}}
	if f.withUsage {
		response["usage"] = map[string]int{"input_tokens": n * 100, "output_tokens": n * 10}
	}
	_ = json.NewEncoder(w).Encode(response)
}

func newRepairBudgetFixture(t *testing.T, budget float64, withUsage bool) (*repairBudgetFixture, Planner, *spend.Guard, context.Context) {
	t.Helper()
	f := &repairBudgetFixture{t: t, ledger: filepath.Join(t.TempDir(), "spend.json"), withUsage: withUsage}
	guard, err := spend.Open(f.ledger, budget)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	p := Planner{BaseURL: s.URL, API: "responses", Model: "gpt-6-luna", ReasoningEffort: "low", Client: s.Client()}
	return f, p, guard, transport.WithSpendGuard(context.Background(), guard)
}

func (f *repairBudgetFixture) received() ([][]byte, []spend.Snapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.bodies...), append([]spend.Snapshot(nil), f.atSend...)
}

func repairSpendSnapshot(t *testing.T, guard *spend.Guard) spend.Snapshot {
	t.Helper()
	snapshot, err := guard.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestCompileValidationRepairPersistentReservations(t *testing.T) {
	f, p, _, ctx := newRepairBudgetFixture(t, 1, false)
	r, err := p.CompileWithOptions(ctx, "Observe Ready.", CompileOptions{MaxOutputTokens: 128, ValidationRepairRounds: 1})
	if err != nil || r == nil {
		t.Fatalf("recipe=%v error=%v", r, err)
	}
	bodies, snapshots := f.received()
	if len(bodies) != 2 || len(snapshots) != 2 {
		t.Fatalf("wire requests=%d snapshots=%d", len(bodies), len(snapshots))
	}
	reference, err := spend.Open(filepath.Join(t.TempDir(), "reference.json"), 1)
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range bodies {
		var wire map[string]any
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Fatal(err)
		}
		if wire["model"] != p.Model || wire["service_tier"] != "default" || wire["max_output_tokens"] != float64(128) {
			t.Fatalf("repair changed priced request contract: %v", wire)
		}
		if _, err := reference.Reserve(context.Background(), spend.Request{Model: p.Model, Endpoint: p.API, InputTokens: int64(len(body)) + 1024, OutputTokens: 128}); err != nil {
			t.Fatal(err)
		}
		want := repairSpendSnapshot(t, reference)
		if snapshots[i].Requests != i+1 || snapshots[i].Pending != i+1 || snapshots[i].ChargedUSD != want.ChargedUSD {
			t.Fatalf("request %d was not durably reserved at its actual bound: got=%+v want=%+v", i, snapshots[i], want)
		}
	}
	if len(bodies[1]) <= len(bodies[0]) {
		t.Fatal("repair did not carry the prior response and validator context")
	}
	reopened, err := spend.Open(f.ledger, 18)
	if err != nil {
		t.Fatal(err)
	}
	got, want := repairSpendSnapshot(t, reopened), repairSpendSnapshot(t, reference)
	if got != want {
		t.Fatalf("reopening lost unknown usage reservations or raised the cap: got=%+v want=%+v", got, want)
	}
}

func TestCompileValidationRepairBudgetBlocksSecondWireRequest(t *testing.T) {
	// Measure one actual guarded request against a fake endpoint, without
	// copying compiler serialization or depending on schema-guide length.
	_, probe, probeGuard, probeCtx := newRepairBudgetFixture(t, 1, false)
	if _, err := probe.CompileWithOptions(probeCtx, "Observe Ready.", CompileOptions{MaxOutputTokens: 128}); err == nil {
		t.Fatal("invalid calibration response unexpectedly compiled")
	}
	first := repairSpendSnapshot(t, probeGuard)
	f, p, guard, ctx := newRepairBudgetFixture(t, first.ChargedUSD*1.5, false)
	r, err := p.CompileWithOptions(ctx, "Observe Ready.", CompileOptions{MaxOutputTokens: 128, ValidationRepairRounds: 1})
	bodies, _ := f.received()
	got := repairSpendSnapshot(t, guard)
	if r != nil || !errors.Is(err, spend.ErrBudget) || len(bodies) != 1 || got.Requests != 1 || got.Pending != 1 || got.ChargedUSD != first.ChargedUSD {
		t.Fatalf("second request bypassed the cap: recipe=%v error=%v sent=%d ledger=%+v first=%+v", r, err, len(bodies), got, first)
	}
}

func TestCompileValidationRepairUsageIncludesInvalidResponse(t *testing.T) {
	_, p, guard, ctx := newRepairBudgetFixture(t, 1, true)
	var total transport.UsageTotal
	p.OnUsage = total.Add
	if _, err := p.CompileWithOptions(ctx, "Observe Ready.", CompileOptions{MaxOutputTokens: 128, ValidationRepairRounds: 1}); err != nil {
		t.Fatal(err)
	}
	got := repairSpendSnapshot(t, guard)
	// Both responses are billable even though the first cannot be executed.
	if total.Requests != 2 || total.InputTokens != 300 || total.OutputTokens != 30 || got.Requests != 2 || got.Pending != 0 {
		t.Fatalf("invalid first response disappeared from accounting: usage=%+v ledger=%+v", total, got)
	}
	reference, err := spend.Open(filepath.Join(t.TempDir(), "reference.json"), 1)
	if err != nil {
		t.Fatal(err)
	}
	for n := int64(1); n <= 2; n++ {
		ticket, err := reference.Reserve(context.Background(), spend.Request{Model: p.Model, Endpoint: p.API, InputTokens: n * 100, OutputTokens: n * 10})
		if err != nil {
			t.Fatal(err)
		}
		if err := ticket.Settle(n*100, n*10, 0); err != nil {
			t.Fatal(err)
		}
	}
	if want := repairSpendSnapshot(t, reference); got != want {
		t.Fatalf("usage settlement omitted a response: got=%+v want=%+v", got, want)
	}
}

func TestCompileValidationRepairCancellationFromUsageDoesNotResend(t *testing.T) {
	f, p, guard, guarded := newRepairBudgetFixture(t, 1, true)
	ctx, cancel := context.WithCancel(guarded)
	defer cancel()
	var total transport.UsageTotal
	p.OnUsage = func(usage transport.Usage) { total.Add(usage); cancel() }
	r, err := p.CompileWithOptions(ctx, "Observe Ready.", CompileOptions{MaxOutputTokens: 128, ValidationRepairRounds: 1})
	bodies, _ := f.received()
	got := repairSpendSnapshot(t, guard)
	if r != nil || !errors.Is(err, context.Canceled) || len(bodies) != 1 || total.Requests != 1 || total.InputTokens != 100 || got.Requests != 1 || got.Pending != 0 {
		t.Fatalf("canceled after usage but repaired again: recipe=%v error=%v sent=%d usage=%+v ledger=%+v", r, err, len(bodies), total, got)
	}
}
