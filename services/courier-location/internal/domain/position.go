// Package domain holds the courier-location entities and rules. No I/O.
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Errors returned for invalid input.
var ErrInvalid = errors.New("invalid")

const (
	// FreshFor is how long ago the service may have received a courier's last
	// position (on the service's clock, not the phone's) for it to still count
	// as "where the courier is now".
	FreshFor = 30 * time.Second
	// MaxClockSkew is how far in the future a courier's clock may be.
	MaxClockSkew = 5 * time.Second
	// MaxRadiusMeters bounds a nearby query.
	MaxRadiusMeters = 50_000
	// MaxCourierIDLen bounds a courier reference.
	MaxCourierIDLen = 64
)

// EventType announces that a courier's latest known position changed.
// The version suffix changes only with a breaking change to the payload.
const EventType = "courier-location.position.recorded.v1"

// CourierID is an opaque courier reference.
type CourierID string

// Point is a WGS84 coordinate in degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// MaxLatitude is the northernmost (and, negated, southernmost) latitude the
// geographic index accepts. Couriers do not ride beyond it.
const MaxLatitude = 85.05112878

// Validate rejects coordinates outside what the index holds, NaN and infinity.
func (p Point) Validate() error {
	if math.IsNaN(p.Lat) || math.IsNaN(p.Lng) || math.IsInf(p.Lat, 0) || math.IsInf(p.Lng, 0) ||
		p.Lat < -MaxLatitude || p.Lat > MaxLatitude || p.Lng < -180 || p.Lng > 180 {
		return fmt.Errorf("%w: coordinates out of range", ErrInvalid)
	}
	return nil
}

// Position is where a courier was when their device recorded it.
// It is personal data: it is never logged.
type Position struct {
	CourierID  CourierID `json:"courier_id"`
	Point      Point     `json:"point"`
	RecordedAt time.Time `json:"recorded_at"`
}

// NewPosition validates a position received at now.
func NewPosition(id CourierID, p Point, recordedAt, now time.Time) (Position, error) {
	if id == "" || len(id) > MaxCourierIDLen || strings.ContainsAny(string(id), " \t\r\n") {
		return Position{}, fmt.Errorf("%w: courier id must be 1-%d characters without spaces", ErrInvalid, MaxCourierIDLen)
	}
	if err := p.Validate(); err != nil {
		return Position{}, err
	}
	if recordedAt.IsZero() {
		return Position{}, fmt.Errorf("%w: recorded_at is required", ErrInvalid)
	}
	if recordedAt.After(now.Add(MaxClockSkew)) {
		return Position{}, fmt.Errorf("%w: recorded_at is in the future", ErrInvalid)
	}
	return Position{CourierID: id, Point: p, RecordedAt: recordedAt.UTC()}, nil
}

// Nearby is a courier found by a radius query.
type Nearby struct {
	Position
	DistanceMeters float64
}

// Query is a radius search.
type Query struct {
	Center       Point
	RadiusMeters float64
	Limit        int
}

// Validate checks the query.
func (q Query) Validate() error {
	if err := q.Center.Validate(); err != nil {
		return err
	}
	if math.IsNaN(q.RadiusMeters) || q.RadiusMeters <= 0 || q.RadiusMeters > MaxRadiusMeters {
		return fmt.Errorf("%w: radius must be between 0 and %d meters", ErrInvalid, MaxRadiusMeters)
	}
	if q.Limit <= 0 {
		return fmt.Errorf("%w: limit must be positive", ErrInvalid)
	}
	return nil
}

// Event is a fact that happened. Its ID is derived from the position, so
// publishing the same position twice produces the same ID and the bus drops
// the copy.
type Event struct {
	ID         string
	Type       string
	CourierID  CourierID
	OccurredAt time.Time
	Payload    []byte
}

// PositionEventPayload is the body of courier-location.position.recorded.v1.
type PositionEventPayload struct {
	CourierID  CourierID `json:"courier_id"`
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	RecordedAt time.Time `json:"recorded_at"`
}

// NewPositionEvent builds the event announcing p as the courier's latest position.
func NewPositionEvent(p Position) (Event, error) {
	payload, err := json.Marshal(PositionEventPayload{CourierID: p.CourierID, Lat: p.Point.Lat, Lng: p.Point.Lng, RecordedAt: p.RecordedAt})
	if err != nil {
		return Event{}, fmt.Errorf("encode position event: %w", err)
	}
	return Event{
		ID:         string(p.CourierID) + ":" + strconv.FormatInt(p.RecordedAt.UnixMilli(), 10),
		Type:       EventType,
		CourierID:  p.CourierID,
		OccurredAt: p.RecordedAt,
		Payload:    payload,
	}, nil
}
