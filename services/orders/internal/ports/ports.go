// Package ports declares what the use cases need from the outside world.
// Adapters implement these interfaces; tests use in-memory fakes.
package ports

import (
	"context"
	"time"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

// OrderRepository stores orders.
type OrderRepository interface {
	// Create stores the order and its events in one transaction (outbox pattern),
	// so an event is published if and only if the change was committed. When an
	// order with the same idempotency key already exists it stores nothing and
	// returns that order with created=false.
	Create(ctx context.Context, idempotencyKey string, order domain.Order, events ...domain.Event) (stored domain.Order, created bool, err error)
	// Get returns domain.ErrNotFound when the order does not exist.
	Get(ctx context.Context, id domain.OrderID) (domain.Order, error)
	// Transition runs apply on the current order while holding it exclusively, so
	// concurrent transitions of one order run one after the other, each seeing the
	// result of the one before. If apply returns an error nothing is stored and the
	// error is returned. Otherwise the new order and the events are stored in one
	// transaction. It returns domain.ErrNotFound when the order does not exist.
	Transition(ctx context.Context, id domain.OrderID, apply func(current domain.Order) (domain.Order, []domain.Event, error)) (domain.Order, error)
}

// Outbox hands committed events to a publisher.
type Outbox interface {
	// PublishPending passes up to limit unpublished events, oldest first, to publish,
	// and marks as published those for which it returned nil. It returns how many
	// were published. Concurrent callers never get the same event.
	PublishPending(ctx context.Context, limit int, publish func(context.Context, domain.Event) error) (int, error)
	// OldestPendingAge is how long the oldest unpublished event has been waiting,
	// or 0 when there is none.
	OldestPendingAge(ctx context.Context) (time.Duration, error)
}

// EventPublisher publishes an event to the event bus. Publishing the same
// event ID twice must not produce two messages.
type EventPublisher interface {
	Publish(ctx context.Context, e domain.Event) error
}

// IDGenerator returns new unique identifiers.
type IDGenerator interface {
	NewID() string
}
