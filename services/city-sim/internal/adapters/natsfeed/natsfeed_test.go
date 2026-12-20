package natsfeed_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/natsfeed"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

func event(t *testing.T, id, typ string, payload map[string]string) []byte {
	t.Helper()
	p, _ := json.Marshal(payload)
	b, err := json.Marshal(map[string]any{"id": id, "type": typ, "occurred_at": time.Now().UTC(), "payload": json.RawMessage(p)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOffersAreDeliveredOncePerEventAndNothingElse(t *testing.T) {
	url := testinfra.NATS(t)
	feed, err := natsfeed.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	var mu sync.Mutex
	var got []ports.Offer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := feed.Subscribe(ctx, func(o ports.Offer) { mu.Lock(); got = append(got, o); mu.Unlock() }); err != nil {
		t.Fatal(err)
	}

	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	offer := event(t, "e1", "dispatch.offer.created.v1", map[string]string{"order_id": "o1", "courier_id": "c1", "offer_id": "f1"})
	before := time.Now()
	for _, m := range []struct {
		subject string
		data    []byte
	}{
		{"dispatch.offer.created.v1", offer},
		{"dispatch.offer.created.v1", offer}, // the same event again
		{"dispatch.offer.created.v1", event(t, "e2", "dispatch.offer.created.v1", map[string]string{"order_id": "o2", "courier_id": "c2", "offer_id": "f2"})},
		{"dispatch.order.assigned.v1", event(t, "e3", "dispatch.order.assigned.v1", map[string]string{"order_id": "o1", "courier_id": "c1"})},
		{"dispatch.offer.created.v1", []byte("not json")},
	} {
		if err := nc.Publish(m.subject, m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // anything extra would have arrived by now
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0].OrderID != "o1" || got[0].CourierID != "c1" || got[0].ID != "f1" || got[1].OrderID != "o2" {
		t.Fatalf("offers %+v, want f1 for o1 once and f2 for o2", got)
	}
	if got[0].SeenAt.Before(before) {
		t.Errorf("seen at %s, before it was published at %s", got[0].SeenAt, before)
	}
}
