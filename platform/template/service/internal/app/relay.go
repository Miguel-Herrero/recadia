package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/ports"
)

// Relay moves committed events from the outbox to the event bus.
type Relay struct {
	Outbox    ports.Outbox
	Publisher ports.EventPublisher
	BatchSize int
	Interval  time.Duration
	Log       *slog.Logger
}

// PublishOnce publishes one batch and returns how many events it published.
func (r *Relay) PublishOnce(ctx context.Context) (int, error) {
	return r.Outbox.PublishPending(ctx, r.BatchSize, r.Publisher.Publish)
}

// Run publishes until ctx is cancelled. A full batch is followed immediately
// by the next one; otherwise it waits Interval.
func (r *Relay) Run(ctx context.Context) {
	for {
		n, err := r.PublishOnce(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			r.Log.ErrorContext(ctx, "outbox relay", "error", err)
		}
		if n == r.BatchSize && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.Interval):
		}
	}
}
