// Package domain holds what the live view knows about the city and the rules for reading it from
// events. No I/O.
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Errors returned when reading an event.
var (
	// ErrInvalid is an event of a known type whose body cannot be used. Reading it again would
	// never help.
	ErrInvalid = errors.New("invalid")
	// ErrIgnored is an event of a type the view does not draw.
	ErrIgnored = errors.New("ignored")
)

// Event types the view reads. The versions are the producers': a breaking change there is a
// new type, which this view then ignores until it is taught.
const (
	PositionRecordedType = "courier-location.position.recorded.v1"
	OrderAssignedType    = "dispatch.order.assigned.v1"
	// OrderEventPrefix and OrderEventSuffix surround the state in orders.order.<state>.v1.
	OrderEventPrefix = "orders.order."
	OrderEventSuffix = ".v1"
)

// Fact is an event as it came off the bus.
type Fact struct {
	ID         string
	Type       string
	OccurredAt time.Time
	Payload    []byte
}

// Point is a WGS84 coordinate in degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

func (p Point) valid() bool {
	return !math.IsNaN(p.Lat) && !math.IsNaN(p.Lng) && p.Lat >= -90 && p.Lat <= 90 && p.Lng >= -180 && p.Lng <= 180 &&
		!(p.Lat == 0 && p.Lng == 0)
}

// Order states, as the orders service names them.
const (
	StatePlaced    = "placed"
	StateAccepted  = "accepted"
	StatePreparing = "preparing"
	StatePickedUp  = "picked_up"
	StateDelivered = "delivered"
	StateCancelled = "cancelled"
)

// rank orders the states of an order's life. An event about an earlier state than the one the
// view holds is a late arrival, and is not drawn.
func rank(state string) (int, bool) {
	switch state {
	case StatePlaced:
		return 0, true
	case StateAccepted:
		return 1, true
	case StatePreparing:
		return 2, true
	case StatePickedUp:
		return 3, true
	case StateDelivered, StateCancelled:
		return 4, true
	}
	return 0, false
}

// Closed says whether no more of the order's life will be drawn.
func Closed(state string) bool { return state == StateDelivered || state == StateCancelled }

// OrderView is an open order as the browser draws it. The dropoff, which is a customer's door, is
// only there once a courier has the order, and no customer is identified at all.
type OrderView struct {
	ID      string `json:"id"`
	ShopID  string `json:"shop"`
	State   string `json:"state"`
	Pickup  Point  `json:"pickup"`
	Dropoff *Point `json:"dropoff,omitempty"`
	Courier string `json:"courier,omitempty"`
}

// CourierView is the last position of a courier. The id is the pseudonym the platform uses.
type CourierView struct {
	ID  string    `json:"id"`
	Lat float64   `json:"lat"`
	Lng float64   `json:"lng"`
	At  time.Time `json:"at"`
}

// Snapshot is everything a browser that has just connected needs.
type Snapshot struct {
	Couriers []CourierView `json:"couriers"`
	Orders   []OrderView   `json:"orders"`
}

// The kinds of change a browser is told about; each is the name of a Server-Sent Event.
const (
	ChangePosition     = "position"
	ChangeCourierGone  = "courier_gone"
	ChangeOrderOpened  = "order_opened"
	ChangeOrderUpdated = "order_updated"
	ChangeAssigned     = "assigned"
	ChangeOrderClosed  = "order_closed"
)

// ChangeKinds lists them, for metrics that start at zero.
var ChangeKinds = []string{ChangePosition, ChangeCourierGone, ChangeOrderOpened, ChangeOrderUpdated, ChangeAssigned, ChangeOrderClosed}

// Change is one thing that happened in the city, as told to the browser. Exactly one of
// Courier and Order is set, except for a closed order and a courier who is gone, where only the
// id of it is.
type Change struct {
	Kind    string       `json:"-"`
	Courier *CourierView `json:"courier,omitempty"`
	Order   *OrderView   `json:"order,omitempty"`
	// ID is set on ChangeOrderClosed (the order) and ChangeCourierGone (the courier).
	ID string `json:"id,omitempty"`
	// State is how a closed order ended.
	State string `json:"state,omitempty"`
}

// Input is an event read into what it says. Exactly one of its parts is set.
type Input struct {
	Position *Position
	Order    *OrderState
	Assigned *Assignment
}

// Position is where a courier was, on their phone's clock.
type Position struct {
	CourierID  string
	Point      Point
	RecordedAt time.Time
}

// OrderState is an order reaching a state.
type OrderState struct {
	OrderID string
	ShopID  string
	State   string
	Pickup  Point
	Dropoff Point
	At      time.Time
}

// Assignment is a courier accepting an order.
type Assignment struct {
	OrderID   string
	CourierID string
}

type positionPayload struct {
	CourierID  string    `json:"courier_id"`
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	RecordedAt time.Time `json:"recorded_at"`
}

type orderPayload struct {
	OrderID string `json:"order_id"`
	ShopID  string `json:"shop_id"`
	State   string `json:"state"`
	Pickup  Point  `json:"pickup"`
	Dropoff Point  `json:"dropoff"`
}

type assignedPayload struct {
	OrderID   string `json:"order_id"`
	CourierID string `json:"courier_id"`
}

// Read turns an event into what it says. It returns ErrIgnored for a type the view does not
// draw and an error wrapping ErrInvalid for a body that cannot be used.
func Read(f Fact) (Input, error) {
	switch {
	case f.Type == PositionRecordedType:
		var p positionPayload
		if err := json.Unmarshal(f.Payload, &p); err != nil {
			return Input{}, fmt.Errorf("%w: %s %s: %w", ErrInvalid, f.Type, f.ID, err)
		}
		pt := Point{Lat: p.Lat, Lng: p.Lng}
		if p.CourierID == "" || !pt.valid() || p.RecordedAt.IsZero() {
			return Input{}, fmt.Errorf("%w: %s %s lacks a courier, a place or a time", ErrInvalid, f.Type, f.ID)
		}
		return Input{Position: &Position{CourierID: p.CourierID, Point: pt, RecordedAt: p.RecordedAt}}, nil

	case f.Type == OrderAssignedType:
		var p assignedPayload
		if err := json.Unmarshal(f.Payload, &p); err != nil {
			return Input{}, fmt.Errorf("%w: %s %s: %w", ErrInvalid, f.Type, f.ID, err)
		}
		if p.OrderID == "" || p.CourierID == "" {
			return Input{}, fmt.Errorf("%w: %s %s lacks an order or a courier", ErrInvalid, f.Type, f.ID)
		}
		return Input{Assigned: &Assignment{OrderID: p.OrderID, CourierID: p.CourierID}}, nil

	case strings.HasPrefix(f.Type, OrderEventPrefix) && strings.HasSuffix(f.Type, OrderEventSuffix):
		state := strings.TrimSuffix(strings.TrimPrefix(f.Type, OrderEventPrefix), OrderEventSuffix)
		if _, ok := rank(state); !ok {
			return Input{}, ErrIgnored
		}
		var p orderPayload
		if err := json.Unmarshal(f.Payload, &p); err != nil {
			return Input{}, fmt.Errorf("%w: %s %s: %w", ErrInvalid, f.Type, f.ID, err)
		}
		if p.OrderID == "" || !p.Pickup.valid() {
			return Input{}, fmt.Errorf("%w: %s %s lacks an order or a pickup", ErrInvalid, f.Type, f.ID)
		}
		if !p.Dropoff.valid() && !Closed(state) {
			return Input{}, fmt.Errorf("%w: %s %s lacks a dropoff", ErrInvalid, f.Type, f.ID)
		}
		return Input{Order: &OrderState{OrderID: p.OrderID, ShopID: p.ShopID, State: state, Pickup: p.Pickup, Dropoff: p.Dropoff, At: f.OccurredAt}}, nil
	}
	return Input{}, ErrIgnored
}

// Advances says whether reaching next moves an order held at current forward.
func Advances(current, next string) bool {
	c, _ := rank(current)
	n, _ := rank(next)
	return n > c
}

// ShowsDropoff says whether the order's destination is drawn: only from the moment a courier has it.
func ShowsDropoff(state string) bool {
	r, _ := rank(state)
	return r >= 3
}
