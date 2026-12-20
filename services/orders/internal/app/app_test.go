package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/app"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

// In-memory fakes: use cases are tested without any infrastructure.

type memStore struct {
	mu        sync.Mutex
	orders    map[domain.OrderID]domain.Order
	keys      map[string]domain.OrderID
	outbox    []domain.Event
	published map[string]bool
	failNext  error
}

func newMemStore() *memStore {
	return &memStore{orders: map[domain.OrderID]domain.Order{}, keys: map[string]domain.OrderID{}, published: map[string]bool{}}
}

func (m *memStore) Create(_ context.Context, key string, o domain.Order, events ...domain.Event) (domain.Order, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failNext; err != nil {
		m.failNext = nil
		return domain.Order{}, false, err
	}
	if id, ok := m.keys[key]; ok {
		return m.orders[id], false, nil
	}
	m.keys[key] = o.ID
	m.orders[o.ID] = o
	m.outbox = append(m.outbox, events...)
	return o, true, nil
}

func (m *memStore) Get(_ context.Context, id domain.OrderID) (domain.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok {
		return domain.Order{}, domain.ErrNotFound
	}
	return o, nil
}

func (m *memStore) Transition(_ context.Context, id domain.OrderID, apply func(domain.Order) (domain.Order, []domain.Event, error)) (domain.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok {
		return domain.Order{}, domain.ErrNotFound
	}
	next, events, err := apply(o)
	if err != nil {
		return domain.Order{}, err
	}
	m.orders[id] = next
	m.outbox = append(m.outbox, events...)
	return next, nil
}

func (m *memStore) PublishPending(ctx context.Context, limit int, publish func(context.Context, domain.Event) error) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, e := range m.outbox {
		if n == limit {
			break
		}
		if m.published[e.ID] {
			continue
		}
		if err := publish(ctx, e); err != nil {
			return n, err
		}
		m.published[e.ID] = true
		n++
	}
	return n, nil
}

func (m *memStore) OldestPendingAge(context.Context) (time.Duration, error) { return 0, nil }

type seqIDs struct {
	mu sync.Mutex
	n  int
}

func (s *seqIDs) NewID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	return fmt.Sprintf("id-%d", s.n)
}

type memBus struct{ got []domain.Event }

func (b *memBus) Publish(_ context.Context, e domain.Event) error {
	b.got = append(b.got, e)
	return nil
}

func newService(t *testing.T, store *memStore) *app.Service {
	t.Helper()
	svc, err := app.New(app.Deps{
		Orders: store, IDs: &seqIDs{},
		Now: func() time.Time { return time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC) },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func input() domain.NewOrderInput {
	return domain.NewOrderInput{
		ShopID: "shop", CustomerID: "cust", City: "madrid",
		Pickup: domain.Coordinates{Lat: 40.4, Lng: -3.7}, Dropoff: domain.Coordinates{Lat: 40.5, Lng: -3.6},
	}
}

func TestPlaceOrderStoresOrderAndEventTogether(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store)

	o, created, err := svc.PlaceOrder(context.Background(), "key-1", input())
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if len(store.outbox) != 1 || store.outbox[0].Type != "orders.order.placed.v1" || store.outbox[0].AggregateID != string(o.ID) {
		t.Fatalf("outbox = %+v", store.outbox)
	}

	store.failNext = errors.New("db down")
	if _, _, err := svc.PlaceOrder(context.Background(), "key-2", input()); err == nil {
		t.Fatal("want error when the store fails")
	}
	if len(store.outbox) != 1 {
		t.Errorf("a failed placement left an event in the outbox")
	}
}

func TestPlaceOrderIsIdempotent(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store)
	first, created, err := svc.PlaceOrder(context.Background(), "key-1", input())
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	again, created, err := svc.PlaceOrder(context.Background(), "key-1", input())
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("replay: id=%s created=%v err=%v, want the first order %s", again.ID, created, err, first.ID)
	}
	if len(store.orders) != 1 || len(store.outbox) != 1 {
		t.Errorf("stored %d orders and %d events, want 1 and 1", len(store.orders), len(store.outbox))
	}
}

func TestPlaceOrderRefusesAKeyReusedForADifferentRequest(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store)
	ctx := context.Background()
	if _, _, err := svc.PlaceOrder(ctx, "key-1", input()); err != nil {
		t.Fatal(err)
	}
	other := input()
	other.Dropoff.Lat = 41
	if _, created, err := svc.PlaceOrder(ctx, "key-1", other); !errors.Is(err, domain.ErrIdempotencyConflict) || created {
		t.Fatalf("created=%v err=%v, want ErrIdempotencyConflict", created, err)
	}
	if len(store.orders) != 1 || len(store.outbox) != 1 {
		t.Errorf("stored %d orders and %d events, want 1 and 1", len(store.orders), len(store.outbox))
	}
	// A replay that differs only in whitespace is the same request.
	spaced := input()
	spaced.City = " madrid "
	if _, _, err := svc.PlaceOrder(ctx, "key-1", spaced); err != nil {
		t.Errorf("same request with padding: %v", err)
	}
}

func TestPlaceOrderRejectsInvalidInput(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store)
	if _, _, err := svc.PlaceOrder(context.Background(), "", input()); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("no key: err = %v, want ErrInvalid", err)
	}
	bad := input()
	bad.City = ""
	if _, _, err := svc.PlaceOrder(context.Background(), "k", bad); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("no city: err = %v, want ErrInvalid", err)
	}
	if len(store.orders) != 0 {
		t.Error("invalid order stored")
	}
}

func TestTransitionAnnouncesEachStepOnce(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store)
	ctx := context.Background()
	o, _, err := svc.PlaceOrder(ctx, "k", input())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []domain.State{domain.Accepted, domain.Preparing, domain.PickedUp, domain.Delivered} {
		if _, err := svc.Transition(ctx, o.ID, s, ""); err != nil {
			t.Fatalf("to %s: %v", s, err)
		}
	}
	want := []string{
		"orders.order.placed.v1", "orders.order.accepted.v1", "orders.order.preparing.v1",
		"orders.order.picked_up.v1", "orders.order.delivered.v1",
	}
	if len(store.outbox) != len(want) {
		t.Fatalf("outbox has %d events, want %d", len(store.outbox), len(want))
	}
	for i, e := range store.outbox {
		if e.Type != want[i] {
			t.Errorf("event %d = %s, want %s", i, e.Type, want[i])
		}
	}

	bus := &memBus{}
	r := &app.Relay{Outbox: store, Publisher: bus, BatchSize: 2, Interval: time.Millisecond, Log: slog.Default()}
	for range 4 {
		if _, err := r.PublishOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(bus.got) != len(want) {
		t.Errorf("published %d events, want %d", len(bus.got), len(want))
	}
}

func TestRejectedTransitionChangesNothingAndAnnouncesNothing(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store)
	ctx := context.Background()
	o, _, _ := svc.PlaceOrder(ctx, "k", input())

	if _, err := svc.Transition(ctx, o.ID, domain.Delivered, ""); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition", err)
	}
	got, _ := svc.GetOrder(ctx, o.ID)
	if got.State != domain.Placed || len(store.outbox) != 1 {
		t.Errorf("state = %s, events = %d; want placed and 1", got.State, len(store.outbox))
	}
	if _, err := svc.Transition(ctx, "missing", domain.Accepted, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestLateCancellationIsRecordedWithCost(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store)
	ctx := context.Background()
	o, _, _ := svc.PlaceOrder(ctx, "k", input())
	for _, s := range []domain.State{domain.Accepted, domain.Preparing, domain.PickedUp} {
		if _, err := svc.Transition(ctx, o.ID, s, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Transition(ctx, o.ID, domain.Cancelled, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid without a reason", err)
	}
	got, err := svc.Transition(ctx, o.ID, domain.Cancelled, "customer unreachable")
	if err != nil || !got.CancelledWithCost {
		t.Fatalf("got %+v, err %v", got, err)
	}
	last := store.outbox[len(store.outbox)-1]
	if last.Type != "orders.order.cancelled.v1" || !strings.Contains(string(last.Payload), `"with_cost":true`) {
		t.Errorf("last event = %s %s", last.Type, last.Payload)
	}
}
