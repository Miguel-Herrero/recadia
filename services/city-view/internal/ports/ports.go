// Package ports declares what the use cases need from, and offer to, the outside.
package ports

import (
	"errors"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
)

// ErrClosed is returned when the view no longer takes browsers (the service is shutting down).
var ErrClosed = errors.New("the view is closed")

// ErrTooManyClients is returned when the view already serves as many browsers as it accepts.
var ErrTooManyClients = errors.New("too many browsers")

// Sink takes the events read off the bus. It is idempotent: an event delivered twice, or out of
// order, leaves the view as it was.
type Sink interface {
	// Apply returns an error wrapping domain.ErrInvalid for an event that can never be used.
	Apply(f domain.Fact) error
}

// Subscription is one browser's stream of changes.
type Subscription interface {
	// Changes is closed when the subscription ends: the browser fell too far behind, or the
	// service is stopping. The browser then reconnects and is given the state again.
	Changes() <-chan domain.Change
	Close()
}

// Live is what the HTTP adapter shows browsers.
type Live interface {
	// Subscribe returns the state now and every change after it, with nothing in between.
	Subscribe() (domain.Snapshot, Subscription, error)
}

// Metrics counts what the view does. Every method is safe for concurrent use.
type Metrics interface {
	// Received counts an event read off the bus, by kind: position, order or assignment.
	Received(kind string)
	// Malformed counts an event that could not be read.
	Malformed()
	// Changed counts a change the view decided to tell browsers, once, whatever the number of browsers.
	Changed(kind string)
	// Streamed counts a change written to one browser.
	Streamed(kind string)
	// Dropped counts a browser cut off because it did not keep up.
	Dropped()
}
