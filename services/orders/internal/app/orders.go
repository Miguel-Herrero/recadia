// Package app holds the use cases. It depends only on the domain and on ports.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/ports"
)

const maxIdempotencyKeyLength = 128

// Deps are the ports the use cases need.
type Deps struct {
	Orders ports.OrderRepository
	IDs    ports.IDGenerator
	Now    func() time.Time
	Log    *slog.Logger
}

// Service implements the order use cases.
type Service struct{ d Deps }

// New returns a Service. Every dependency is required except Now and Log.
func New(d Deps) (*Service, error) {
	if d.Orders == nil || d.IDs == nil {
		return nil, errors.New("app: missing dependency")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{d: d}, nil
}

// PlaceOrder stores a new order and records its placed event. Placing again with
// the same idempotency key and the same request returns the first order and stores
// nothing; created tells the two cases apart. The same key with a different request
// returns domain.ErrIdempotencyConflict and stores nothing.
func (s *Service) PlaceOrder(ctx context.Context, idempotencyKey string, in domain.NewOrderInput) (order domain.Order, created bool, err error) {
	key := strings.TrimSpace(idempotencyKey)
	if key == "" || len(key) > maxIdempotencyKeyLength {
		return domain.Order{}, false, fmt.Errorf("%w: Idempotency-Key must be 1-%d characters", domain.ErrInvalid, maxIdempotencyKeyLength)
	}
	order, err = domain.NewOrder(domain.OrderID(s.d.IDs.NewID()), in, s.d.Now())
	if err != nil {
		return domain.Order{}, false, err
	}
	event, err := domain.NewOrderEvent(s.d.IDs.NewID(), order)
	if err != nil {
		return domain.Order{}, false, err
	}
	stored, created, err := s.d.Orders.Create(ctx, key, order, event)
	if err != nil {
		return domain.Order{}, false, fmt.Errorf("place order: %w", err)
	}
	if !created && !stored.SameRequest(order) {
		// The store kept nothing. Returning the first order would hand the caller
		// something it did not ask for.
		return domain.Order{}, false, fmt.Errorf("%w: Idempotency-Key %q was used for order %s with different data",
			domain.ErrIdempotencyConflict, key, stored.ID)
	}
	return stored, created, nil
}

// GetOrder returns an order, or domain.ErrNotFound.
func (s *Service) GetOrder(ctx context.Context, id domain.OrderID) (domain.Order, error) {
	return s.d.Orders.Get(ctx, id)
}

// Transition moves an order to state to and records the event that announces it.
// A move the life of an order does not allow returns domain.ErrInvalidTransition
// and changes nothing. reason is required to cancel after pickup.
func (s *Service) Transition(ctx context.Context, id domain.OrderID, to domain.State, reason string) (domain.Order, error) {
	moved, err := s.d.Orders.Transition(ctx, id, func(current domain.Order) (domain.Order, []domain.Event, error) {
		next, err := current.Transition(to, reason, s.d.Now())
		if err != nil {
			return domain.Order{}, nil, err
		}
		event, err := domain.NewOrderEvent(s.d.IDs.NewID(), next)
		if err != nil {
			return domain.Order{}, nil, err
		}
		return next, []domain.Event{event}, nil
	})
	if err != nil {
		return domain.Order{}, fmt.Errorf("transition order %s to %s: %w", id, to, err)
	}
	return moved, nil
}
