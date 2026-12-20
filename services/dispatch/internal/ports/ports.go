// Package ports declares what the use cases need from the outside world.
// Adapters implement these interfaces; tests use in-memory fakes.
package ports

import (
	"context"
	"time"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

// OfferRequest asks the store to offer an order to a courier.
type OfferRequest struct {
	OrderID   domain.OrderID
	CourierID domain.CourierID
	OfferID   domain.OfferID
	EventID   string // id of the dispatch.offer.created.v1 event written with the offer
	Now       time.Time
	TTL       time.Duration
	// Target is how soon after acceptance the first offer should be made.
	Target time.Duration
}

// OfferResult says what making the offer changed.
type OfferResult struct {
	Offer domain.Offer
	// FirstOffer is set only when this was the first offer of the order and no
	// outcome had been counted for it yet.
	FirstOffer domain.FirstOffer
}

// Dispatches stores the state of dispatch. Every method that changes more than
// one thing does it in one transaction, and the rules that must hold under
// concurrency (one open offer or assignment per courier, a courier asked once
// per order, one start per order) are enforced by the store, not by callers.
type Dispatches interface {
	// Start records an accepted order as waiting for a courier. It returns
	// started=false, changing nothing, when this event was already handled or
	// the order is already known (even under another event id).
	Start(ctx context.Context, eventID string, o domain.Order) (started bool, err error)
	// Close ends dispatch for an order that was delivered or cancelled: an open
	// offer is withdrawn and the courier is free again. An order never seen is
	// remembered as closed, so a late "accepted" for it starts nothing.
	Close(ctx context.Context, eventID string, o domain.Order) error

	// ClaimWaiting returns up to limit waiting orders that are due, oldest first,
	// and postpones each one by lease, so concurrent workers never get the same
	// order and a crashed worker's orders come back after the lease.
	ClaimWaiting(ctx context.Context, now time.Time, limit int, lease time.Duration) ([]domain.Order, error)
	// AskedCouriers lists the couriers already offered the order.
	AskedCouriers(ctx context.Context, id domain.OrderID) (map[domain.CourierID]bool, error)
	// Offer opens an offer and publishes its event, atomically. It returns
	// domain.ErrCourierBusy, domain.ErrAlreadyOffered or domain.ErrNotWaiting
	// and changes nothing when the rule it names would break.
	Offer(ctx context.Context, r OfferRequest) (OfferResult, error)
	// Respond records the courier's answer. Accepting assigns the order and
	// writes dispatch.order.assigned.v1; rejecting puts the order back to
	// waiting and frees the courier. domain.ErrOfferClosed when the offer is
	// not open (or has passed its expiry), domain.ErrNotFound when unknown or
	// when the offer was made to another courier.
	Respond(ctx context.Context, offerID domain.OfferID, courierID domain.CourierID, accept bool, eventID string, now time.Time) (domain.Offer, error)
	// ExpireDue expires open offers whose time has passed, puts their orders back
	// to waiting and frees their couriers. It returns how many it expired.
	ExpireDue(ctx context.Context, now time.Time, limit int) (int, error)
	// MarkLate counts, once per order, the orders still without a first offer
	// after target. It returns how many it marked.
	MarkLate(ctx context.Context, now time.Time, target time.Duration) (int, error)

	// OldestUnassigned is, per city, how long the oldest order that is not
	// assigned yet has been waiting. Cities with none are absent.
	OldestUnassigned(ctx context.Context, now time.Time) (map[string]time.Duration, error)
	// Outbox hands committed events to a publisher.
	Outbox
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

// Couriers finds couriers near a point. It is a call to another service that
// is critical to dispatch: when it fails the order stays waiting and is retried.
type Couriers interface {
	// Nearby returns couriers whose position is fresh, nearest first.
	Nearby(ctx context.Context, p domain.Point, radiusMeters float64, limit int) ([]domain.Candidate, error)
}

// Metrics counts what the first-offer SLO needs.
type Metrics interface {
	// FirstOffer counts one order whose first offer was within target or late.
	FirstOffer(ctx context.Context, outcome domain.FirstOffer)
}

// IDGenerator returns new unique identifiers.
type IDGenerator interface {
	NewID() string
}
