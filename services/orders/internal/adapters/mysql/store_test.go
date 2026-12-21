package mysql_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

func newStore(t *testing.T) *mysql.Store {
	t.Helper()
	db, err := mysql.Open(context.Background(), testinfra.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return mysql.NewStore(db)
}

func uuid(prefix string, n int) string {
	return fmt.Sprintf("%s0000000-0000-0000-0000-%012d", prefix, n)
}

func newOrder(t *testing.T, n int) (domain.Order, domain.Event) {
	t.Helper()
	o, err := domain.NewOrder(domain.OrderID(uuid("a", n)), domain.NewOrderInput{
		ShopID: "shop", CustomerID: "cust", City: "madrid",
		Pickup: domain.Coordinates{Lat: 40.4168, Lng: -3.7038}, Dropoff: domain.Coordinates{Lat: 40.43, Lng: -3.68},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e, err := domain.NewOrderEvent(uuid("b", n), o)
	if err != nil {
		t.Fatal(err)
	}
	return o, e
}

// move is the use case's transition, without the use case.
func move(ctx context.Context, store *mysql.Store, id domain.OrderID, to domain.State, reason string, eventID string) error {
	_, err := store.Transition(ctx, id, func(cur domain.Order) (domain.Order, []domain.Event, error) {
		next, err := cur.Transition(to, reason, time.Now())
		if err != nil {
			return domain.Order{}, nil, err
		}
		e, err := domain.NewOrderEvent(eventID, next)
		if err != nil {
			return domain.Order{}, nil, err
		}
		return next, []domain.Event{e}, nil
	})
	return err
}

func drain(ctx context.Context, t *testing.T, store *mysql.Store) []domain.Event {
	t.Helper()
	var got []domain.Event
	for {
		n, err := store.PublishPending(ctx, 50, func(_ context.Context, e domain.Event) error {
			got = append(got, e)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return got
		}
	}
}

// A relay that dies after publishing and before marking leaves the events
// pending; the next relay publishes them again, and the bus must keep one copy.
func TestRelayDyingBetweenPublishAndMarkStillAnnouncesOnce(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	nc, err := nats.Connect(testinfra.NATS(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := natsbus.EnsureStream(ctx, js, "TEST", "orders.>")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		o, e := newOrder(t, 300+i)
		if _, _, err := store.Create(ctx, fmt.Sprintf("crash-%d", i), o, e); err != nil {
			t.Fatal(err)
		}
	}

	pub := natsbus.NewPublisher(js)
	published := 0
	dies := func(ctx context.Context, e domain.Event) error {
		if published == 2 {
			return errors.New("process died")
		}
		published++
		return pub.Publish(ctx, e)
	}
	if _, err := store.PublishPending(ctx, 10, dies); err == nil {
		t.Fatal("the first relay must die")
	}
	if n, err := store.PublishPending(ctx, 10, pub.Publish); err != nil || n != 3 {
		t.Fatalf("second relay published %d, err %v; want all 3 events", n, err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Msgs != 3 {
		t.Fatalf("stream has %d messages, want 3: two were published twice and must have been dropped", info.State.Msgs)
	}
}

// Events of one order are published in the order they were saved, even when the
// second one carries an earlier time (a replica whose clock runs slow) and a
// smaller id.
func TestOutboxPublishesInWriteOrder(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	o, e := newOrder(t, 400)
	e.ID = uuid("f", 400) // sorts after the next event's id
	if _, _, err := store.Create(ctx, "seq-1", o, e); err != nil {
		t.Fatal(err)
	}
	_, err := store.Transition(ctx, o.ID, func(cur domain.Order) (domain.Order, []domain.Event, error) {
		next, err := cur.Transition(domain.Accepted, "", time.Now())
		if err != nil {
			return domain.Order{}, nil, err
		}
		ev, err := domain.NewOrderEvent(uuid("0", 400), next)
		if err != nil {
			return domain.Order{}, nil, err
		}
		ev.OccurredAt = e.OccurredAt.Add(-time.Hour)
		return next, []domain.Event{ev}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := drain(ctx, t, store)
	if len(got) != 2 || got[0].ID != e.ID || got[1].ID != uuid("0", 400) {
		t.Fatalf("published %v, want the placed event first, then the accepted one (write order)", got)
	}
}

func TestOldestPendingAge(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()

	if age, err := store.OldestPendingAge(ctx); err != nil || age != 0 {
		t.Fatalf("empty outbox: age %v, err %v; want 0", age, err)
	}

	// An order placed three minutes ago, whose event nobody has published.
	o, err := domain.NewOrder(domain.OrderID(uuid("a", 900)), domain.NewOrderInput{
		ShopID: "shop", CustomerID: "cust", City: "madrid",
		Pickup: domain.Coordinates{Lat: 40.4168, Lng: -3.7038}, Dropoff: domain.Coordinates{Lat: 40.43, Lng: -3.68},
	}, time.Now().Add(-3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	e, err := domain.NewOrderEvent(uuid("b", 900), o)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Create(ctx, "age-1", o, e); err != nil {
		t.Fatal(err)
	}
	if age, err := store.OldestPendingAge(ctx); err != nil || age < 3*time.Minute || age > 4*time.Minute {
		t.Fatalf("one event waiting: age %v, err %v; want about 3m", age, err)
	}

	// Once it is published the age goes back to 0.
	if n, err := store.PublishPending(ctx, 10, func(context.Context, domain.Event) error { return nil }); err != nil || n != 1 {
		t.Fatalf("published %d, err %v", n, err)
	}
	if age, err := store.OldestPendingAge(ctx); err != nil || age != 0 {
		t.Fatalf("after publishing: age %v, err %v; want 0", age, err)
	}
}

func TestStore(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()

	t.Run("create and get keep every field", func(t *testing.T) {
		o, e := newOrder(t, 1)
		stored, created, err := store.Create(ctx, "key-1", o, e)
		if err != nil || !created {
			t.Fatalf("created=%v err=%v", created, err)
		}
		got, err := store.Get(ctx, o.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got != stored || got.State != domain.Placed || !got.CreatedAt.Equal(o.CreatedAt) || got.Pickup != o.Pickup {
			t.Errorf("got %+v, want %+v", got, o)
		}
		if _, err := store.Get(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
		drain(ctx, t, store)
	})

	t.Run("the same idempotency key stores one order, also under concurrency", func(t *testing.T) {
		var wg sync.WaitGroup
		ids := make([]domain.OrderID, 8)
		createdCount := make([]bool, 8)
		for i := range 8 {
			wg.Go(func() {
				o, e := newOrder(t, 100+i)
				got, created, err := store.Create(ctx, "same-key", o, e)
				if err != nil {
					t.Error(err)
					return
				}
				ids[i], createdCount[i] = got.ID, created
			})
		}
		wg.Wait()
		winners := 0
		for i := range ids {
			if ids[i] != ids[0] {
				t.Errorf("request %d got order %s, want %s", i, ids[i], ids[0])
			}
			if createdCount[i] {
				winners++
			}
		}
		if winners != 1 {
			t.Errorf("%d requests created the order, want 1", winners)
		}
		if events := drain(ctx, t, store); len(events) != 1 {
			t.Errorf("%d events for one order, want 1", len(events))
		}
	})

	t.Run("a failed transition leaves the order and the outbox unchanged", func(t *testing.T) {
		o, e := newOrder(t, 2)
		if _, _, err := store.Create(ctx, "key-2", o, e); err != nil {
			t.Fatal(err)
		}
		drain(ctx, t, store)
		if err := move(ctx, store, o.ID, domain.Delivered, "", uuid("c", 1)); !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatalf("err = %v, want ErrInvalidTransition", err)
		}
		if err := move(ctx, store, "missing", domain.Accepted, "", uuid("c", 2)); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		got, _ := store.Get(ctx, o.ID)
		if got.State != domain.Placed || len(drain(ctx, t, store)) != 0 {
			t.Errorf("state = %s or an event was recorded", got.State)
		}
	})

	t.Run("two requests for the same transition: one wins, one conflicts", func(t *testing.T) {
		o, e := newOrder(t, 3)
		if _, _, err := store.Create(ctx, "key-3", o, e); err != nil {
			t.Fatal(err)
		}
		drain(ctx, t, store)
		errs := make([]error, 6)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() { errs[i] = move(ctx, store, o.ID, domain.Accepted, "", uuid("d", i)) })
		}
		wg.Wait()
		ok, conflicts := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case errors.Is(err, domain.ErrInvalidTransition):
				conflicts++
			default:
				t.Errorf("unexpected error %v", err)
			}
		}
		if ok != 1 || conflicts != len(errs)-1 {
			t.Errorf("%d succeeded and %d conflicted, want 1 and %d", ok, conflicts, len(errs)-1)
		}
		if events := drain(ctx, t, store); len(events) != 1 || events[0].Type != "orders.order.accepted.v1" {
			t.Errorf("events = %+v, want exactly one accepted", events)
		}
	})

	t.Run("different transitions that are legal in turn both succeed", func(t *testing.T) {
		o, e := newOrder(t, 4)
		if _, _, err := store.Create(ctx, "key-4", o, e); err != nil {
			t.Fatal(err)
		}
		drain(ctx, t, store)
		// Racing accepted against cancelled: cancelled is legal whichever runs first,
		// accepted only if it runs first. Whatever the order, the outcome must be
		// consistent: cancelled always succeeds, and the events match the outcomes.
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, to := range []domain.State{domain.Accepted, domain.Cancelled} {
			wg.Go(func() { errs[i] = move(ctx, store, o.ID, to, "changed mind", uuid("e", i)) })
		}
		wg.Wait()
		if errs[1] != nil {
			t.Errorf("cancelling: %v", errs[1])
		}
		wantEvents := 2
		if errs[0] != nil {
			if !errors.Is(errs[0], domain.ErrInvalidTransition) {
				t.Errorf("accepting: %v", errs[0])
			}
			wantEvents = 1
		}
		got, _ := store.Get(ctx, o.ID)
		if got.State != domain.Cancelled {
			t.Errorf("state = %s, want cancelled", got.State)
		}
		if events := drain(ctx, t, store); len(events) != wantEvents {
			t.Errorf("%d events, want %d", len(events), wantEvents)
		}
	})

	t.Run("transitions that are legal in turn all succeed", func(t *testing.T) {
		o, e := newOrder(t, 7)
		if _, _, err := store.Create(ctx, "key-7", o, e); err != nil {
			t.Fatal(err)
		}
		for i, to := range []domain.State{domain.Accepted, domain.Preparing} {
			if err := move(ctx, store, o.ID, to, "", uuid("g", i)); err != nil {
				t.Errorf("to %s: %v", to, err)
			}
		}
		drain(ctx, t, store)
	})

	t.Run("relays never publish the same event twice", func(t *testing.T) {
		drain(ctx, t, store) // what earlier cases left pending is not part of this count
		for i := range 20 {
			o, e := newOrder(t, 200+i)
			if _, _, err := store.Create(ctx, fmt.Sprintf("bulk-%d", i), o, e); err != nil {
				t.Fatal(err)
			}
		}
		var mu sync.Mutex
		seen := map[string]int{}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for {
					n, err := store.PublishPending(ctx, 3, func(_ context.Context, e domain.Event) error {
						mu.Lock()
						seen[e.ID]++
						mu.Unlock()
						return nil
					})
					if err != nil {
						t.Error(err)
						return
					}
					if n == 0 {
						return
					}
				}
			})
		}
		wg.Wait()
		if len(seen) != 20 {
			t.Errorf("published %d distinct events, want 20", len(seen))
		}
		for id, n := range seen {
			if n != 1 {
				t.Errorf("event %s published %d times", id, n)
			}
		}
	})

	t.Run("a failed publish keeps the event pending", func(t *testing.T) {
		o, e := newOrder(t, 5)
		if _, _, err := store.Create(ctx, "key-5", o, e); err != nil {
			t.Fatal(err)
		}
		if _, err := store.PublishPending(ctx, 10, func(context.Context, domain.Event) error {
			return errors.New("bus down")
		}); err == nil {
			t.Fatal("want error")
		}
		n, err := store.PublishPending(ctx, 10, func(context.Context, domain.Event) error { return nil })
		if err != nil || n != 1 {
			t.Fatalf("published %d, err %v; want the retried event", n, err)
		}
	})

	t.Run("a late cancellation keeps its reason and cost", func(t *testing.T) {
		o, e := newOrder(t, 6)
		if _, _, err := store.Create(ctx, "key-6", o, e); err != nil {
			t.Fatal(err)
		}
		for i, to := range []domain.State{domain.Accepted, domain.Preparing, domain.PickedUp} {
			if err := move(ctx, store, o.ID, to, "", uuid("f", i)); err != nil {
				t.Fatal(err)
			}
		}
		if err := move(ctx, store, o.ID, domain.Cancelled, "customer unreachable", uuid("f", 9)); err != nil {
			t.Fatal(err)
		}
		got, _ := store.Get(ctx, o.ID)
		if got.State != domain.Cancelled || !got.CancelledWithCost || got.CancelReason != "customer unreachable" {
			t.Errorf("got %+v", got)
		}
	})
}
