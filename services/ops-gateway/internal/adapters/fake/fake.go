// Package fake holds in-memory stand-ins for the gateway's ports, for tests that need no database.
package fake

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/ports"
)

// Reader serves what a test puts in it. Set Block to make every read wait for its context to end,
// as a slow database would.
type Reader struct {
	Orders   map[string]domain.Order
	History  map[string][]domain.StateChange
	Dispatch map[string]domain.DispatchOrder
	OffersOf map[string][]domain.Offer
	Block    bool
	Err      error
}

var _ ports.Reader = (*Reader)(nil)

func (r *Reader) wait(ctx context.Context) error {
	if r.Block {
		<-ctx.Done()
		return ctx.Err()
	}
	return r.Err
}

// Order implements ports.Reader.
func (r *Reader) Order(ctx context.Context, id string) (domain.Order, error) {
	if err := r.wait(ctx); err != nil {
		return domain.Order{}, err
	}
	o, ok := r.Orders[id]
	if !ok {
		return domain.Order{}, domain.ErrNotFound
	}
	return o, nil
}

// OrderHistory implements ports.Reader.
func (r *Reader) OrderHistory(ctx context.Context, id string, limit int) ([]domain.StateChange, error) {
	if err := r.wait(ctx); err != nil {
		return nil, err
	}
	return first(r.History[id], limit), nil
}

// OrdersInState implements ports.Reader.
func (r *Reader) OrdersInState(ctx context.Context, state string, cutoff time.Time, city string, limit int) ([]domain.Order, error) {
	if err := r.wait(ctx); err != nil {
		return nil, err
	}
	var out []domain.Order
	for _, o := range r.Orders {
		if o.State == state && o.UpdatedAt.Before(cutoff) && (city == "" || o.City == city) {
			out = append(out, o)
		}
	}
	return first(out, limit), nil
}

// DispatchOrder implements ports.Reader.
func (r *Reader) DispatchOrder(ctx context.Context, id string) (domain.DispatchOrder, error) {
	if err := r.wait(ctx); err != nil {
		return domain.DispatchOrder{}, err
	}
	d, ok := r.Dispatch[id]
	if !ok {
		return domain.DispatchOrder{}, domain.ErrNotFound
	}
	return d, nil
}

// Offers implements ports.Reader.
func (r *Reader) Offers(ctx context.Context, id string, limit int) ([]domain.Offer, error) {
	if err := r.wait(ctx); err != nil {
		return nil, err
	}
	return first(r.OffersOf[id], limit), nil
}

func first[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Audit keeps the entries in memory. Set Fail to make writing fail.
type Audit struct {
	mu      sync.Mutex
	entries []domain.AuditEntry
	Fail    bool
}

var _ ports.Auditor = (*Audit)(nil)

// Record implements ports.Auditor.
func (a *Audit) Record(_ context.Context, e domain.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Fail {
		return errors.New("audit database down")
	}
	a.entries = append(a.entries, e)
	return nil
}

// Entries returns what has been recorded.
func (a *Audit) Entries() []domain.AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]domain.AuditEntry(nil), a.entries...)
}

// Metrics ignores everything, and counts the audit failures.
type Metrics struct {
	mu       sync.Mutex
	failures int
}

var _ ports.Metrics = (*Metrics)(nil)

// Call implements ports.Metrics.
func (*Metrics) Call(string, string, time.Duration) {}

// AuditFailed implements ports.Metrics.
func (m *Metrics) AuditFailed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures++
}

// Failures returns how many times AuditFailed was called.
func (m *Metrics) Failures() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failures
}
