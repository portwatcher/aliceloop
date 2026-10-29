package spend

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func testRequest() Request {
	return Request{Model: "gpt-6-luna", Endpoint: "decisions", InputTokens: 1000}
}

func TestReservationSurvivesReopenAndSettlementUsesReportedUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spend.json")
	g, err := Open(path, .001)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := g.Reserve(context.Background(), testRequest())
	if err != nil {
		t.Fatal(err)
	}
	g2, err := Open(path, .002)
	if err != nil {
		t.Fatal(err)
	}
	s, err := g2.Snapshot(context.Background())
	if err != nil || s.Pending != 1 || s.ChargedUSD != .00022 || s.BudgetUSD != .001 {
		t.Fatalf("snapshot %+v: %v", s, err)
	}
	if err = ticket.Settle(100, 0, 0); err != nil {
		t.Fatal(err)
	}
	s, err = g2.Snapshot(context.Background())
	if err != nil || s.Pending != 0 || s.ChargedUSD != .000022 {
		t.Fatalf("settled %+v: %v", s, err)
	}
	if err = ticket.Settle(0, 0, 0); err == nil {
		t.Fatal("duplicate settlement accepted")
	}
}

func TestConcurrentReservationsCannotOverspend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spend.json")
	g, err := Open(path, .001)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Reserve(context.Background(), testRequest())
			if err != nil && !errors.Is(err, ErrBudget) {
				t.Errorf("reserve: %v", err)
			}
		}()
	}
	wg.Wait()
	s, err := g.Snapshot(context.Background())
	if err != nil || s.Requests != 4 || s.Pending != 4 || math.Abs(s.ChargedUSD-.00088) > 1e-10 {
		t.Fatalf("snapshot %+v: %v", s, err)
	}
}

func TestLedgerProcessHelper(t *testing.T) {
	path := os.Getenv("ALICELOOP_SPEND_TEST_LEDGER")
	if path == "" {
		return
	}
	g, err := Open(path, .001)
	if err != nil {
		t.Fatal(err)
	}
	_, err = g.Reserve(context.Background(), testRequest())
	if err != nil && !errors.Is(err, ErrBudget) {
		t.Fatal(err)
	}
	// Exit without settlement, as a crash or cancelled API request would.
}

func TestConcurrentProcessesAndAbandonedReservations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spend.json")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestLedgerProcessHelper$")
			cmd.Env = append(os.Environ(), "ALICELOOP_SPEND_TEST_LEDGER="+path)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("child: %v %s", err, b)
			}
		}()
	}
	wg.Wait()
	g, err := Open(path, .001)
	if err != nil {
		t.Fatal(err)
	}
	s, err := g.Snapshot(context.Background())
	if err != nil || s.Requests != 4 || s.Pending != 4 {
		t.Fatalf("snapshot %+v: %v", s, err)
	}
}

func TestInvalidLedgerAndUnknownPricingFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spend.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"budget_nano_usd":100,"requests":[{"id":"x","reserved_nano_usd":20,"charged_nano_usd":-1}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, 1); err == nil {
		t.Fatal("corrupt ledger accepted")
	}
	for _, limit := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, err := Open(filepath.Join(t.TempDir(), "ledger"), limit); err == nil {
			t.Fatalf("limit %v accepted", limit)
		}
	}
	g, err := Open(filepath.Join(t.TempDir(), "ledger"), 1)
	if err != nil {
		t.Fatal(err)
	}
	r := testRequest()
	r.Model = "unpriced"
	if _, err = g.Reserve(context.Background(), r); err == nil {
		t.Fatal("unknown model accepted")
	}
	r = testRequest()
	r.InputTokens = -1
	if _, err = g.Reserve(context.Background(), r); err == nil {
		t.Fatal("negative tokens accepted")
	}
}

func TestUnexpectedUsageClosesLedger(t *testing.T) {
	g, err := Open(filepath.Join(t.TempDir(), "ledger"), 1)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := g.Reserve(context.Background(), testRequest())
	if err != nil {
		t.Fatal(err)
	}
	if err = ticket.Settle(1001, 0, 0); err == nil || !strings.Contains(err.Error(), "ledger closed") {
		t.Fatalf("settle: %v", err)
	}
	if _, err = g.Reserve(context.Background(), testRequest()); !errors.Is(err, ErrBudget) {
		t.Fatalf("closed ledger reused: %v", err)
	}
	s, err := g.Snapshot(context.Background())
	if err != nil || s.BudgetUSD != 0 || s.ChargedUSD != .00022022 {
		t.Fatalf("snapshot %+v: %v", s, err)
	}
}

func TestCancelledContextDoesNotReserve(t *testing.T) {
	g, err := Open(filepath.Join(t.TempDir(), "ledger"), 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = g.Reserve(ctx, testRequest()); !errors.Is(err, context.Canceled) {
		t.Fatalf("reserve: %v", err)
	}
	s, err := g.Snapshot(context.Background())
	if err != nil || s.Requests != 0 {
		t.Fatalf("snapshot %+v: %v", s, err)
	}
}

func TestOutOfRangeUsageClosesLedgerWithoutRefund(t *testing.T) {
	g, err := Open(filepath.Join(t.TempDir(), "ledger"), 1)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := g.Reserve(context.Background(), testRequest())
	if err != nil {
		t.Fatal(err)
	}
	if err = ticket.Settle(100_000_001, 0, 0); err == nil {
		t.Fatal("out-of-range usage accepted")
	}
	s, err := g.Snapshot(context.Background())
	if err != nil || s.BudgetUSD != 0 || s.ChargedUSD != .00022 || s.Pending != 1 {
		t.Fatalf("snapshot %+v: %v", s, err)
	}
}

func TestStructuredOutputPricing(t *testing.T) {
	g, err := Open(filepath.Join(t.TempDir(), "ledger"), 1)
	if err != nil {
		t.Fatal(err)
	}
	base := Request{Model: "gpt-6-luna", Endpoint: "responses", InputTokens: 1000, OutputTokens: 100}
	r := base
	r.StructuredOutput = true
	plain, err := pricing(base, nil)
	if err != nil {
		t.Fatal(err)
	}
	structured, err := pricing(r, nil)
	if err != nil || structured != plain {
		t.Fatalf("structured output changed token prices: %+v %+v %v", plain, structured, err)
	}
	if _, err = g.Reserve(context.Background(), r); err != nil {
		t.Fatalf("structured Responses request refused: %v", err)
	}
	r = Request{Model: "gpt-6-luna", Endpoint: "decisions", InputTokens: 10, StructuredOutput: true}
	if _, err = g.Reserve(context.Background(), r); err == nil {
		t.Fatal("structured output priced on Decisions")
	}
}
