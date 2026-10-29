// Package spend enforces a persistent, cross-process API spending ceiling.
// A request is charged its reservation before it can be sent. Only a complete,
// validated usage report may reduce that charge; interruption never refunds it.
package spend

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
)

const dollar = int64(1_000_000_000)

var ErrBudget = errors.New("API spending budget exhausted")

// Guard shares a ledger with every process using Path. The persisted ceiling
// can only decrease: choosing another flag value never silently resets spend.
type Guard struct {
	path  string
	limit int64
	rates []Rate
}

type entry struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Model    string    `json:"model"`
	Endpoint string    `json:"endpoint"`
	Reserved int64     `json:"reserved_nano_usd"`
	Charged  int64     `json:"charged_nano_usd"`
	Settled  bool      `json:"settled"`
}

type ledger struct {
	Version int     `json:"version"`
	Limit   int64   `json:"budget_nano_usd"`
	Entries []entry `json:"requests"`
}

// Snapshot includes pending/unknown requests at their full reserved cost.
type Snapshot struct {
	BudgetUSD  float64 `json:"budget_usd"`
	ChargedUSD float64 `json:"charged_usd"`
	Requests   int     `json:"requests"`
	Pending    int     `json:"pending"`
}

func (s Snapshot) String() string {
	return fmt.Sprintf("API spend: $%.6f / $%.6f; requests %d, pending/unknown %d", s.ChargedUSD, s.BudgetUSD, s.Requests, s.Pending)
}

// Open opens the ledger at path with a cumulative ceiling of budgetUSD. The
// rates price models beyond the built-in table (Rate); they are this
// guard's alone and are not stored in the ledger.
func Open(path string, budgetUSD float64, rates ...Rate) (*Guard, error) {
	for _, r := range rates {
		if err := r.validate(); err != nil {
			return nil, err
		}
	}
	if path == "" || math.IsNaN(budgetUSD) || math.IsInf(budgetUSD, 0) || budgetUSD <= 0 || budgetUSD > 1_000_000 {
		return nil, fmt.Errorf("spend guard requires a ledger path and a finite budget in (0, 1000000]")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	g := &Guard{path: abs, limit: int64(math.Floor(budgetUSD * float64(dollar))), rates: rates}
	if g.limit <= 0 {
		return nil, fmt.Errorf("budget is below ledger precision")
	}
	if err = os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, err
	}
	// Initialization is persisted under the same OS lock as reservations.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = g.update(ctx, func(*ledger) error { return nil })
	return g, err
}

func (g *Guard) Snapshot(ctx context.Context) (Snapshot, error) {
	var s Snapshot
	err := g.update(ctx, func(l *ledger) error {
		s.BudgetUSD, s.Requests = float64(l.Limit)/float64(dollar), len(l.Entries)
		for _, e := range l.Entries {
			s.ChargedUSD += float64(e.Charged) / float64(dollar)
			if !e.Settled {
				s.Pending++
			}
		}
		return nil
	})
	return s, err
}

// Ticket records the already-durable reservation and the pricing used for it.
type Ticket struct {
	guard   *Guard
	id      string
	request Request
	price   price
}

func (g *Guard) Reserve(ctx context.Context, r Request) (*Ticket, error) {
	if g == nil {
		return nil, fmt.Errorf("nil spend guard")
	}
	p, err := pricing(r, g.rates)
	if err != nil {
		return nil, err
	}
	amount, err := p.cost(r.InputTokens, r.OutputTokens, r.WebSearchCalls)
	if err != nil {
		return nil, err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return nil, err
	}
	t := &Ticket{guard: g, id: hex.EncodeToString(id[:]), request: r, price: p}
	err = g.update(ctx, func(l *ledger) error {
		var spent int64
		for _, e := range l.Entries {
			spent += e.Charged
		}
		if amount > l.Limit-spent {
			return fmt.Errorf("%w: charged $%.6f, reservation $%.6f, ceiling $%.6f", ErrBudget, float64(spent)/float64(dollar), float64(amount)/float64(dollar), float64(l.Limit)/float64(dollar))
		}
		l.Entries = append(l.Entries, entry{ID: t.id, At: time.Now().UTC(), Model: r.Model, Endpoint: r.Endpoint, Reserved: amount, Charged: amount})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Settle must only be called after receiving complete usage. An exceeded
// reservation is persisted at its actual cost and poisons future reservations;
// it is never hidden by clipping the reported charge to the estimate.
func (t *Ticket) Settle(inputTokens, outputTokens, webSearchCalls int64) error {
	actual, err := t.price.cost(inputTokens, outputTokens, webSearchCalls)
	if err != nil {
		// A usage report outside even the broad billing bounds cannot safely
		// justify either a refund or another request. Keep the reservation and
		// close the ledger until the inconsistent provider report is reviewed.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if saveErr := t.guard.update(ctx, func(l *ledger) error { l.Limit = 0; return nil }); saveErr != nil {
			return fmt.Errorf("invalid API usage (%v); close spend ledger: %w", err, saveErr)
		}
		return fmt.Errorf("invalid API usage; ledger closed: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var exceeded bool
	err = t.guard.update(ctx, func(l *ledger) error {
		for i := range l.Entries {
			e := &l.Entries[i]
			if e.ID != t.id {
				continue
			}
			if e.Settled {
				return fmt.Errorf("spend reservation was already settled")
			}
			exceeded = inputTokens > t.request.InputTokens || outputTokens > t.request.OutputTokens || webSearchCalls > t.request.WebSearchCalls || actual > e.Reserved
			e.Charged, e.Settled = actual, true
			if exceeded {
				// Permanently close the ledger if the remote billing contract was
				// violated. Preserve the actual overage as audit evidence.
				l.Limit = 0
			}
			return nil
		}
		return fmt.Errorf("spend reservation is missing")
	})
	if err == nil && exceeded {
		return fmt.Errorf("API usage exceeded its reservation; ledger closed")
	}
	return err
}

func (g *Guard) update(ctx context.Context, f func(*ledger) error) error {
	if g == nil {
		return fmt.Errorf("nil spend guard")
	}
	unlock, err := lock(ctx, g.path+".lock")
	if err != nil {
		return fmt.Errorf("lock spend ledger: %w", err)
	}
	defer unlock()
	l := ledger{Version: 1, Limit: g.limit}
	b, err := os.ReadFile(g.path)
	if err == nil {
		if err = json.Unmarshal(b, &l); err != nil {
			return fmt.Errorf("invalid spend ledger: %w", err)
		}
		if err = l.validate(); err != nil {
			return err
		}
		if l.Limit > g.limit {
			l.Limit = g.limit
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = f(&l); err != nil {
		return err
	}
	b, err = json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(g.path), ".spend-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(append(b, '\n'))
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replace(name, g.path)
}

func (l *ledger) validate() error {
	if l.Version != 1 || l.Limit < 0 || l.Limit > 1_000_000*dollar {
		return fmt.Errorf("invalid spend ledger version or ceiling")
	}
	seen := make(map[string]bool)
	var charged int64
	for _, e := range l.Entries {
		if e.ID == "" || seen[e.ID] || e.Reserved < 0 || e.Charged < 0 || e.Charged > 1_000_000*dollar || (!e.Settled && e.Charged != e.Reserved) {
			return fmt.Errorf("invalid spend ledger request")
		}
		seen[e.ID] = true
		charged += e.Charged
		if charged > 1_000_000*dollar {
			return fmt.Errorf("spend ledger total out of range")
		}
	}
	return nil
}
