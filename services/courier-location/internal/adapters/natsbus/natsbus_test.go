package natsbus_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

func TestStreamKeepsEventsOnlyForMaxAgeAndDeduplicates(t *testing.T) {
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
	stream, err := natsbus.EnsureStream(ctx, js, "TEST", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Config.MaxAge != time.Hour {
		t.Errorf("max age = %s, want 1h: positions must not outlive their retention", info.Config.MaxAge)
	}
	p, _ := domain.NewPosition("c1", domain.Point{Lat: 40, Lng: -3}, time.Now(), time.Now())
	e, _ := domain.NewPositionReported("event-1", p)
	pub := natsbus.NewPublisher(js, "test")
	for range 2 {
		if err := pub.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	info, _ = stream.Info(ctx)
	if info.State.Msgs != 1 {
		t.Errorf("messages = %d, want 1: the same event id is published once", info.State.Msgs)
	}
}
