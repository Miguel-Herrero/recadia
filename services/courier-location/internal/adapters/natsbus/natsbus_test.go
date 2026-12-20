package natsbus_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

func TestPublishesOncePerEventAndTheStreamExpires(t *testing.T) {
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
	stream, err := natsbus.EnsureStream(ctx, js, "COURIER_LOCATION", "courier-location.>")
	if err != nil {
		t.Fatal(err)
	}
	if cfg := stream.CachedInfo().Config; cfg.MaxAge != natsbus.StreamMaxAge || cfg.MaxAge > time.Hour || cfg.Storage != jetstream.MemoryStorage {
		t.Fatalf("stream config: max age %v storage %v", cfg.MaxAge, cfg.Storage)
	}

	var failures atomic.Int32
	pub := natsbus.NewPublisher(js, domain.EventType, func(string) { failures.Add(1) }, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	p, _ := domain.NewPosition("c1", domain.Point{Lat: 40.4, Lng: -3.7}, time.Now(), time.Now())
	e, err := domain.NewPositionEvent(p)
	if err != nil {
		t.Fatal(err)
	}
	pub.Publish(ctx, e)
	pub.Publish(ctx, e) // the same position again: dropped by the bus
	pub.Close()
	pub.Publish(ctx, e) // after Close: counted, does not panic

	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Msgs != 1 {
		t.Fatalf("stream holds %d messages, want 1", info.State.Msgs)
	}
	if failures.Load() != 1 {
		t.Fatalf("failures=%d, want 1 (the publish after Close)", failures.Load())
	}
	msg, err := stream.GetLastMsgForSubject(ctx, domain.EventType)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		ID, Type string
		Payload  domain.PositionEventPayload
	}
	if err := json.Unmarshal(msg.Data, &env); err != nil || env.ID != e.ID || env.Type != domain.EventType || env.Payload.CourierID != "c1" {
		t.Fatalf("envelope %s err=%v", msg.Data, err)
	}
}
