package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

// PositionReportedType is published for every position that became a
// courier's latest. The version suffix changes only with a breaking change.
const PositionReportedType = "courier.position_reported.v1"

// Event is a fact that happened.
type Event struct {
	ID          string
	Type        string
	AggregateID string
	OccurredAt  time.Time
	Payload     []byte
}

// PositionReportedPayload is the body of a PositionReportedType event.
// It is personal data: the stream keeps it no longer than the positions.
type PositionReportedPayload struct {
	CourierID CourierID `json:"courier_id"`
	Lat       float64   `json:"lat"`
	Lng       float64   `json:"lng"`
	At        time.Time `json:"at"`
}

// NewPositionReported builds the event for a stored position.
func NewPositionReported(eventID string, p Position) (Event, error) {
	if eventID == "" {
		return Event{}, fmt.Errorf("%w: empty event id", ErrInvalid)
	}
	payload, err := json.Marshal(PositionReportedPayload{CourierID: p.Courier, Lat: p.Point.Lat, Lng: p.Point.Lng, At: p.SentAt})
	if err != nil {
		return Event{}, fmt.Errorf("encode %s: %w", PositionReportedType, err)
	}
	return Event{ID: eventID, Type: PositionReportedType, AggregateID: string(p.Courier), OccurredAt: p.ReceivedAt, Payload: payload}, nil
}
