package mysql_test

import (
	"context"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/ports"
)

// Events of one order are published in the order they were saved, even when the
// second one carries an earlier time (a replica whose clock runs slow).
func TestOutboxPublishesInWriteOrder(t *testing.T) {
	db, err := mysql.Open(context.Background(), testinfra.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := mysql.NewStore(db)
	ctx := context.Background()

	now := time.Now().UTC()
	order := domain.Order{ID: "order-seq-1", City: "madrid", AcceptedAt: now}
	if _, err := store.Start(ctx, "start-seq-1", order); err != nil {
		t.Fatal(err)
	}
	// The offer event is stamped at its expiry (now+5m); the assignment, saved
	// after it, is stamped one minute from now: earlier than the offer event.
	if _, err := store.Offer(ctx, ports.OfferRequest{
		OrderID: order.ID, CourierID: "courier-1", OfferID: "offer-seq-1",
		EventID: "ffffffff-0000-0000-0000-000000000001", Now: now, TTL: 5 * time.Minute, Target: time.Minute,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Respond(ctx, "offer-seq-1", "courier-1", true,
		"00000000-0000-0000-0000-000000000002", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	var got []string
	if _, err := store.PublishPending(ctx, 10, func(_ context.Context, e domain.Event) error {
		got = append(got, e.Type)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{domain.OfferCreatedType, domain.OrderAssignedType}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("published %v, want %v (write order)", got, want)
	}
}
