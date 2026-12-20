// Package app holds the use cases.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/ports"
)

// Defaults from the issue: a courier is visible for 30 s after their last
// position, and positions are deleted an hour after it.
const (
	DefaultFreshness = 30 * time.Second
	DefaultRetention = time.Hour
	MaxBatch         = 500
)

// Report is one position as a phone sends it.
type Report struct {
	CourierID string
	Point     domain.Point
	At        time.Time
}

// ReportResult counts what happened to a batch.
type ReportResult struct {
	Stored int // became the courier's latest position
	Stale  int // an equal or newer position was already stored
}

// Deps are the service's collaborators.
type Deps struct {
	Positions ports.Positions
	Publisher ports.EventPublisher
	IDs       ports.IDGenerator
	Now       func() time.Time
	Freshness time.Duration
	Log       *slog.Logger
}

// Service is the courier-location use cases.
type Service struct{ d Deps }

// New checks the dependencies.
func New(d Deps) (*Service, error) {
	if d.Positions == nil || d.Publisher == nil || d.IDs == nil || d.Log == nil {
		return nil, errors.New("app: missing dependency")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Freshness <= 0 {
		d.Freshness = DefaultFreshness
	}
	return &Service{d: d}, nil
}

// ReportPositions stores a batch from phones. The whole batch is refused if
// any entry is invalid, so a client bug is seen rather than half-applied.
// Publishing is best effort: the stored position is the truth, and the next
// position, seconds later, supersedes a lost event.
func (s *Service) ReportPositions(ctx context.Context, batch []Report) (ReportResult, error) {
	if len(batch) == 0 || len(batch) > MaxBatch {
		return ReportResult{}, fmt.Errorf("%w: a batch has 1-%d positions", domain.ErrInvalid, MaxBatch)
	}
	now := s.d.Now()
	positions := make([]domain.Position, 0, len(batch))
	for i, r := range batch {
		p, err := domain.NewPosition(r.CourierID, r.Point, r.At, now)
		if err != nil {
			return ReportResult{}, fmt.Errorf("position %d: %w", i, err)
		}
		positions = append(positions, p)
	}
	var res ReportResult
	for _, p := range positions {
		stored, err := s.d.Positions.Save(ctx, p)
		if err != nil {
			return res, fmt.Errorf("save position: %w", err)
		}
		if !stored {
			res.Stale++
			continue
		}
		res.Stored++
		e, err := domain.NewPositionReported(s.d.IDs.NewID(), p)
		if err == nil {
			err = s.d.Publisher.Publish(ctx, e)
		}
		if err != nil {
			s.d.Log.WarnContext(ctx, "position stored but not published", "error", err)
		}
	}
	return res, nil
}

// CouriersNear returns couriers whose last position is fresh, nearest first.
func (s *Service) CouriersNear(ctx context.Context, q domain.Search) ([]domain.Nearby, error) {
	if q.Limit == 0 {
		q.Limit = domain.DefaultLimit
	}
	if err := q.Validate(); err != nil {
		return nil, err
	}
	return s.d.Positions.Near(ctx, q, s.d.Now().Add(-s.d.Freshness))
}

// Janitor deletes positions every Interval, early enough that none is kept
// longer than Retention after it was received.
type Janitor struct {
	Positions ports.Positions
	Retention time.Duration
	Interval  time.Duration
	Now       func() time.Time
	Log       *slog.Logger
}

// Run sweeps until ctx is done.
func (j *Janitor) Run(ctx context.Context) {
	t := time.NewTicker(j.Interval)
	defer t.Stop()
	for {
		j.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (j *Janitor) sweep(ctx context.Context) {
	n, err := j.Positions.DeleteReceivedBefore(ctx, j.Now().Add(-(j.Retention - j.Interval)))
	if err != nil {
		j.Log.ErrorContext(ctx, "deleting expired positions failed", "error", err)
		return
	}
	if n > 0 {
		j.Log.InfoContext(ctx, "expired positions deleted", "count", n)
	}
}
