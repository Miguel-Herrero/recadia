// Package ports declares what the use cases need from the outside world.
// Adapters implement these interfaces; tests use in-memory fakes.
package ports

import (
	"context"
	"time"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

// ItemRepository stores items.
type ItemRepository interface {
	// Create stores the item and its events in one transaction (outbox pattern),
	// so an event is published if and only if the change was committed.
	Create(ctx context.Context, item domain.Item, events ...domain.Event) error
	// Get returns domain.ErrNotFound when the item does not exist.
	Get(ctx context.Context, id domain.ItemID) (domain.Item, error)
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

// Projections keeps read models updated from events.
type Projections interface {
	// ApplyItemCreated counts the item in its category. It records eventID for
	// consumer in the same transaction and returns applied=false, without
	// changing anything, when that event was already applied.
	ApplyItemCreated(ctx context.Context, consumer, eventID, category string) (applied bool, err error)
}

// TaskQueue schedules work to be done later, with retries.
type TaskQueue interface {
	// EnqueueIndexItem schedules indexing an item. Enqueuing again with the
	// same dedupeKey is a no-op.
	EnqueueIndexItem(ctx context.Context, id domain.ItemID, dedupeKey string) error
}

// Categorizer is an external provider that suggests a category for a name.
// It is not critical: the use case has a fallback when it fails.
type Categorizer interface {
	Categorize(ctx context.Context, name string) (string, error)
}

// IDGenerator returns new unique identifiers.
type IDGenerator interface {
	NewID() string
}
