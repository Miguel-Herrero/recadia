// Package ports declares what city-sim needs from the systems it plays against.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
)

// ErrUnknownScenario is returned for a name no scenario has.
var ErrUnknownScenario = errors.New("unknown scenario")

// Scenarios finds the scenario files.
type Scenarios interface {
	// Load reads and validates a scenario by name; a non-zero seed or speed replaces the scenario's own.
	Load(name string, seed int64, speed float64) (domain.Scenario, error)
}

// Orders is the orders service, as a customer's app and a shop's tablet use it.
type Orders interface {
	// Place places an order and returns its id. The key makes a retry harmless.
	Place(ctx context.Context, o domain.PlannedOrder, key string) (id string, err error)
	// Transition moves an order to a state: accepted, preparing, picked_up or delivered.
	Transition(ctx context.Context, id, to string) error
}

// Position is where a courier's phone says it is.
type Position struct {
	CourierID  string
	At         domain.Point
	RecordedAt time.Time
}

// Fleet is courier-location, which couriers' phones report to.
type Fleet interface {
	Report(ctx context.Context, ps []Position) error
}

// Outcome is what dispatch did with a courier's answer.
type Outcome int

// What dispatch can say to a courier's answer.
const (
	Taken Outcome = iota // the answer counted
	Gone                 // too late or already decided: the offer expired, or someone else has the order
)

// Dispatch is the service that offers orders to couriers, as a courier's app answers it.
type Dispatch interface {
	Respond(ctx context.Context, offerID, courierID string, accept bool) (Outcome, error)
}

// Offer is an order offered to a courier, as announced on the event bus.
type Offer struct {
	ID, OrderID, CourierID string
	SeenAt                 time.Time // when the simulator received the announcement
}

// OfferFeed delivers every offer dispatch announces on the bus, until ctx ends.
type OfferFeed interface {
	Subscribe(ctx context.Context, fn func(Offer)) error
}

// Metrics is what a run counts, so a dashboard or an evidence script can read it from outside.
type Metrics interface {
	// Order counts an order reaching a stage: placed, accepted, offered, picked_up, delivered.
	Order(stage string)
	// Answer counts a courier's answer to an offer: accept, reject or ignore.
	Answer(verdict domain.Verdict)
	// FirstOffer counts an accepted order by whether its first offer came in time: within, late or never.
	FirstOffer(result string, after time.Duration)
	// Failure counts a call to a service that did not work, by what was being done.
	Failure(what string)
}
