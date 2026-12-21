package natsbus_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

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
	cc, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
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

func TestConsumerCountsEventsItGivesUpOn(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	prev := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(prev) })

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
	const eventType = "orders.order.accepted.v1"
	if err := natsbus.NewPublisher(js).Publish(ctx, domain.Event{ID: "always-fails", Type: eventType}); err != nil {
		t.Fatal(err)
	}

	var attempts atomic.Int64
	const maxDeliver = 3
	cc, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
		Durable: "giveup", Subject: eventType,
		MaxDeliver: maxDeliver, AckWait: time.Second, Backoff: 50 * time.Millisecond,
	}, func(context.Context, domain.Event) error {
		attempts.Add(1)
		return errors.New("always failing")
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cc.Stop)

	var got int64
	deadline := time.Now().Add(15 * time.Second)
	for got == 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		got = givenUpCount(t, reader, eventType, "max_deliveries")
	}
	if got != 1 {
		t.Fatalf("given-up count for %s = %d, want 1", eventType, got)
	}
	time.Sleep(time.Second) // no further attempt after giving up
	if n := attempts.Load(); n != maxDeliver {
		t.Errorf("handler called %d times, want MaxDeliver = %d", n, maxDeliver)
	}
}

// An event whose last attempt the consumer never saw end (a hung handler, a crash) is known only by
// JetStream's advisory: it is counted with its type read back from the stream, and only once.
func TestConsumerCountsEventsFromTheMaxDeliveriesAdvisory(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	prev := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(prev) })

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
	const eventType = "orders.order.cancelled.v1"
	if err := natsbus.NewPublisher(js).Publish(ctx, domain.Event{ID: "hung-forever", Type: eventType}); err != nil {
		t.Fatal(err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The consumer's subject matches nothing published, so the message is never delivered to it:
	// the advisory is the only thing that reports it.
	cc, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
		Durable: "advisory", Subject: "orders.nothing.v1", MaxDeliver: 3, AckWait: time.Second, Backoff: 50 * time.Millisecond,
	}, func(context.Context, domain.Event) error { return nil }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cc.Stop)

	advisory := fmt.Sprintf(`{"type":"io.nats.jetstream.advisory.v1.max_deliver","stream":"ORDERS","consumer":"advisory","stream_seq":%d,"deliveries":3}`, info.State.LastSeq)
	for range 2 { // the second is the same event reported again: it must not count twice
		if err := nc.Publish("$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.ORDERS.advisory", []byte(advisory)); err != nil {
			t.Fatal(err)
		}
	}
	var got int64
	deadline := time.Now().Add(10 * time.Second)
	for got == 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		got = givenUpCount(t, reader, eventType, "max_deliveries_advisory")
	}
	time.Sleep(500 * time.Millisecond) // long enough for a wrong second count to show
	if got = givenUpCount(t, reader, eventType, "max_deliveries_advisory"); got != 1 {
		t.Fatalf("advisory-counted events for %s = %d, want 1", eventType, got)
	}
}

func givenUpCount(t *testing.T, r sdkmetric.Reader, eventType, reason string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if m.Name != natsbus.GivenUpMetric || !ok {
				continue
			}
			for _, dp := range sum.DataPoints {
				et, _ := dp.Attributes.Value("event_type")
				rs, _ := dp.Attributes.Value("reason")
				if et.AsString() == eventType && rs.AsString() == reason {
					return dp.Value
				}
			}
		}
	}
	return 0
}
