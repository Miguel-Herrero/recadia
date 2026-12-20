package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/app"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

// In-memory fakes: use cases are tested without any infrastructure.

type memStore struct {
	mu        sync.Mutex
	items     map[domain.ItemID]domain.Item
	outbox    []domain.Event
	published map[string]bool
	processed map[string]bool
	counts    map[string]int
	failNext  error
}

func newMemStore() *memStore {
	return &memStore{
		items: map[domain.ItemID]domain.Item{}, published: map[string]bool{},
		processed: map[string]bool{}, counts: map[string]int{},
	}
}

func (m *memStore) Create(_ context.Context, item domain.Item, events ...domain.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failNext; err != nil {
		m.failNext = nil
		return err
	}
	m.items[item.ID] = item
	m.outbox = append(m.outbox, events...)
	return nil
}

func (m *memStore) Get(_ context.Context, id domain.ItemID) (domain.Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[id]
	if !ok {
		return domain.Item{}, domain.ErrNotFound
	}
	return it, nil
}

func (m *memStore) OldestPendingAge(context.Context) (time.Duration, error) { return 0, nil }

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

func (m *memStore) ApplyItemCreated(_ context.Context, consumer, eventID, category string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := consumer + "/" + eventID
	if m.processed[key] {
		return false, nil
	}
	m.processed[key] = true
	m.counts[category]++
	return true, nil
}

type memTasks struct {
	byKey    map[string]domain.ItemID
	failNext error
}

func (q *memTasks) EnqueueIndexItem(_ context.Context, id domain.ItemID, key string) error {
	if err := q.failNext; err != nil {
		q.failNext = nil
		return err
	}
	q.byKey[key] = id
	return nil
}

type fakeCategorizer struct{ err error }

func (f fakeCategorizer) Categorize(context.Context, string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "bakery", nil
}

type seqIDs struct{ n int }

func (s *seqIDs) NewID() string { s.n++; return fmt.Sprintf("id-%d", s.n) }

type memBus struct{ got []domain.Event }

func (b *memBus) Publish(_ context.Context, e domain.Event) error {
	b.got = append(b.got, e)
	return nil
}

func newService(t *testing.T, store *memStore, tasks *memTasks, cat fakeCategorizer) *app.Service {
	t.Helper()
	svc, err := app.New(app.Deps{
		Items: store, Projections: store, Tasks: tasks, Categorizer: cat, IDs: &seqIDs{},
		Now: func() time.Time { return time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC) },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestCreateItemStoresItemAndEventTogether(t *testing.T) {
	store, tasks := newMemStore(), &memTasks{byKey: map[string]domain.ItemID{}}
	svc := newService(t, store, tasks, fakeCategorizer{})

	item, err := svc.CreateItem(context.Background(), "Sourdough")
	if err != nil {
		t.Fatal(err)
	}
	if item.Category != "bakery" {
		t.Errorf("category = %q", item.Category)
	}
	if len(store.outbox) != 1 || store.outbox[0].AggregateID != string(item.ID) {
		t.Fatalf("outbox = %+v", store.outbox)
	}

	store.failNext = errors.New("db down")
	if _, err := svc.CreateItem(context.Background(), "Rye"); err == nil {
		t.Fatal("want error when the store fails")
	}
	if len(store.outbox) != 1 {
		t.Errorf("a failed create left an event in the outbox")
	}
}

func TestCreateItemFallsBackWhenCategorizerFails(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store, &memTasks{byKey: map[string]domain.ItemID{}}, fakeCategorizer{err: errors.New("timeout")})
	item, err := svc.CreateItem(context.Background(), "Sourdough")
	if err != nil {
		t.Fatal(err)
	}
	if item.Category != domain.UncategorizedCategory {
		t.Errorf("category = %q, want fallback", item.Category)
	}
}

func TestCreateItemRejectsInvalidInputWithoutCallingProviders(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store, &memTasks{byKey: map[string]domain.ItemID{}}, fakeCategorizer{err: errors.New("must not be called")})
	if _, err := svc.CreateItem(context.Background(), "  "); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if len(store.items) != 0 {
		t.Error("invalid item stored")
	}
}

func TestHandleItemCreatedIsIdempotent(t *testing.T) {
	store, tasks := newMemStore(), &memTasks{byKey: map[string]domain.ItemID{}}
	svc := newService(t, store, tasks, fakeCategorizer{})
	item, err := svc.CreateItem(context.Background(), "Sourdough")
	if err != nil {
		t.Fatal(err)
	}
	e := store.outbox[0]

	// First delivery fails after applying the projection, before enqueuing.
	tasks.failNext = errors.New("redis down")
	if err := svc.HandleItemCreated(context.Background(), e); err == nil {
		t.Fatal("want error so the event is redelivered")
	}
	// Redelivered twice.
	for range 2 {
		if err := svc.HandleItemCreated(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	if got := store.counts["bakery"]; got != 1 {
		t.Errorf("bakery count = %d, want 1", got)
	}
	if tasks.byKey[e.ID] != item.ID || len(tasks.byKey) != 1 {
		t.Errorf("tasks = %v", tasks.byKey)
	}
}

func TestHandleItemCreatedRejectsMalformedEvents(t *testing.T) {
	svc := newService(t, newMemStore(), &memTasks{byKey: map[string]domain.ItemID{}}, fakeCategorizer{})
	err := svc.HandleItemCreated(context.Background(), domain.Event{ID: "e", Type: domain.ItemCreatedType, Payload: []byte("not json")})
	if !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid so the consumer stops retrying it", err)
	}
}

func TestRelayPublishesEachEventOnce(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store, &memTasks{byKey: map[string]domain.ItemID{}}, fakeCategorizer{})
	for _, n := range []string{"a", "b", "c"} {
		if _, err := svc.CreateItem(context.Background(), n); err != nil {
			t.Fatal(err)
		}
	}
	bus := &memBus{}
	r := &app.Relay{Outbox: store, Publisher: bus, BatchSize: 2, Interval: time.Millisecond, Log: slog.Default()}
	for range 3 {
		if _, err := r.PublishOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(bus.got) != 3 {
		t.Errorf("published %d events, want 3", len(bus.got))
	}
}

func TestIndexItem(t *testing.T) {
	store := newMemStore()
	svc := newService(t, store, &memTasks{byKey: map[string]domain.ItemID{}}, fakeCategorizer{})
	if err := svc.IndexItem(context.Background(), "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
