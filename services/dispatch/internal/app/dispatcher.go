// Package app holds the use cases of dispatch. It depends on ports, never on adapters.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/ports"
)

// Config tunes dispatch. Zero values are not valid; use DefaultConfig.
type Config struct {
	// OfferTTL is how long a courier has to answer before the next one is asked.
	OfferTTL time.Duration
	// RetryInterval is how soon an order that found nobody to ask is tried again.
	RetryInterval time.Duration
	// TickInterval is how often the loop looks for work.
	TickInterval time.Duration
	// FirstOfferTarget is the SLO: first offer this soon after the shop accepts.
	FirstOfferTarget time.Duration
	// SearchRadiusMeters and CandidateLimit bound the courier search.
	SearchRadiusMeters float64
	CandidateLimit     int
	// BatchSize is how many waiting orders one tick takes; Workers handle them in parallel.
	BatchSize int
	Workers   int
}

// DefaultConfig returns the production settings.
func DefaultConfig() Config {
	return Config{
		OfferTTL: 20 * time.Second, RetryInterval: 2 * time.Second, TickInterval: 500 * time.Millisecond,
		FirstOfferTarget: 30 * time.Second, SearchRadiusMeters: 3000, CandidateLimit: 50,
		BatchSize: 50, Workers: 8,
	}
}

// Deps are the ports a Dispatcher needs.
type Deps struct {
	Store    ports.Dispatches
	Couriers ports.Couriers
	Metrics  ports.Metrics
	IDs      ports.IDGenerator
	Log      *slog.Logger
	Now      func() time.Time // nil: time.Now
	Config   Config
}

// Dispatcher offers accepted orders to couriers.
type Dispatcher struct {
	Deps
}

// New validates the dependencies and returns a Dispatcher.
func New(d Deps) (*Dispatcher, error) {
	if d.Store == nil || d.Couriers == nil || d.Metrics == nil || d.IDs == nil || d.Log == nil {
		return nil, errors.New("dispatch: store, couriers, metrics, ids and log are required")
	}
	c := d.Config
	if c.OfferTTL <= 0 || c.RetryInterval <= 0 || c.TickInterval <= 0 || c.FirstOfferTarget <= 0 ||
		c.SearchRadiusMeters <= 0 || c.CandidateLimit < 1 || c.BatchSize < 1 || c.Workers < 1 {
		return nil, errors.New("dispatch: every config value must be positive")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Dispatcher{Deps: d}, nil
}

// HandleOrderEvent consumes an orders.order.<state>.v1 event. Accepted starts
// dispatch; delivered and cancelled end it; every other state is none of our
// business. Handling the same event again changes nothing.
func (d *Dispatcher) HandleOrderEvent(ctx context.Context, e domain.Event) error {
	switch e.Type {
	case domain.OrderAcceptedType:
		o, err := domain.ParseOrderEvent(e)
		if err != nil {
			return err
		}
		started, err := d.Store.Start(ctx, e.ID, o)
		if err != nil {
			return fmt.Errorf("start dispatch of order %s: %w", o.ID, err)
		}
		if !started {
			d.Log.InfoContext(ctx, "order already known, nothing started", "order_id", o.ID, "event_id", e.ID)
		}
		return nil
	case domain.OrderDeliveredType, domain.OrderCancelledType:
		o, err := domain.ParseOrderEvent(e)
		if err != nil {
			return err
		}
		if err := d.Store.Close(ctx, e.ID, o); err != nil {
			return fmt.Errorf("close dispatch of order %s: %w", o.ID, err)
		}
		return nil
	default:
		return nil
	}
}

// Respond is a courier's answer to an offer.
func (d *Dispatcher) Respond(ctx context.Context, id domain.OfferID, courier domain.CourierID, accept bool) (domain.Offer, error) {
	offer, err := d.Store.Respond(ctx, id, courier, accept, d.IDs.NewID(), d.Now())
	if err != nil {
		return domain.Offer{}, err
	}
	d.Log.InfoContext(ctx, "offer answered", "offer_id", offer.ID, "order_id", offer.OrderID, "courier_id", offer.CourierID, "status", offer.Status)
	return offer, nil
}

// Run works until ctx is cancelled: each tick expires offers, counts late
// orders and offers every due order to its nearest free courier.
func (d *Dispatcher) Run(ctx context.Context) {
	t := time.NewTicker(d.Config.TickInterval)
	defer t.Stop()
	for {
		if err := d.Tick(ctx); err != nil && !errors.Is(err, context.Canceled) {
			d.Log.ErrorContext(ctx, "dispatch tick", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick does one round of work.
func (d *Dispatcher) Tick(ctx context.Context) error {
	now := d.Now()
	var errs []error
	if _, err := d.Store.ExpireDue(ctx, now, 500); err != nil {
		errs = append(errs, fmt.Errorf("expire offers: %w", err))
	}
	late, err := d.Store.MarkLate(ctx, now, d.Config.FirstOfferTarget)
	if err != nil {
		errs = append(errs, fmt.Errorf("count late orders: %w", err))
	}
	for range late {
		d.Metrics.FirstOffer(ctx, domain.FirstOfferLate)
	}
	orders, err := d.Store.ClaimWaiting(ctx, now, d.Config.BatchSize, d.Config.RetryInterval)
	if err != nil {
		errs = append(errs, fmt.Errorf("claim waiting orders: %w", err))
	}
	var wg sync.WaitGroup
	next := make(chan domain.Order)
	for range min(d.Config.Workers, max(len(orders), 1)) {
		wg.Go(func() {
			for o := range next {
				if err := d.OfferOrder(ctx, o); err != nil && !errors.Is(err, context.Canceled) {
					d.Log.WarnContext(ctx, "order not offered, will retry", "order_id", o.ID, "error", err)
				}
			}
		})
	}
	for _, o := range orders {
		next <- o
	}
	close(next)
	wg.Wait()
	return errors.Join(errs...)
}

// OfferOrder offers the order to the nearest courier that is free and was not
// asked about it before. When there is none, it stays waiting.
func (d *Dispatcher) OfferOrder(ctx context.Context, o domain.Order) error {
	candidates, err := d.Couriers.Nearby(ctx, o.Pickup, d.Config.SearchRadiusMeters, d.Config.CandidateLimit)
	if err != nil {
		return fmt.Errorf("find couriers near order %s: %w", o.ID, err)
	}
	asked, err := d.Store.AskedCouriers(ctx, o.ID)
	if err != nil {
		return fmt.Errorf("list couriers asked about order %s: %w", o.ID, err)
	}
	for _, c := range candidates {
		if asked[c.CourierID] {
			continue
		}
		res, err := d.Store.Offer(ctx, ports.OfferRequest{
			OrderID: o.ID, CourierID: c.CourierID, OfferID: domain.OfferID(d.IDs.NewID()), EventID: d.IDs.NewID(),
			Now: d.Now(), TTL: d.Config.OfferTTL, Target: d.Config.FirstOfferTarget,
		})
		switch {
		case err == nil:
			if res.FirstOffer != "" {
				d.Metrics.FirstOffer(ctx, res.FirstOffer)
			}
			d.Log.InfoContext(ctx, "order offered", "order_id", o.ID, "courier_id", c.CourierID,
				"offer_id", res.Offer.ID, "distance_m", int(c.Distance))
			return nil
		case errors.Is(err, domain.ErrCourierBusy), errors.Is(err, domain.ErrAlreadyOffered):
			continue // the next nearest
		case errors.Is(err, domain.ErrNotWaiting):
			return nil // answered, cancelled or taken by another worker meanwhile
		default:
			return fmt.Errorf("offer order %s to courier %s: %w", o.ID, c.CourierID, err)
		}
	}
	d.Log.DebugContext(ctx, "no free courier for order", "order_id", o.ID, "candidates", len(candidates))
	return nil
}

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
