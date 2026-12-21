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

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

func TestPublishDeduplicatesAndConsumerRetries(t *testing.T) {
	nc, err := nats.Connect(testinfra.NATS(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	stream, err := natsbus.EnsureStream(ctx, js, "TEST", "test")
	if err != nil {
		t.Fatal(err)
	}

	item, _ := domain.NewItem("item-1", "Bread", "bakery", time.Now())
	e, _ := domain.NewItemCreated("event-1", item)
	pub := natsbus.NewPublisher(js, "test")
	for range 3 {
		if err := pub.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Msgs != 1 {
		t.Fatalf("stream has %d messages, want 1 (same event ID published three times)", info.State.Msgs)
	}

	var mu sync.Mutex
	attempts := 0
	done := make(chan domain.Event, 1)
	handler := func(_ context.Context, got domain.Event) error {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts == 1 {
			return errors.New("transient failure")
		}
		done <- got
		return nil
	}
	cc, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
		Durable: "test", Subject: natsbus.Subject("test", domain.ItemCreatedType),
		MaxDeliver: 5, AckWait: 5 * time.Second, Backoff: 100 * time.Millisecond,
	}, handler, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cc.Stop)

	select {
	case got := <-done:
		if got.ID != e.ID || string(got.Payload) != string(e.Payload) {
			t.Errorf("got %+v, want %+v", got, e)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("event not redelivered after a failure")
	}
}

func TestConsumerCountsEventsItGivesUpOn(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	prev := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(prev) })

	nc, err := nats.Connect(testinfra.NATS(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, _ := jetstream.New(nc)
	ctx := context.Background()
	stream, err := natsbus.EnsureStream(ctx, js, "TEST", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := natsbus.NewPublisher(js, "test").Publish(ctx, domain.Event{ID: "always-fails", Type: domain.ItemCreatedType, Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int64
	const maxDeliver = 3
	cc, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
		Durable: "test", Subject: natsbus.Subject("test", domain.ItemCreatedType),
		MaxDeliver: maxDeliver, AckWait: time.Second, Backoff: 50 * time.Millisecond,
	}, func(context.Context, domain.Event) error {
		calls.Add(1)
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
		got = givenUpCount(t, reader, domain.ItemCreatedType, "max_deliveries")
	}
	if got != 1 {
		t.Fatalf("given-up count for %s = %d, want 1", domain.ItemCreatedType, got)
	}
	time.Sleep(time.Second) // no further attempt after giving up
	if n := calls.Load(); n != maxDeliver {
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

	nc, err := nats.Connect(testinfra.NATS(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, _ := jetstream.New(nc)
	ctx := context.Background()
	stream, err := natsbus.EnsureStream(ctx, js, "TEST", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := natsbus.NewPublisher(js, "test").Publish(ctx, domain.Event{ID: "hung-forever", Type: domain.ItemCreatedType, Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The consumer's subject matches nothing published, so the message is never delivered to it:
	// the advisory is the only thing that reports it.
	cc, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
		Durable: "advisory", Subject: "test.nothing", MaxDeliver: 3, AckWait: time.Second, Backoff: 50 * time.Millisecond,
	}, func(context.Context, domain.Event) error { return nil }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cc.Stop)

	advisory := fmt.Sprintf(`{"type":"io.nats.jetstream.advisory.v1.max_deliver","stream":"TEST","consumer":"advisory","stream_seq":%d,"deliveries":3}`, info.State.LastSeq)
	for range 2 { // the second is the same event reported again: it must not count twice
		if err := nc.Publish("$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.TEST.advisory", []byte(advisory)); err != nil {
			t.Fatal(err)
		}
	}
	var got int64
	deadline := time.Now().Add(10 * time.Second)
	for got == 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		got = givenUpCount(t, reader, domain.ItemCreatedType, "max_deliveries_advisory")
	}
	time.Sleep(500 * time.Millisecond) // long enough for a wrong second count to show
	if got = givenUpCount(t, reader, domain.ItemCreatedType, "max_deliveries_advisory"); got != 1 {
		t.Fatalf("advisory-counted events for %s = %d, want 1", domain.ItemCreatedType, got)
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

func TestConsumerDropsEventsThatCanNeverSucceed(t *testing.T) {
	nc, err := nats.Connect(testinfra.NATS(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, _ := jetstream.New(nc)
	ctx := context.Background()
	stream, err := natsbus.EnsureStream(ctx, js, "TEST", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := natsbus.NewPublisher(js, "test").Publish(ctx, domain.Event{ID: "bad", Type: domain.ItemCreatedType, Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	calls := 0
	cc, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
		Durable: "test", Subject: natsbus.Subject("test", domain.ItemCreatedType),
		MaxDeliver: 5, AckWait: time.Second, Backoff: 50 * time.Millisecond,
	}, func(context.Context, domain.Event) error {
		mu.Lock()
		calls++
		mu.Unlock()
		return domain.ErrInvalid
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cc.Stop)

	time.Sleep(2 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("handler called %d times, want 1 (invalid events are not retried)", calls)
	}
}
