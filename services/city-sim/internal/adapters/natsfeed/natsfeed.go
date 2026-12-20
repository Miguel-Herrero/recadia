// Package natsfeed follows what dispatch announces on the event bus.
package natsfeed

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

// Feed delivers the offers dispatch announces.
type Feed struct{ nc *nats.Conn }

// Connect opens the connection.
func Connect(url string) (*Feed, error) {
	nc, err := nats.Connect(url, nats.Name("city-sim"), nats.Timeout(5*time.Second))
	if err != nil {
		return nil, fmt.Errorf("connect NATS: %w", err)
	}
	return &Feed{nc: nc}, nil
}

// Close closes the connection.
func (f *Feed) Close() { f.nc.Close() }

const offerCreated = "dispatch.offer.created.v1"

type envelope struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type payload struct {
	OrderID   string `json:"order_id"`
	CourierID string `json:"courier_id"`
	OfferID   string `json:"offer_id"`
}

// Subscribe calls fn for each offer announced, once per event, until ctx ends. It returns once
// the subscription is in place, so no offer made after it returns is missed. The time recorded
// is when the announcement reached the simulator: what a courier's phone would see.
func (f *Feed) Subscribe(ctx context.Context, fn func(ports.Offer)) error {
	var mu sync.Mutex
	seen := map[string]bool{}
	sub, err := f.nc.Subscribe(offerCreated, func(m *nats.Msg) {
		at := time.Now()
		var e envelope
		var p payload
		if json.Unmarshal(m.Data, &e) != nil || e.Type != offerCreated || json.Unmarshal(e.Payload, &p) != nil {
			return
		}
		mu.Lock()
		dup := seen[e.ID]
		seen[e.ID] = true
		mu.Unlock()
		if !dup {
			fn(ports.Offer{ID: p.OfferID, OrderID: p.OrderID, CourierID: p.CourierID, SeenAt: at})
		}
	})
	if err != nil {
		return fmt.Errorf("subscribe to %s: %w", offerCreated, err)
	}
	if err := f.nc.Flush(); err != nil {
		return fmt.Errorf("subscribe to %s: %w", offerCreated, err)
	}
	go func() {
		<-ctx.Done()
		_ = sub.Drain()
	}()
	return nil
}
