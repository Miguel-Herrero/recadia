// Package app holds the use cases. It depends on ports, never on adapters.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/ports"
)

// MaxBatch is the most positions one call may carry.
const MaxBatch = 500

// Deps are the use cases' collaborators.
type Deps struct {
	Store     ports.PositionStore
	Publisher ports.EventPublisher
	Metrics   ports.Metrics
	Now       func() time.Time
	Log       *slog.Logger
}

// Service is the set of use cases.
type Service struct{ d Deps }

// New returns a Service. Now defaults to the wall clock.
func New(d Deps) (*Service, error) {
	if d.Store == nil || d.Publisher == nil || d.Metrics == nil || d.Log == nil {
		return nil, fmt.Errorf("app: store, publisher, metrics and log are required")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d}, nil
}

// PositionInput is one position as a courier's phone reports it.
type PositionInput struct {
	CourierID  domain.CourierID
	Point      domain.Point
	RecordedAt time.Time
}

// RecordResult says what happened to a batch.
type RecordResult struct {
	// Accepted became their courier's latest position.
	Accepted int
	// Stale were not newer than what was already stored and changed nothing.
	Stale int
}

// Record stores a batch. Either every position is valid or none is stored, so
// a phone can fix and resend the batch as a whole; resending is harmless
// because a position is never replaced by one that is not newer.
func (s *Service) Record(ctx context.Context, in []PositionInput) (RecordResult, error) {
	if len(in) == 0 || len(in) > MaxBatch {
		return RecordResult{}, fmt.Errorf("%w: a batch has 1-%d positions", domain.ErrInvalid, MaxBatch)
	}
	now := s.d.Now()
	positions := make([]domain.Position, len(in))
	for i, p := range in {
		pos, err := domain.NewPosition(p.CourierID, p.Point, p.RecordedAt, now)
		if err != nil {
			return RecordResult{}, fmt.Errorf("position %d: %w", i, err)
		}
		positions[i] = pos
	}
	applied, err := s.d.Store.Put(ctx, positions, now)
	if err != nil {
		return RecordResult{}, fmt.Errorf("store positions: %w", err)
	}
	var res RecordResult
	for i, ok := range applied {
		s.d.Metrics.PositionAge(now.Sub(positions[i].RecordedAt))
		if !ok {
			res.Stale++
			continue
		}
		res.Accepted++
		ev, err := domain.NewPositionEvent(positions[i])
		if err != nil {
			s.d.Log.ErrorContext(ctx, "build position event", "error", err)
			continue
		}
		s.d.Publisher.Publish(ctx, ev)
	}
	s.d.Metrics.PositionsReceived(res.Accepted, res.Stale)
	return res, nil
}

// Nearby returns the couriers within the radius whose last position the service
// received less than FreshFor ago, nearest first. The phone's clock plays no part.
func (s *Service) Nearby(ctx context.Context, q domain.Query) ([]domain.Nearby, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	found, err := s.d.Store.Nearby(ctx, q, s.d.Now().Add(-domain.FreshFor))
	if err != nil {
		return nil, fmt.Errorf("query nearby: %w", err)
	}
	return found, nil
}
