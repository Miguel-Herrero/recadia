package app_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/ports"
)

type counts struct {
	mu        sync.Mutex
	received  map[string]int
	changed   map[string]int
	streamed  map[string]int
	malformed int
	dropped   int
}

func newCounts() *counts {
	return &counts{received: map[string]int{}, changed: map[string]int{}, streamed: map[string]int{}}
}
func (c *counts) Received(k string) { c.mu.Lock(); c.received[k]++; c.mu.Unlock() }
func (c *counts) Malformed()        { c.mu.Lock(); c.malformed++; c.mu.Unlock() }
func (c *counts) Changed(k string)  { c.mu.Lock(); c.changed[k]++; c.mu.Unlock() }
func (c *counts) Streamed(k string) { c.mu.Lock(); c.streamed[k]++; c.mu.Unlock() }
func (c *counts) Dropped()          { c.mu.Lock(); c.dropped++; c.mu.Unlock() }

var t0 = time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func setup(t *testing.T) (*app.View, *clock, *counts) {
	t.Helper()
	clk := &clock{now: t0}
	m := newCounts()
	return app.New(app.DefaultSettings(), clk.Now, m), clk, m
}

func fact(t *testing.T, typ string, at time.Time, payload any) domain.Fact {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return domain.Fact{ID: fmt.Sprintf("%s-%d", typ, at.UnixNano()), Type: typ, OccurredAt: at, Payload: b}
}

func pos(t *testing.T, id string, lat float64, at time.Time) domain.Fact {
	return fact(t, domain.PositionRecordedType, at, map[string]any{"courier_id": id, "lat": lat, "lng": -3.7, "recorded_at": at})
}

func orderEv(t *testing.T, id, state string, at time.Time) domain.Fact {
	return fact(t, "orders.order."+state+".v1", at, map[string]any{
		"order_id": id, "shop_id": "shop-1", "customer_id": "never-shown", "state": state,
		"pickup": map[string]float64{"lat": 40.41, "lng": -3.70}, "dropoff": map[string]float64{"lat": 40.43, "lng": -3.68},
	})
}

func assigned(t *testing.T, order, courier string, at time.Time) domain.Fact {
	return fact(t, domain.OrderAssignedType, at, map[string]any{"order_id": order, "courier_id": courier})
}

func apply(t *testing.T, v *app.View, fs ...domain.Fact) {
	t.Helper()
	for _, f := range fs {
		if err := v.Apply(f); err != nil {
			t.Fatalf("apply %s: %v", f.Type, err)
		}
	}
}

// drain returns what is waiting on a subscription, without blocking.
func drain(s ports.Subscription) []domain.Change {
	var out []domain.Change
	for {
		select {
		case c, ok := <-s.Changes():
			if !ok {
				return out
			}
			out = append(out, c)
		default:
			return out
		}
	}
}

func kinds(cs []domain.Change) []string {
	var k []string
	for _, c := range cs {
		k = append(k, c.Kind)
	}
	return k
}

func TestAnOrdersWholeLifeIsTold(t *testing.T) {
	v, clk, m := setup(t)
	_, sub, err := v.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	apply(t, v,
		orderEv(t, "o1", "placed", clk.now),
		orderEv(t, "o1", "accepted", clk.now),
		assigned(t, "o1", "c1", clk.now),
		orderEv(t, "o1", "preparing", clk.now),
		orderEv(t, "o1", "picked_up", clk.now),
		orderEv(t, "o1", "delivered", clk.now),
	)
	got := drain(sub)
	want := []string{domain.ChangeOrderOpened, domain.ChangeOrderUpdated, domain.ChangeAssigned, domain.ChangeOrderUpdated, domain.ChangeOrderUpdated, domain.ChangeOrderClosed}
	if fmt.Sprint(kinds(got)) != fmt.Sprint(want) {
		t.Fatalf("changes = %v, want %v", kinds(got), want)
	}
	if got[0].Order.Dropoff != nil {
		t.Error("the customer's door was drawn before a courier had the order")
	}
	if got[2].Order.Courier != "c1" {
		t.Errorf("assignment carries courier %q", got[2].Order.Courier)
	}
	if got[4].Order.Dropoff == nil || got[4].Order.Courier != "c1" {
		t.Errorf("a picked-up order must show where it goes and who carries it: %+v", got[4].Order)
	}
	if got[5].ID != "o1" || got[5].State != domain.StateDelivered {
		t.Errorf("closed change = %+v", got[5])
	}
	snap, _, _ := v.Subscribe()
	if len(snap.Orders) != 0 {
		t.Errorf("a delivered order is still on the map: %+v", snap.Orders)
	}
	if m.received["order"] != 5 || m.received["assignment"] != 1 {
		t.Errorf("received = %v", m.received)
	}
}

func TestACancelledOrderIsRemovedToo(t *testing.T) {
	v, clk, _ := setup(t)
	_, sub, _ := v.Subscribe()
	apply(t, v, orderEv(t, "o1", "placed", clk.now), orderEv(t, "o1", "cancelled", clk.now))
	got := drain(sub)
	if len(got) != 2 || got[1].Kind != domain.ChangeOrderClosed || got[1].State != domain.StateCancelled {
		t.Fatalf("changes = %+v", got)
	}
}

func TestLateAndRepeatedEventsChangeNothing(t *testing.T) {
	v, clk, _ := setup(t)
	apply(t, v, orderEv(t, "o1", "accepted", clk.now), orderEv(t, "o1", "picked_up", clk.now))
	_, sub, _ := v.Subscribe()
	apply(t, v,
		orderEv(t, "o1", "accepted", clk.now), // delivered twice, or arriving late
		orderEv(t, "o1", "picked_up", clk.now),
		orderEv(t, "o1", "delivered", clk.now),
		orderEv(t, "o1", "placed", clk.now), // after the end: must not bring it back
		orderEv(t, "o1", "delivered", clk.now),
	)
	if got := kinds(drain(sub)); fmt.Sprint(got) != fmt.Sprint([]string{domain.ChangeOrderClosed}) {
		t.Fatalf("changes = %v", got)
	}
	if v.Open() != 0 {
		t.Fatalf("%d orders open", v.Open())
	}
}

func TestAnAssignmentThatArrivesBeforeItsOrderIsNotLost(t *testing.T) {
	v, clk, _ := setup(t)
	_, sub, _ := v.Subscribe()
	apply(t, v, assigned(t, "o1", "c9", clk.now), orderEv(t, "o1", "accepted", clk.now))
	got := drain(sub)
	if len(got) != 1 || got[0].Kind != domain.ChangeOrderOpened || got[0].Order.Courier != "c9" {
		t.Fatalf("changes = %+v", got)
	}
}

func TestPositionsAreCoalescedToOnePerCourierPerSecond(t *testing.T) {
	v, clk, m := setup(t)
	_, sub, _ := v.Subscribe()
	// Two couriers report every 100 ms for 30 s, the flush runs every 250 ms.
	type sent struct {
		at  time.Time
		lat float64
	}
	bySecond := map[string][]sent{}
	reports := 0
	for step := 0; step <= 300; step++ {
		clk.now = t0.Add(time.Duration(step) * 100 * time.Millisecond)
		for _, id := range []string{"a", "b"} {
			apply(t, v, pos(t, id, 40+float64(step)/1000, clk.now))
			reports++
		}
		if step%5 == 0 || step%3 == 0 {
			v.Flush(clk.now)
		}
		for _, c := range drain(sub) {
			if c.Kind == domain.ChangePosition {
				bySecond[c.Courier.ID] = append(bySecond[c.Courier.ID], sent{at: clk.now, lat: c.Courier.Lat})
			}
		}
	}
	for id, list := range bySecond {
		for i := 1; i < len(list); i++ {
			if gap := list[i].at.Sub(list[i-1].at); gap < time.Second {
				t.Fatalf("courier %s: two updates %s apart", id, gap)
			}
		}
		if len(list) < 25 {
			t.Errorf("courier %s: only %d updates in 30 s, the browser would see a frozen dot", id, len(list))
		}
	}
	if m.changed["position"] >= reports/5 {
		t.Errorf("%d position changes for %d reports: not coalesced", m.changed["position"], reports)
	}
}

func TestACoalescedPositionIsTheLatestNotTheFirst(t *testing.T) {
	v, clk, _ := setup(t)
	_, sub, _ := v.Subscribe()
	apply(t, v, pos(t, "a", 40.0, clk.now))
	for i := 1; i <= 5; i++ {
		clk.now = t0.Add(time.Duration(i) * 100 * time.Millisecond)
		apply(t, v, pos(t, "a", 40.0+float64(i), clk.now))
	}
	if got := drain(sub); len(got) != 1 || got[0].Courier.Lat != 40.0 {
		t.Fatalf("first second: %+v", got)
	}
	clk.now = t0.Add(time.Second)
	v.Flush(clk.now)
	got := drain(sub)
	if len(got) != 1 || got[0].Courier.Lat != 45.0 {
		t.Fatalf("after the throttle: %+v", got)
	}
	v.Flush(clk.now.Add(5 * time.Second))
	if got := drain(sub); len(got) != 0 {
		t.Fatalf("nothing new happened, yet %+v", got)
	}
}

func TestPositionsOutOfOrderOrRepeatedAreIgnored(t *testing.T) {
	v, clk, _ := setup(t)
	apply(t, v, pos(t, "a", 40.5, clk.now))
	apply(t, v, pos(t, "a", 40.1, clk.now.Add(-2*time.Second)), pos(t, "a", 40.5, clk.now))
	snap, _, _ := v.Subscribe()
	if len(snap.Couriers) != 1 || snap.Couriers[0].Lat != 40.5 {
		t.Fatalf("snapshot = %+v", snap.Couriers)
	}
}

func TestANewBrowserSeesTheCurrentStateNotAnEmptyMap(t *testing.T) {
	v, clk, _ := setup(t)
	apply(t, v, orderEv(t, "o1", "placed", clk.now), orderEv(t, "o2", "placed", clk.now), orderEv(t, "o2", "delivered", clk.now),
		assigned(t, "o1", "a", clk.now), pos(t, "a", 40.2, clk.now), pos(t, "b", 40.3, clk.now))
	// Within the throttle, so browsers already connected have not been told about it yet.
	clk.now = clk.now.Add(300 * time.Millisecond)
	apply(t, v, pos(t, "a", 40.25, clk.now))

	snap, sub, err := v.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if len(snap.Couriers) != 2 || snap.Couriers[0].Lat != 40.25 || snap.Couriers[1].ID != "b" {
		t.Errorf("couriers = %+v", snap.Couriers)
	}
	if len(snap.Orders) != 1 || snap.Orders[0].ID != "o1" || snap.Orders[0].Courier != "a" {
		t.Errorf("orders = %+v", snap.Orders)
	}
	// Nothing is lost between the snapshot and the first change.
	apply(t, v, orderEv(t, "o3", "placed", clk.now))
	if got := kinds(drain(sub)); fmt.Sprint(got) != fmt.Sprint([]string{domain.ChangeOrderOpened}) {
		t.Errorf("changes after the snapshot = %v", got)
	}
}

func TestACourierWhoStopsReportingLeavesTheMap(t *testing.T) {
	v, clk, _ := setup(t)
	apply(t, v, pos(t, "a", 40, clk.now))
	_, sub, _ := v.Subscribe()
	v.Flush(clk.now.Add(time.Minute))
	if got := drain(sub); len(got) != 0 {
		t.Fatalf("too early: %+v", got)
	}
	v.Flush(clk.now.Add(3 * time.Minute))
	got := drain(sub)
	if len(got) != 1 || got[0].Kind != domain.ChangeCourierGone || got[0].ID != "a" {
		t.Fatalf("changes = %+v", got)
	}
	if snap, _, _ := v.Subscribe(); len(snap.Couriers) != 0 {
		t.Errorf("snapshot = %+v", snap.Couriers)
	}
}

func TestPositionsFromHistoryAreNotShown(t *testing.T) {
	v, clk, _ := setup(t)
	apply(t, v, pos(t, "a", 40, clk.now.Add(-10*time.Minute)))
	if snap, _, _ := v.Subscribe(); len(snap.Couriers) != 0 {
		t.Fatalf("a courier of ten minutes ago is on the map: %+v", snap.Couriers)
	}
}

func TestASlowBrowserIsCutOffAndTheOthersCarryOn(t *testing.T) {
	clk := &clock{now: t0}
	m := newCounts()
	set := app.DefaultSettings()
	set.Buffer = 3
	v := app.New(set, clk.Now, m)
	_, slow, _ := v.Subscribe()
	_, fast, _ := v.Subscribe()
	for i := 0; i < 6; i++ {
		apply(t, v, orderEv(t, fmt.Sprintf("o%d", i), "placed", clk.now))
		if i < 3 {
			if got := drain(fast); len(got) != 1 {
				t.Fatalf("fast browser got %d", len(got))
			}
		} else {
			drain(fast)
		}
	}
	got := drain(slow)
	if len(got) != 3 {
		t.Fatalf("slow browser kept %d changes", len(got))
	}
	if _, ok := <-slow.Changes(); ok {
		t.Fatal("the slow browser's stream is still open")
	}
	if m.dropped != 1 || v.Clients() != 1 {
		t.Errorf("dropped %d, clients %d", m.dropped, v.Clients())
	}
	slow.Close() // closing a cut-off subscription is harmless
}

func TestShuttingDownClosesEveryStreamAndRefusesNewOnes(t *testing.T) {
	v, _, _ := setup(t)
	_, sub, _ := v.Subscribe()
	v.CloseAll()
	if _, ok := <-sub.Changes(); ok {
		t.Fatal("stream still open")
	}
	if _, _, err := v.Subscribe(); !errors.Is(err, ports.ErrClosed) {
		t.Fatalf("err = %v", err)
	}
}

func TestTheNumberOfBrowsersIsBounded(t *testing.T) {
	clk := &clock{now: t0}
	set := app.DefaultSettings()
	set.MaxClients = 2
	v := app.New(set, clk.Now, newCounts())
	for i := 0; i < 2; i++ {
		if _, _, err := v.Subscribe(); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := v.Subscribe(); !errors.Is(err, ports.ErrTooManyClients) {
		t.Fatalf("err = %v", err)
	}
}

func TestEventsThatCannotBeReadAreCountedAndReported(t *testing.T) {
	v, clk, m := setup(t)
	bad := []domain.Fact{
		{ID: "1", Type: domain.PositionRecordedType, Payload: []byte(`{`), OccurredAt: clk.now},
		{ID: "2", Type: domain.PositionRecordedType, Payload: []byte(`{"courier_id":"a","lat":99,"lng":0,"recorded_at":"2026-12-21T20:00:00Z"}`)},
		{ID: "3", Type: "orders.order.placed.v1", Payload: []byte(`{"order_id":"o","pickup":{"lat":0,"lng":0}}`)},
		{ID: "4", Type: domain.OrderAssignedType, Payload: []byte(`{"order_id":"o"}`)},
	}
	for _, f := range bad {
		if err := v.Apply(f); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v", f.ID, err)
		}
	}
	if m.malformed != len(bad) {
		t.Errorf("malformed = %d", m.malformed)
	}
	for _, typ := range []string{"dispatch.offer.created.v1", "orders.order.teleported.v1", "something.else.v3"} {
		if err := v.Apply(domain.Fact{ID: "x", Type: typ, Payload: []byte(`{}`)}); err != nil {
			t.Errorf("%s should be ignored, got %v", typ, err)
		}
	}
	if m.malformed != len(bad) {
		t.Errorf("an ignored type was counted as malformed")
	}
}
