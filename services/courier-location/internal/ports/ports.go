// Package ports declares what the use cases need from the outside.
package ports

import (
	"context"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

// Positions keeps the latest position of each courier.
type Positions interface {
	// Save stores p unless the courier's stored position was sent at the
	// same time or later; stored says which.
	Save(ctx context.Context, p domain.Position) (stored bool, err error)
	// Near returns couriers within the search's radius received at or after
	// freshSince, nearest first.
	Near(ctx context.Context, s domain.Search, freshSince time.Time) ([]domain.Nearby, error)
	// DeleteReceivedBefore deletes every position received before t.
	DeleteReceivedBefore(ctx context.Context, t time.Time) (int, error)
}

// EventPublisher publishes an event.
type EventPublisher interface {
	Publish(ctx context.Context, e domain.Event) error
}

// IDGenerator returns unique ids.
type IDGenerator interface {
	NewID() string
}
