package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

// EventType returns the type of the event announcing that an order reached state s.
// The version suffix changes only with a breaking change to the payload.
func EventType(s State) string { return "orders.order." + string(s) + ".v1" }

// Event is a fact that happened. It is stored in the outbox in the same
// transaction as the change, then published; consumers deduplicate by ID.
type Event struct {
	ID          string
	Type        string
	AggregateID string
	OccurredAt  time.Time
	Payload     []byte
}

// OrderEventPayload is the body of every orders.order.<state>.v1 event.
type OrderEventPayload struct {
	OrderID    OrderID     `json:"order_id"`
	ShopID     string      `json:"shop_id"`
	CustomerID string      `json:"customer_id"`
	City       string      `json:"city"`
	Pickup     Coordinates `json:"pickup"`
	Dropoff    Coordinates `json:"dropoff"`
	State      State       `json:"state"`
	// Reason and WithCost are set only on cancellation.
	Reason   string `json:"reason,omitempty"`
	WithCost bool   `json:"with_cost,omitempty"`
}

// NewOrderEvent builds the event announcing the state the order has just reached.
func NewOrderEvent(eventID string, o Order) (Event, error) {
	if eventID == "" {
		return Event{}, fmt.Errorf("%w: empty event id", ErrInvalid)
	}
	p := OrderEventPayload{
		OrderID: o.ID, ShopID: o.ShopID, CustomerID: o.CustomerID, City: o.City,
		Pickup: o.Pickup, Dropoff: o.Dropoff, State: o.State,
	}
	if o.State == Cancelled {
		p.Reason, p.WithCost = o.CancelReason, o.CancelledWithCost
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return Event{}, fmt.Errorf("encode %s: %w", EventType(o.State), err)
	}
	return Event{
		ID: eventID, Type: EventType(o.State), AggregateID: string(o.ID),
		OccurredAt: o.UpdatedAt, Payload: payload,
	}, nil
}
