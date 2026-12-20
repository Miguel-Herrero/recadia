// Package ports declares what the use cases need from the outside world.
// Adapters implement these interfaces; tests use in-memory fakes.
package ports

import (
	"context"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

// PositionStore keeps the latest position of every courier.
type PositionStore interface {
	// Put stores each position unless the store already holds one for that
	// courier that is as new or newer by RecordedAt (the phone's clock, which
	// decides only that). receivedAt is the service's clock and is what Nearby
	// and deletion use. applied[i] tells whether positions[i] became the
	// courier's latest. Positions of one courier in one call are applied in order.
	Put(ctx context.Context, positions []domain.Position, receivedAt time.Time) (applied []bool, err error)
	// Nearby returns couriers whose latest position was received at or after
	// newerThan (service clock) and lies within the radius, nearest first, at
	// most q.Limit.
	Nearby(ctx context.Context, q domain.Query, newerThan time.Time) ([]domain.Nearby, error)
}

// EventPublisher announces positions on the event bus. It must not block the
// caller on the bus: a position is worth more in the store than on the bus.
type EventPublisher interface {
	Publish(ctx context.Context, e domain.Event)
}

// Metrics records what the service does, without positions.
type Metrics interface {
	// PositionsReceived counts accepted and stale positions.
	PositionsReceived(accepted, stale int)
	// PositionAge records how old a position was when it arrived.
	PositionAge(age time.Duration)
}
