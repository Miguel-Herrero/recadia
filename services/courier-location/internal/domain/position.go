// Package domain holds courier positions and their rules; no I/O.
package domain

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"time"
)

var (
	// ErrInvalid is a request the service refuses as malformed.
	ErrInvalid = errors.New("invalid")
)

// MaxClockAhead is how far in the future a phone's timestamp may be before
// the position is refused: phones' clocks drift, but not by minutes.
const MaxClockAhead = time.Minute

var courierIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// CourierID identifies a courier.
type CourierID string

// Point is a place on Earth, in degrees (WGS 84).
type Point struct {
	Lat float64
	Lng float64
}

// Validate refuses coordinates outside the globe, and NaN.
// Messages never carry the coordinates: a position is personal data.
func (p Point) Validate() error {
	if math.IsNaN(p.Lat) || math.IsNaN(p.Lng) || p.Lat < -90 || p.Lat > 90 || p.Lng < -180 || p.Lng > 180 {
		return fmt.Errorf("%w: coordinates outside -90..90 latitude and -180..180 longitude", ErrInvalid)
	}
	return nil
}

// Position is where a courier's phone said it was, at the phone's time
// (SentAt), and when the service received it (ReceivedAt). SentAt orders
// positions; ReceivedAt decides freshness and retention, so a phone with a
// wrong clock cannot keep itself visible or make itself expire.
type Position struct {
	Courier    CourierID
	Point      Point
	SentAt     time.Time
	ReceivedAt time.Time
}

// NewPosition validates a reported position.
func NewPosition(courier string, p Point, sentAt, receivedAt time.Time) (Position, error) {
	if !courierIDPattern.MatchString(courier) {
		return Position{}, fmt.Errorf("%w: courier_id must be 1-64 letters, digits, '-' or '_'", ErrInvalid)
	}
	if err := p.Validate(); err != nil {
		return Position{}, err
	}
	if sentAt.IsZero() {
		return Position{}, fmt.Errorf("%w: at is required", ErrInvalid)
	}
	if sentAt.After(receivedAt.Add(MaxClockAhead)) {
		return Position{}, fmt.Errorf("%w: at is more than %s in the future", ErrInvalid, MaxClockAhead)
	}
	return Position{Courier: CourierID(courier), Point: p, SentAt: sentAt.UTC(), ReceivedAt: receivedAt.UTC()}, nil
}

// Nearby is a courier found near a point.
type Nearby struct {
	Position
	DistanceM float64
}

// Search is a query for couriers within RadiusM metres of Center.
type Search struct {
	Center  Point
	RadiusM float64
	Limit   int
}

// Search limits.
const (
	MaxRadiusM   = 50_000
	DefaultLimit = 20
	MaxLimit     = 200
)

// Validate refuses a search the service will not run.
func (s Search) Validate() error {
	if err := s.Center.Validate(); err != nil {
		return err
	}
	if math.IsNaN(s.RadiusM) || s.RadiusM <= 0 || s.RadiusM > MaxRadiusM {
		return fmt.Errorf("%w: radius_m must be over 0 and at most %d", ErrInvalid, MaxRadiusM)
	}
	if s.Limit < 1 || s.Limit > MaxLimit {
		return fmt.Errorf("%w: limit must be 1-%d", ErrInvalid, MaxLimit)
	}
	return nil
}
