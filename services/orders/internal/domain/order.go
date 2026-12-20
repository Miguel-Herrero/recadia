// Package domain holds the entities and their invariants. It does no I/O.
//
// An Order moves forward through a fixed life and never back. Every move is a
// Transition that also yields the event announcing it.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrInvalid marks input that breaks an invariant. Callers map it to a client error.
	ErrInvalid = errors.New("invalid")
	// ErrNotFound marks a lookup with no result.
	ErrNotFound = errors.New("not found")
	// ErrIdempotencyConflict marks an idempotency key reused for a different request.
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")
	// ErrInvalidTransition marks a move the life of an order does not allow.
	ErrInvalidTransition = errors.New("invalid transition")
)

const (
	maxIDLength     = 64
	maxCityLength   = 64
	maxReasonLength = 500
)

// OrderID identifies an order.
type OrderID string

// State is where an order is in its life.
type State string

// The states of an order, in the order they happen.
const (
	Placed    State = "placed"
	Accepted  State = "accepted"
	Preparing State = "preparing"
	PickedUp  State = "picked_up"
	Delivered State = "delivered"
	Cancelled State = "cancelled"
)

// States lists every state.
var States = []State{Placed, Accepted, Preparing, PickedUp, Delivered, Cancelled}

// next is the one forward step from each state; cancellation is handled apart.
var next = map[State]State{Placed: Accepted, Accepted: Preparing, Preparing: PickedUp, PickedUp: Delivered}

// Valid reports whether s is a known state.
func (s State) Valid() bool {
	for _, k := range States {
		if s == k {
			return true
		}
	}
	return false
}

// CanMoveTo reports whether an order in state s may move to to.
func (s State) CanMoveTo(to State) bool {
	if to == Cancelled {
		return s.Valid() && s != Delivered && s != Cancelled
	}
	n, ok := next[s]
	return ok && n == to
}

// Coordinates is a point on the map.
type Coordinates struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Valid reports whether the point exists on Earth.
func (c Coordinates) Valid() bool {
	return c.Lat >= -90 && c.Lat <= 90 && c.Lng >= -180 && c.Lng <= 180
}

// Order is the aggregate. Shop and customer ids are opaque in M1.
type Order struct {
	ID         OrderID
	ShopID     string
	CustomerID string
	Pickup     Coordinates
	Dropoff    Coordinates
	City       string
	State      State
	// CancelReason is set when the order was cancelled.
	CancelReason string
	// CancelledWithCost is true when the order was cancelled after pickup.
	CancelledWithCost bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// NewOrderInput is what a customer-facing caller supplies to place an order.
type NewOrderInput struct {
	ShopID     string
	CustomerID string
	Pickup     Coordinates
	Dropoff    Coordinates
	City       string
}

// NewOrder validates and builds an order in the Placed state.
func NewOrder(id OrderID, in NewOrderInput, now time.Time) (Order, error) {
	shop, customer, city := strings.TrimSpace(in.ShopID), strings.TrimSpace(in.CustomerID), strings.TrimSpace(in.City)
	switch {
	case id == "":
		return Order{}, fmt.Errorf("%w: empty id", ErrInvalid)
	case shop == "" || utf8.RuneCountInString(shop) > maxIDLength:
		return Order{}, fmt.Errorf("%w: shop_id must be 1-%d characters", ErrInvalid, maxIDLength)
	case customer == "" || utf8.RuneCountInString(customer) > maxIDLength:
		return Order{}, fmt.Errorf("%w: customer_id must be 1-%d characters", ErrInvalid, maxIDLength)
	case city == "" || utf8.RuneCountInString(city) > maxCityLength:
		return Order{}, fmt.Errorf("%w: city must be 1-%d characters", ErrInvalid, maxCityLength)
	case !in.Pickup.Valid():
		return Order{}, fmt.Errorf("%w: pickup coordinates out of range", ErrInvalid)
	case !in.Dropoff.Valid():
		return Order{}, fmt.Errorf("%w: dropoff coordinates out of range", ErrInvalid)
	}
	// Microseconds: what the database keeps. MySQL rounds, not truncates, extra digits.
	at := now.UTC().Truncate(time.Microsecond)
	return Order{
		ID: id, ShopID: shop, CustomerID: customer, Pickup: in.Pickup, Dropoff: in.Dropoff,
		City: city, State: Placed, CreatedAt: at, UpdatedAt: at,
	}, nil
}

// SameRequest reports whether o was placed with the same request as other:
// the fields a caller supplies, not the ones the service assigns or changes later.
func (o Order) SameRequest(other Order) bool {
	return o.ShopID == other.ShopID && o.CustomerID == other.CustomerID && o.City == other.City &&
		o.Pickup == other.Pickup && o.Dropoff == other.Dropoff
}

// Transition returns the order moved to state to. It returns ErrInvalidTransition,
// and the order is unchanged, when the move is not allowed. Cancelling after
// pickup needs a reason and is recorded as a cancellation with cost.
func (o Order) Transition(to State, reason string, now time.Time) (Order, error) {
	if !to.Valid() {
		return o, fmt.Errorf("%w: unknown state %q", ErrInvalid, to)
	}
	if !o.State.CanMoveTo(to) {
		return o, fmt.Errorf("%w: %s to %s", ErrInvalidTransition, o.State, to)
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxReasonLength {
		return o, fmt.Errorf("%w: reason longer than %d characters", ErrInvalid, maxReasonLength)
	}
	moved := o
	moved.State = to
	moved.UpdatedAt = now.UTC().Truncate(time.Microsecond)
	if moved.UpdatedAt.Before(o.UpdatedAt) {
		moved.UpdatedAt = o.UpdatedAt
	}
	if to == Cancelled {
		if o.State == PickedUp {
			if reason == "" {
				return o, fmt.Errorf("%w: cancelling after pickup needs a reason", ErrInvalid)
			}
			moved.CancelledWithCost = true
		}
		moved.CancelReason = reason
	}
	return moved, nil
}
