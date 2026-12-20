package app_test

// These tests run the use cases against a real MySQL (the rules that matter
// under concurrency are constraints of the schema) and the in-memory courier
// finder. They need Docker and are skipped with -short.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/courierlocation"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/app"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

var madrid = domain.Point{Lat: 40.4168, Lng: -3.7038}

// metres north of madrid: 0.000009 degrees of latitude is about one metre.
func north(m float64) domain.Point {
	return domain.Point{Lat: madrid.Lat + m*0.000009, Lng: madrid.Lng}
}

type uuidGen struct{}

func (uuidGen) NewID() string { return uuid.NewString() }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type metrics struct {
	mu      sync.Mutex
	outcome map[domain.FirstOffer]int
}

func (m *metrics) FirstOffer(_ context.Context, o domain.FirstOffer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outcome[o]++
}

func (m *metrics) count(o domain.FirstOffer) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outcome[o]
}

type world struct {
	t        *testing.T
	db       *sql.DB
	store    *mysql.Store
	couriers *courierlocation.Fake
	clock    *clock
	metrics  *metrics
	d        *app.Dispatcher
}

func newWorld(ctx context.Context, t *testing.T, db *sql.DB) *world {
	t.Helper()
	for _, stmt := range []string{
		"DELETE FROM dispatch_orders", "DELETE FROM offers", "DELETE FROM courier_holds",
		"DELETE FROM outbox", "DELETE FROM processed_events",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	w := &world{t: t, db: db, store: mysql.NewStore(db), couriers: &courierlocation.Fake{},
		clock: &clock{t: time.Now().UTC().Truncate(time.Millisecond)}, metrics: &metrics{outcome: map[domain.FirstOffer]int{}}}
	w.d = w.dispatcher()
	return w
}

// dispatcher returns another dispatcher on the same store: a second replica.
func (w *world) dispatcher() *app.Dispatcher {
	cfg := app.DefaultConfig()
	cfg.OfferTTL = 20 * time.Second
	d, err := app.New(app.Deps{Store: w.store, Couriers: w.couriers, Metrics: w.metrics, IDs: uuidGen{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: w.clock.Now, Config: cfg})
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

func (w *world) event(typ, orderID string, at time.Time) domain.Event {
	payload, _ := json.Marshal(map[string]any{"order_id": orderID, "city": "madrid", "pickup": madrid})
	return domain.Event{ID: uuid.NewString(), Type: typ, AggregateID: orderID, OccurredAt: at, Payload: payload}
}

func (w *world) accept(ctx context.Context, orderID string) domain.Event {
	w.t.Helper()
	e := w.event(domain.OrderAcceptedType, orderID, w.clock.Now())
	if err := w.d.HandleOrderEvent(ctx, e); err != nil {
		w.t.Fatal(err)
	}
	return e
}

func (w *world) tick(ctx context.Context) {
	w.t.Helper()
	if err := w.d.Tick(ctx); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) query(ctx context.Context, q string) []string {
	w.t.Helper()
	rows, err := w.db.QueryContext(ctx, q)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) count(ctx context.Context, q string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// openOffer returns the id and courier of the order's open offer.
func (w *world) openOffer(ctx context.Context, orderID string) (domain.OfferID, domain.CourierID) {
	w.t.Helper()
	var id, courier string
	if err := w.db.QueryRowContext(ctx, `SELECT id, courier_id FROM offers WHERE order_id = ? AND status = 'open'`, orderID).Scan(&id, &courier); err != nil {
		w.t.Fatalf("order %s has no open offer: %v", orderID, err)
	}
	return domain.OfferID(id), domain.CourierID(courier)
}

func TestDispatch(t *testing.T) {
	dsn := testinfra.MySQL(t)
	db, err := mysql.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()

	t.Run("an accepted order is offered to the nearest courier, with an event", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("far", north(900))
		w.couriers.Place("near", north(100))
		w.couriers.Place("mid", north(400))
		w.accept(ctx, "o1")
		w.tick(ctx)
		_, courier := w.openOffer(ctx, "o1")
		if courier != "near" {
			t.Fatalf("offered to %s, want near", courier)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM outbox WHERE event_type = ? AND aggregate_id = 'o1'`, domain.OfferCreatedType); got != 1 {
			t.Errorf("offer events = %d, want 1", got)
		}
		w.tick(ctx)
		w.tick(ctx)
		if got := w.count(ctx, `SELECT COUNT(*) FROM offers WHERE order_id = 'o1'`); got != 1 {
			t.Errorf("an order with an open offer got %d offers", got)
		}
	})

	t.Run("a rejected or expired offer goes to the next nearest courier, and nobody is asked twice", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.couriers.Place("b", north(200))
		w.couriers.Place("c", north(300))
		w.accept(ctx, "o1")
		w.tick(ctx)
		offer, courier := w.openOffer(ctx, "o1")
		if courier != "a" {
			t.Fatalf("first offer to %s, want a", courier)
		}
		if _, err := w.d.Respond(ctx, offer, "a", false); err != nil {
			t.Fatal(err)
		}
		w.tick(ctx) // a is free again, and nearest, but was asked
		_, courier = w.openOffer(ctx, "o1")
		if courier != "b" {
			t.Fatalf("after a rejection the offer went to %s, want b", courier)
		}
		w.clock.Advance(21 * time.Second) // b does not answer in time
		w.tick(ctx)                       // expires b's offer and, in the same tick, asks the next
		w.tick(ctx)
		offer, courier = w.openOffer(ctx, "o1")
		if courier != "c" {
			t.Fatalf("after an expiry the offer went to %s, want c", courier)
		}
		if _, err := w.d.Respond(ctx, offer, "c", false); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			w.clock.Advance(3 * time.Second)
			w.tick(ctx)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM offers WHERE order_id = 'o1' AND status = 'open'`); got != 0 {
			t.Errorf("everybody nearby was asked once, yet %d offers are open", got)
		}
		if got := w.query(ctx, `SELECT CONCAT(courier_id, ':', status) FROM offers WHERE order_id = 'o1' ORDER BY created_at, courier_id`); fmt.Sprint(got) != "[a:rejected b:expired c:rejected]" {
			t.Errorf("offers = %v", got)
		}
		if got := w.query(ctx, `SELECT state FROM dispatch_orders WHERE id = 'o1'`); fmt.Sprint(got) != "[waiting]" {
			t.Errorf("an order nobody is left to ask must stay waiting, got %v", got)
		}
	})

	t.Run("a courier who answers after the offer expired is refused", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.accept(ctx, "o1")
		w.tick(ctx)
		offer, _ := w.openOffer(ctx, "o1")
		w.clock.Advance(21 * time.Second)
		if _, err := w.d.Respond(ctx, offer, "a", true); err == nil || !isErr(err, domain.ErrOfferClosed) {
			t.Fatalf("answer after expiry: %v, want ErrOfferClosed", err)
		}
	})

	t.Run("only the courier an offer was made to can answer it", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.accept(ctx, "o1")
		w.tick(ctx)
		offer, _ := w.openOffer(ctx, "o1")
		if _, err := w.d.Respond(ctx, offer, "somebody-else", true); err == nil || !isErr(err, domain.ErrNotFound) {
			t.Fatalf("another courier answering: %v, want ErrNotFound", err)
		}
		if _, err := w.d.Respond(ctx, "no-such-offer", "a", true); err == nil || !isErr(err, domain.ErrNotFound) {
			t.Fatalf("unknown offer: %v, want ErrNotFound", err)
		}
		if _, err := w.d.Respond(ctx, offer, "a", true); err != nil {
			t.Fatal(err)
		}
		if _, err := w.d.Respond(ctx, offer, "a", true); err == nil || !isErr(err, domain.ErrOfferClosed) {
			t.Fatalf("answering twice: %v, want ErrOfferClosed", err)
		}
	})

	t.Run("accepting assigns the order and announces it; delivering frees the courier", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.accept(ctx, "o1")
		w.tick(ctx)
		w.accept(ctx, "o2") // accepted once o1 holds the only courier
		w.tick(ctx)
		offer, courier := w.openOffer(ctx, "o1")
		if courier != "a" {
			t.Fatal(courier)
		}
		if _, err := w.d.Respond(ctx, offer, "a", true); err != nil {
			t.Fatal(err)
		}
		if got := w.query(ctx, `SELECT CONCAT(state, ':', courier_id) FROM dispatch_orders WHERE id = 'o1'`); fmt.Sprint(got) != "[assigned:a]" {
			t.Errorf("o1 = %v", got)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM outbox WHERE event_type = ? AND aggregate_id = 'o1'`, domain.OrderAssignedType); got != 1 {
			t.Errorf("assigned events = %d, want 1", got)
		}
		for range 3 {
			w.tick(ctx)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM offers WHERE order_id = 'o2'`); got != 0 {
			t.Fatalf("the only courier is assigned, yet o2 got %d offers", got)
		}
		if err := w.d.HandleOrderEvent(ctx, w.event(domain.OrderDeliveredType, "o1", w.clock.Now())); err != nil {
			t.Fatal(err)
		}
		w.clock.Advance(3 * time.Second)
		w.tick(ctx)
		if _, courier := w.openOffer(ctx, "o2"); courier != "a" {
			t.Errorf("o2 offered to %s after a delivered o1, want a", courier)
		}
	})

	t.Run("a cancelled order withdraws its offer and frees the courier", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.accept(ctx, "o1")
		w.tick(ctx)
		w.accept(ctx, "o2")
		w.tick(ctx)
		if err := w.d.HandleOrderEvent(ctx, w.event(domain.OrderCancelledType, "o1", w.clock.Now())); err != nil {
			t.Fatal(err)
		}
		if got := w.query(ctx, `SELECT status FROM offers WHERE order_id = 'o1'`); fmt.Sprint(got) != "[withdrawn]" {
			t.Errorf("o1 offer = %v", got)
		}
		w.clock.Advance(3 * time.Second)
		w.tick(ctx)
		if _, courier := w.openOffer(ctx, "o2"); courier != "a" {
			t.Errorf("o2 offered to %s, want a", courier)
		}
	})

	t.Run("a courier never holds two offers or assignments, with many orders and few couriers", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		const orders, couriers, replicas = 40, 5, 4
		for i := range couriers {
			w.couriers.Place(domain.CourierID(fmt.Sprintf("c%d", i)), north(float64(100+i*50)))
		}
		for i := range orders {
			w.accept(ctx, fmt.Sprintf("o%02d", i))
		}
		ds := make([]*app.Dispatcher, replicas)
		for i := range ds {
			ds[i] = w.dispatcher()
		}
		for round := range 6 {
			var wg sync.WaitGroup
			for _, d := range ds {
				wg.Go(func() {
					if err := d.Tick(ctx); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			w.clock.Advance(3 * time.Second) // past the retry lease, so waiting orders are tried again
			w.assertOneEach(ctx, round)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM offers WHERE status = 'open'`); got != couriers {
			t.Fatalf("open offers = %d, want %d (one per courier)", got, couriers)
		}

		// All of them accept at once, while the loop keeps running.
		type open struct {
			id      domain.OfferID
			courier domain.CourierID
		}
		var opens []open
		for _, id := range w.query(ctx, `SELECT id FROM offers WHERE status = 'open'`) {
			var c string
			_ = db.QueryRowContext(ctx, `SELECT courier_id FROM offers WHERE id = ?`, id).Scan(&c)
			opens = append(opens, open{domain.OfferID(id), domain.CourierID(c)})
		}
		var wg sync.WaitGroup
		for _, o := range opens {
			wg.Go(func() {
				if _, err := w.d.Respond(ctx, o.id, o.courier, true); err != nil {
					t.Error(err)
				}
			})
		}
		for _, d := range ds {
			wg.Go(func() { _ = d.Tick(ctx) })
		}
		wg.Wait()
		for round := range 3 {
			for _, d := range ds {
				_ = d.Tick(ctx)
			}
			w.clock.Advance(3 * time.Second)
			w.assertOneEach(ctx, round)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM dispatch_orders WHERE state = 'assigned'`); got != couriers {
			t.Errorf("assigned orders = %d, want %d", got, couriers)
		}
		if got := w.count(ctx, `SELECT COUNT(DISTINCT courier_id) FROM dispatch_orders WHERE state = 'assigned'`); got != couriers {
			t.Errorf("assigned couriers = %d, want %d: a courier got two orders", got, couriers)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM offers WHERE status = 'open'`); got != 0 {
			t.Errorf("every courier is assigned, yet %d offers are open", got)
		}
	})

	t.Run("the same event twice, or the same order under another event, starts one round of offers", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.couriers.Place("b", north(200))
		e := w.accept(ctx, "o1")
		for range 2 {
			if err := w.d.HandleOrderEvent(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
		again := w.event(domain.OrderAcceptedType, "o1", e.OccurredAt)
		if err := w.d.HandleOrderEvent(ctx, again); err != nil {
			t.Fatal(err)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM dispatch_orders`); got != 1 {
			t.Fatalf("orders = %d, want 1", got)
		}
		for range 3 {
			w.tick(ctx)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM offers`); got != 1 {
			t.Errorf("offers = %d, want 1", got)
		}
		// Even after the order was assigned, a redelivery restarts nothing.
		offer, _ := w.openOffer(ctx, "o1")
		if _, err := w.d.Respond(ctx, offer, "a", true); err != nil {
			t.Fatal(err)
		}
		if err := w.d.HandleOrderEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
		if err := w.d.HandleOrderEvent(ctx, again); err != nil {
			t.Fatal(err)
		}
		w.clock.Advance(3 * time.Second)
		w.tick(ctx)
		if got := w.query(ctx, `SELECT state FROM dispatch_orders WHERE id = 'o1'`); fmt.Sprint(got) != "[assigned]" {
			t.Errorf("state after redelivery = %v, want assigned", got)
		}
	})

	t.Run("an order cancelled before its acceptance arrives is never offered", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		if err := w.d.HandleOrderEvent(ctx, w.event(domain.OrderCancelledType, "o1", w.clock.Now())); err != nil {
			t.Fatal(err)
		}
		w.accept(ctx, "o1")
		w.tick(ctx)
		if got := w.count(ctx, `SELECT COUNT(*) FROM offers`); got != 0 {
			t.Errorf("a cancelled order got %d offers", got)
		}
	})

	t.Run("events that are not about accepting or finishing an order are ignored; broken ones are invalid", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		if err := w.d.HandleOrderEvent(ctx, w.event("orders.order.preparing.v1", "o1", w.clock.Now())); err != nil {
			t.Fatal(err)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM dispatch_orders`); got != 0 {
			t.Errorf("a preparing event created %d orders", got)
		}
		bad := domain.Event{ID: uuid.NewString(), Type: domain.OrderAcceptedType, Payload: []byte(`{"order_id":"o1"}`)}
		if err := w.d.HandleOrderEvent(ctx, bad); !isErr(err, domain.ErrInvalid) {
			t.Errorf("an event without a pickup: %v, want ErrInvalid", err)
		}
	})

	t.Run("the first offer is counted once, within or late", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.accept(ctx, "fast")
		w.tick(ctx)
		if w.metrics.count(domain.FirstOfferWithin) != 1 || w.metrics.count(domain.FirstOfferLate) != 0 {
			t.Fatalf("after a prompt offer: %v", w.metrics.outcome)
		}
		offer, _ := w.openOffer(ctx, "fast")
		if _, err := w.d.Respond(ctx, offer, "a", false); err != nil {
			t.Fatal(err)
		}
		w.tick(ctx) // a second offer is not a first offer
		if w.metrics.count(domain.FirstOfferWithin) != 1 {
			t.Errorf("a retry was counted as a first offer: %v", w.metrics.outcome)
		}

		// With nobody nearby the order is late once the target passes, counted once, and the
		// eventual offer does not count it again.
		w.accept(ctx, "slow")
		w.couriers.Err = fmt.Errorf("courier-location is down")
		w.clock.Advance(31 * time.Second)
		_ = w.d.Tick(ctx)
		_ = w.d.Tick(ctx)
		if got := w.metrics.count(domain.FirstOfferLate); got != 1 {
			t.Fatalf("late orders = %d after the target passed, want 1", got)
		}
		w.couriers.Err = nil
		w.couriers.Place("b", north(100))
		w.clock.Advance(3 * time.Second)
		w.tick(ctx)
		if w.metrics.count(domain.FirstOfferLate) != 1 || w.metrics.count(domain.FirstOfferWithin) != 1 {
			t.Errorf("a late order was counted twice: %v", w.metrics.outcome)
		}
	})

	t.Run("offers and assignments are announced from the outbox, once, and a failed publish leaves them pending", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		w.couriers.Place("a", north(100))
		w.accept(ctx, "o1")
		w.tick(ctx)
		offer, _ := w.openOffer(ctx, "o1")
		w.clock.Advance(time.Second) // the courier takes a moment: events are announced in the order they happened
		if _, err := w.d.Respond(ctx, offer, "a", true); err != nil {
			t.Fatal(err)
		}
		if age, err := w.store.OldestPendingAge(ctx); err != nil || age <= 0 {
			t.Fatalf("oldest pending age = %v, %v; two events wait", age, err)
		}
		relay := &app.Relay{Outbox: w.store, Publisher: failingPublisher{}, BatchSize: 10, Interval: time.Second, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		if n, err := relay.PublishOnce(ctx); err == nil || n != 0 {
			t.Fatalf("a failing bus: published %d, err %v; want 0 and an error", n, err)
		}
		if got := w.count(ctx, `SELECT COUNT(*) FROM outbox WHERE published_at IS NULL`); got != 2 {
			t.Fatalf("pending after a failed publish = %d, want 2", got)
		}
		rec := &recordingPublisher{}
		relay.Publisher = rec
		if n, err := relay.PublishOnce(ctx); err != nil || n != 2 {
			t.Fatalf("published %d, err %v; want 2", n, err)
		}
		if fmt.Sprint(rec.types) != fmt.Sprint([]string{domain.OfferCreatedType, domain.OrderAssignedType}) {
			t.Errorf("announced %v, want the offer, then the assignment", rec.types)
		}
		if n, _ := relay.PublishOnce(ctx); n != 0 {
			t.Errorf("a second pass published %d events again", n)
		}
		if age, err := w.store.OldestPendingAge(ctx); err != nil || age != 0 {
			t.Errorf("oldest pending age = %v, %v; nothing waits", age, err)
		}
	})

	t.Run("the age of the oldest unassigned order is reported per city", func(t *testing.T) {
		w := newWorld(ctx, t, db)
		ages, err := w.store.OldestUnassigned(ctx, w.clock.Now())
		if err != nil || len(ages) != 0 {
			t.Fatalf("empty: %v, %v", ages, err)
		}
		w.accept(ctx, "o1")
		w.clock.Advance(7 * time.Minute)
		w.accept(ctx, "o2")
		ages, err = w.store.OldestUnassigned(ctx, w.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		if got := ages["madrid"]; got < 7*time.Minute || got > 7*time.Minute+time.Second {
			t.Errorf("oldest = %v, want 7m", got)
		}
		keys := make([]string, 0, len(ages))
		for k := range ages {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if fmt.Sprint(keys) != "[madrid]" {
			t.Errorf("cities = %v", keys)
		}
	})
}

type failingPublisher struct{}

func (failingPublisher) Publish(context.Context, domain.Event) error { return errors.New("bus down") }

type recordingPublisher struct{ types []string }

func (r *recordingPublisher) Publish(_ context.Context, e domain.Event) error {
	r.types = append(r.types, e.Type)
	return nil
}

// assertOneEach checks the invariant: no courier holds two open offers or assignments.
func (w *world) assertOneEach(ctx context.Context, round int) {
	w.t.Helper()
	if got := w.query(ctx, `SELECT courier_id FROM offers WHERE status IN ('open', 'accepted') GROUP BY courier_id HAVING COUNT(*) > 1`); len(got) > 0 {
		w.t.Fatalf("round %d: couriers with two open offers or assignments: %v", round, got)
	}
	if got := w.query(ctx, `SELECT courier_id FROM courier_holds GROUP BY courier_id HAVING COUNT(*) > 1`); len(got) > 0 {
		w.t.Fatalf("round %d: couriers held twice: %v", round, got)
	}
	if got := w.query(ctx, `SELECT order_id FROM offers WHERE status = 'open' GROUP BY order_id HAVING COUNT(*) > 1`); len(got) > 0 {
		w.t.Fatalf("round %d: orders with two open offers: %v", round, got)
	}
}

func isErr(err, target error) bool { return errors.Is(err, target) }
