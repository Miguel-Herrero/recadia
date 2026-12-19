package natsbus_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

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
	cc, err := natsbus.Consume(ctx, stream, natsbus.ConsumerConfig{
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
	cc, err := natsbus.Consume(ctx, stream, natsbus.ConsumerConfig{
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
