package natsfeed_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/adapters/natsfeed"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
)

type nopMetrics struct{}

func (nopMetrics) Received(string) {}
func (nopMetrics) Malformed()      {}
func (nopMetrics) Changed(string)  {}
func (nopMetrics) Streamed(string) {}
func (nopMetrics) Dropped()        {}

func publish(t *testing.T, js jetstream.JetStream, typ string, payload any) {
	t.Helper()
	b, _ := json.Marshal(payload)
	data, _ := json.Marshal(map[string]any{"id": typ + time.Now().String(), "type": typ, "occurred_at": time.Now(), "payload": json.RawMessage(b)})
	if _, err := js.PublishMsg(context.Background(), &nats.Msg{Subject: typ, Data: data}); err != nil {
		t.Fatal(err)
	}
}

func orderEvent(id, state string) map[string]any {
	return map[string]any{"order_id": id, "shop_id": "s", "state": state,
		"pickup": map[string]float64{"lat": 40.4, "lng": -3.7}, "dropoff": map[string]float64{"lat": 40.5, "lng": -3.6}}
}

func ensure(t *testing.T, js jetstream.JetStream, name, subjects string) {
	t.Helper()
	if _, err := js.CreateOrUpdateStream(context.Background(), jetstream.StreamConfig{Name: name, Subjects: []string{subjects}}); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A view that starts after the city has been busy learns the open orders and the couriers from the
// history on the bus, is ready only then, and follows the live events afterwards.
func TestAStartedViewKnowsTheCityFromTheBusHistoryAndFollowsItLive(t *testing.T) {
	nc, err := nats.Connect(testinfra.NATS(t))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ensure(t, js, natsfeed.OrdersStream, "orders.>")
	ensure(t, js, natsfeed.DispatchStream, "dispatch.>")
	ensure(t, js, natsfeed.PositionsStream, "courier-location.>")

	publish(t, js, "orders.order.placed.v1", orderEvent("o1", "placed"))
	publish(t, js, "orders.order.placed.v1", orderEvent("o2", "placed"))
	publish(t, js, "orders.order.delivered.v1", orderEvent("o2", "delivered"))
	publish(t, js, "dispatch.order.assigned.v1", map[string]string{"order_id": "o1", "courier_id": "c1"})
	publish(t, js, "dispatch.offer.created.v1", map[string]string{"order_id": "o1", "courier_id": "c1"}) // not drawn
	publish(t, js, "courier-location.position.recorded.v1", map[string]any{"courier_id": "c1", "lat": 40.41, "lng": -3.71, "recorded_at": time.Now()})

	view := app.New(app.DefaultSettings(), time.Now, nopMetrics{})
	feed := natsfeed.New(js, []natsfeed.Source{
		{Stream: natsfeed.OrdersStream, Subject: natsfeed.OrderSubject, Replay: time.Hour},
		{Stream: natsfeed.DispatchStream, Subject: natsfeed.AssignedSubject, Replay: time.Hour},
		{Stream: natsfeed.PositionsStream, Subject: natsfeed.PositionSubject, Replay: 2 * time.Minute},
	}, view, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- feed.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	eventually(t, "the history to be read", feed.CaughtUp)
	snap, sub, err := view.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if len(snap.Orders) != 1 || snap.Orders[0].ID != "o1" || snap.Orders[0].Courier != "c1" {
		t.Fatalf("orders after the history: %+v", snap.Orders)
	}
	if len(snap.Couriers) != 1 || snap.Couriers[0].ID != "c1" {
		t.Fatalf("couriers after the history: %+v", snap.Couriers)
	}

	publish(t, js, "orders.order.placed.v1", orderEvent("o3", "placed"))
	select {
	case c := <-sub.Changes():
		if c.Kind != domain.ChangeOrderOpened || c.Order.ID != "o3" {
			t.Fatalf("live change = %+v", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a live event did not reach the view")
	}
}

func TestAViewWaitsForStreamsThatAppearLaterAndIsReadyOnceTheyAreRead(t *testing.T) {
	nc, err := nats.Connect(testinfra.NATS(t))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ensure(t, js, natsfeed.OrdersStream, "orders.>")
	view := app.New(app.DefaultSettings(), time.Now, nopMetrics{})
	feed := natsfeed.New(js, []natsfeed.Source{
		{Stream: natsfeed.OrdersStream, Subject: natsfeed.OrderSubject, Replay: time.Hour},
		{Stream: natsfeed.DispatchStream, Subject: natsfeed.AssignedSubject, Replay: time.Hour},
	}, view, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- feed.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	time.Sleep(time.Second)
	if feed.CaughtUp() {
		t.Fatal("caught up although a stream does not exist yet")
	}
	ensure(t, js, natsfeed.DispatchStream, "dispatch.>")
	eventually(t, "both streams to be read", feed.CaughtUp)

	_, sub, err := view.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	publish(t, js, "dispatch.order.assigned.v1", map[string]string{"order_id": "o9", "courier_id": "c9"})
	publish(t, js, "orders.order.accepted.v1", orderEvent("o9", "accepted"))
	select {
	case c := <-sub.Changes():
		if c.Kind != domain.ChangeOrderOpened || c.Order.Courier != "c9" {
			t.Fatalf("change = %+v", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived")
	}
}
