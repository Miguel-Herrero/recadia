package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

// FirstOfferMetric is the OpenTelemetry name of the counter behind the first-offer SLO.
// Prometheus stores it as dispatch_first_offer_total{result="within"|"late"}.
const FirstOfferMetric = "dispatch.first_offer"

// UnassignedAgeMetric is the OpenTelemetry name of the unassigned-order age gauge.
// Prometheus stores it as dispatch_unassigned_order_oldest_age_seconds{city}.
const UnassignedAgeMetric = "dispatch.unassigned_order.oldest.age"

// FirstOffers implements ports.Metrics.
type FirstOffers struct{ c metric.Int64Counter }

// NewFirstOffers registers the first-offer counter. Each order is counted once:
// "within" when its first offer was made inside the target, "late" when it was
// made later or the target passed without one.
func NewFirstOffers(m metric.Meter) (*FirstOffers, error) {
	c, err := m.Int64Counter(FirstOfferMetric,
		metric.WithUnit("{order}"),
		metric.WithDescription("Accepted orders by whether their first offer to a courier came within the target."))
	if err != nil {
		return nil, fmt.Errorf("first offer counter: %w", err)
	}
	return &FirstOffers{c: c}, nil
}

// FirstOffer counts one order.
func (f *FirstOffers) FirstOffer(ctx context.Context, outcome domain.FirstOffer) {
	f.c.Add(ctx, 1, metric.WithAttributes(attribute.String("result", string(outcome))))
}

// RegisterUnassignedAge exposes, per city, how long the oldest accepted order
// without a courier has been waiting. A city that has had unassigned orders
// reports 0 once it has none, so its series does not go stale and an alert on
// it can resolve. When reading fails nothing is reported for that collection,
// so the series goes stale instead of showing a healthy 0.
func RegisterUnassignedAge(m metric.Meter, log *slog.Logger, now func() time.Time,
	ages func(ctx context.Context, now time.Time) (map[string]time.Duration, error)) error {
	g, err := m.Float64ObservableGauge(UnassignedAgeMetric,
		metric.WithUnit("s"),
		metric.WithDescription("Seconds the oldest accepted order without an assigned courier has been waiting, per city; 0 when none is."))
	if err != nil {
		return fmt.Errorf("unassigned age gauge: %w", err)
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	_, err = m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		byCity, err := ages(ctx, now())
		if err != nil {
			log.WarnContext(ctx, "unassigned order age not collected", "error", err)
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		for city := range byCity {
			seen[city] = true
		}
		for city := range seen {
			o.ObserveFloat64(g, byCity[city].Seconds(), metric.WithAttributes(attribute.String("city", city)))
		}
		return nil
	}, g)
	if err != nil {
		return fmt.Errorf("unassigned age callback: %w", err)
	}
	return nil
}
