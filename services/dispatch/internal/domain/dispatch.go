// Package domain holds the entities and rules of dispatch. It does no I/O.
//
// An accepted order is waiting for a courier, then offered to exactly one
// courier at a time, then assigned. An offer that is rejected or expires puts
// the order back to waiting; the same courier is never offered the same order
// twice, and a courier holds at most one open offer or assignment at a time.
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrInvalid marks input that can never succeed. Callers map it to a client error
	// or, for an event, stop redelivering it.
	ErrInvalid = errors.New("invalid")
	// ErrNotFound marks a lookup with no result.
	ErrNotFound = errors.New("not found")
	// ErrCourierBusy means the courier already holds an open offer or an assignment.
	ErrCourierBusy = errors.New("courier already holds an offer or an assignment")
	// ErrAlreadyOffered means the courier was already asked about this order.
	ErrAlreadyOffered = errors.New("courier already asked about this order")
	// ErrNotWaiting means the order is not waiting for an offer any more.
	ErrNotWaiting = errors.New("order is not waiting for an offer")
	// ErrOfferClosed means the offer is no longer open: answered, expired or withdrawn.
	ErrOfferClosed = errors.New("offer is not open")
)

// OrderID, CourierID and OfferID are opaque identifiers.
type (
	OrderID   string
	CourierID string
	OfferID   string
)

// Point is a place on the map.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// OrderState is where an order is in dispatch.
type OrderState string

// The states of an order in dispatch.
const (
	// Waiting: no offer is open; the next courier will be asked.
	Waiting OrderState = "waiting"
	// Offered: one courier has been asked and has not answered yet.
	Offered OrderState = "offered"
	// Assigned: a courier accepted.
	Assigned OrderState = "assigned"
	// Closed: the order was delivered or cancelled; dispatch is done with it.
	Closed OrderState = "closed"
)

// Order is an accepted order as dispatch sees it.
type Order struct {
	ID         OrderID
	City       string
	Pickup     Point
	AcceptedAt time.Time
	State      OrderState
	CourierID  CourierID // set once assigned
}

// OfferStatus is what happened to an offer.
type OfferStatus string

// The statuses of an offer.
const (
	OfferOpen      OfferStatus = "open"
	OfferAccepted  OfferStatus = "accepted"
	OfferRejected  OfferStatus = "rejected"
	OfferExpired   OfferStatus = "expired"
	OfferWithdrawn OfferStatus = "withdrawn" // the order was cancelled or delivered
)

// Offer asks one courier to collect one order.
type Offer struct {
	ID        OfferID
	OrderID   OrderID
	CourierID CourierID
	Status    OfferStatus
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Candidate is a courier near a pickup, as the courier-location service reports it.
type Candidate struct {
	CourierID CourierID
	Distance  float64 // metres
}

// FirstOffer is how the first offer of an order compares with the target.
type FirstOffer string

// The outcomes counted by the first-offer SLO.
const (
	FirstOfferWithin FirstOffer = "within"
	FirstOfferLate   FirstOffer = "late"
)

// Order events consumed from the orders service.
const (
	OrderAcceptedType  = "orders.order.accepted.v1"
	OrderDeliveredType = "orders.order.delivered.v1"
	OrderCancelledType = "orders.order.cancelled.v1"
)

// Event types published by dispatch.
const (
	OfferCreatedType  = "dispatch.offer.created.v1"
	OrderAssignedType = "dispatch.order.assigned.v1"
)

// Event is a fact that happened. Published ones go through the outbox;
// consumed ones are deduplicated by ID.
type Event struct {
	ID          string
	Type        string
	AggregateID string
	OccurredAt  time.Time
	Payload     []byte
}

// OfferPayload is the body of dispatch.offer.created.v1 and dispatch.order.assigned.v1.
type OfferPayload struct {
	OrderID   OrderID   `json:"order_id"`
	CourierID CourierID `json:"courier_id"`
	OfferID   OfferID   `json:"offer_id"`
	City      string    `json:"city"`
	Pickup    Point     `json:"pickup"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

// NewOfferEvent announces that a courier was asked to collect an order.
func NewOfferEvent(eventID string, o Order, offer Offer) (Event, error) {
	return newEvent(eventID, OfferCreatedType, o, offer, offer.ExpiresAt)
}

// NewAssignedEvent announces that a courier accepted an order.
func NewAssignedEvent(eventID string, o Order, offer Offer, at time.Time) (Event, error) {
	return newEvent(eventID, OrderAssignedType, o, offer, at)
}

func newEvent(eventID, typ string, o Order, offer Offer, at time.Time) (Event, error) {
	if eventID == "" {
		return Event{}, fmt.Errorf("%w: empty event id", ErrInvalid)
	}
	p := OfferPayload{OrderID: o.ID, CourierID: offer.CourierID, OfferID: offer.ID, City: o.City, Pickup: o.Pickup}
	if typ == OfferCreatedType {
		p.ExpiresAt = offer.ExpiresAt.UTC()
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return Event{}, fmt.Errorf("encode %s: %w", typ, err)
	}
	occurred := offer.CreatedAt
	if typ == OrderAssignedType {
		occurred = at
	}
	return Event{ID: eventID, Type: typ, AggregateID: string(o.ID), OccurredAt: occurred, Payload: payload}, nil
}

// orderEventPayload is the part of orders.order.<state>.v1 dispatch reads.
type orderEventPayload struct {
	OrderID string `json:"order_id"`
	City    string `json:"city"`
	Pickup  *Point `json:"pickup"`
}

// ParseOrderEvent reads an orders.order.*.v1 event into the order it is about.
// AcceptedAt is when the order reached that state (the event's occurred time).
// A payload that cannot be read wraps ErrInvalid: redelivering it would never help.
func ParseOrderEvent(e Event) (Order, error) {
	var p orderEventPayload
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		return Order{}, fmt.Errorf("%w: event %s payload: %w", ErrInvalid, e.ID, err)
	}
	if strings.TrimSpace(p.OrderID) == "" || p.Pickup == nil || strings.TrimSpace(p.City) == "" {
		return Order{}, fmt.Errorf("%w: event %s lacks order_id, city or pickup", ErrInvalid, e.ID)
	}
	if p.Pickup.Lat < -90 || p.Pickup.Lat > 90 || p.Pickup.Lng < -180 || p.Pickup.Lng > 180 {
		return Order{}, fmt.Errorf("%w: event %s pickup out of range", ErrInvalid, e.ID)
	}
	return Order{ID: OrderID(p.OrderID), City: p.City, Pickup: *p.Pickup, AcceptedAt: e.OccurredAt.UTC(), State: Waiting}, nil
}
