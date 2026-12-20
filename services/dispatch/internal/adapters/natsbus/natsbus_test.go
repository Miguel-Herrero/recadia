package natsbus_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

type calls struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *calls) add(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n[id]++
	return c.n[id]
}

func (c *calls) get(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[id]
}

func TestConsumerRetriesFailuresDropsInvalidEventsAndSkipsOtherSubjects(t *testing.T) {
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
	stream, err := natsbus.EnsureStream(ctx, js, "ORDERS", "orders.>")
	if err != nil {
		t.Fatal(err)
	}
	pub := natsbus.NewPublisher(js)
	for _, e := range []domain.Event{
		{ID: "ok", Type: "orders.order.accepted.v1"},
		{ID: "flaky", Type: "orders.order.accepted.v1"},
		{ID: "bad", Type: "orders.order.cancelled.v1"},
		{ID: "elsewhere", Type: "orders.invoice.issued.v1"}, // not orders.order.<state>.v1
	} {
		e.Payload = []byte(`{}`)
		e.OccurredAt = time.Now()
		if err := pub.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	seen := &calls{n: map[string]int{}}
	handler := func(_ context.Context, e domain.Event) error {
		n := seen.add(e.ID)
		switch {
		case e.ID == "bad":
			return fmt.Errorf("%w: cannot be read", domain.ErrInvalid)
		case e.ID == "flaky" && n == 1:
			return errors.New("database unavailable")
		}
		return nil
	}
	cc, err := natsbus.Consume(ctx, stream, natsbus.ConsumerConfig{
		Durable: "dispatch-test", Subject: "orders.order.*.v1", MaxDeliver: 5, AckWait: 5 * time.Second, Backoff: 200 * time.Millisecond,
	}, handler, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cc.Stop)

	deadline := time.Now().Add(10 * time.Second)
	for seen.get("flaky") < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond) // long enough for a wrong redelivery of "bad" or "ok" to show
	for id, want := range map[string]int{"ok": 1, "flaky": 2, "bad": 1, "elsewhere": 0} {
		if got := seen.get(id); got != want {
			t.Errorf("%s was handled %d times, want %d", id, got, want)
		}
	}
}

func TestPublishingTheSameEventIDTwiceMakesOneMessage(t *testing.T) {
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
	stream, err := natsbus.EnsureStream(ctx, js, "DISPATCH", "dispatch.>")
	if err != nil {
		t.Fatal(err)
	}
	pub := natsbus.NewPublisher(js)
	e := domain.Event{ID: "e1", Type: domain.OfferCreatedType, AggregateID: "o1", OccurredAt: time.Now(), Payload: []byte(`{"order_id":"o1"}`)}
	for range 2 {
		if err := pub.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Msgs != 1 {
		t.Errorf("stream holds %d messages after publishing one event twice, want 1", info.State.Msgs)
	}
}
