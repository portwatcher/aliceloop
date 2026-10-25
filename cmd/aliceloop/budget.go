package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/spend"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

func spendFlags(fs *flag.FlagSet, c *config.Config) {
	fs.Float64Var(&c.BudgetUSD, "budget-usd", c.BudgetUSD, "persistent cumulative API spending cap in USD; must be positive")
	fs.StringVar(&c.SpendLedger, "spend-ledger", c.SpendLedger, "persistent API spending ledger (default: ~/.aliceloop/spend.json)")
}

// spendingContext wraps the command's root context, so console compilations,
// runtime decisions, OCR and recovery all inherit the same persistent guard.
// An explicitly supplied zero is rejected instead of silently removing a cap.
func spendingContext(ctx context.Context, fs *flag.FlagSet, c config.Config) (context.Context, func(), error) {
	explicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "budget-usd" {
			explicit = true
		}
	})
	if math.IsNaN(c.BudgetUSD) || math.IsInf(c.BudgetUSD, 0) || c.BudgetUSD < 0 || (explicit && c.BudgetUSD == 0) {
		return nil, nil, fmt.Errorf("budget-usd must be a finite positive number")
	}
	if c.BudgetUSD == 0 {
		return ctx, func() {}, nil
	}
	path, err := c.SpendLedgerPath()
	if err != nil {
		return nil, nil, err
	}
	guard, err := spend.Open(path, c.BudgetUSD)
	if err != nil {
		return nil, nil, fmt.Errorf("open spend ledger: %w", err)
	}
	report := func() {
		// Cancellation must not hide the final accounting. Bound this independent
		// read so a concurrent process cannot indefinitely delay input cleanup.
		reportCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		snapshot, err := guard.Snapshot(reportCtx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Spend ledger status:", err)
			return
		}
		fmt.Println(snapshot.String())
	}
	return transport.WithSpendGuard(ctx, guard), report, nil
}
