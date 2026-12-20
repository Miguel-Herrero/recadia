package natsbus_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

func TestPublishDeduplicatesByEventID(t *testing.T) {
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
	stream, err := natsbus.EnsureStream(ctx, js, "TEST", "orders.>")
	if err != nil {
		t.Fatal(err)
	}

	order, err := domain.NewOrder("order-1", domain.NewOrderInput{
		ShopID: "shop", CustomerID: "cust", City: "madrid",
		Pickup: domain.Coordinates{Lat: 40.4, Lng: -3.7}, Dropoff: domain.Coordinates{Lat: 40.5, Lng: -3.6},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e, err := domain.NewOrderEvent("event-1", order)
	if err != nil {
		t.Fatal(err)
	}
	pub := natsbus.NewPublisher(js)
	for range 3 {
		if err := pub.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	info, err := stream.Info(ctx, jetstream.WithSubjectFilter("orders.order.placed.v1"))
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Msgs != 1 || info.State.Subjects["orders.order.placed.v1"] != 1 {
		t.Fatalf("stream state = %+v, want one message on orders.order.placed.v1 (same event ID published three times)", info.State)
	}
}
