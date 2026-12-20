package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Metrics implements ports.Metrics and counts events that were not published.
// No metric carries a courier or a position.
type Metrics struct {
	positions metric.Int64Counter
	age       metric.Float64Histogram
	dropped   metric.Int64Counter
}

// NewMetrics registers the service's business metrics on meter:
//
//	courier_location_positions_total{result="accepted|stale"}
//	courier_location_position_age_seconds   how old a position was when it arrived
//	courier_location_events_dropped_total{reason}   events not published to the bus
func NewMetrics(meter metric.Meter) (*Metrics, error) {
	positions, err := meter.Int64Counter("courier_location_positions_total",
		metric.WithDescription("Positions received, by whether they became the courier's latest."))
	if err != nil {
		return nil, fmt.Errorf("positions counter: %w", err)
	}
	age, err := meter.Float64Histogram("courier_location_position_age_seconds",
		metric.WithDescription("Age of a position when the service received it."), metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.5, 1, 2, 4, 8, 15, 30, 60, 300))
	if err != nil {
		return nil, fmt.Errorf("position age histogram: %w", err)
	}
	dropped, err := meter.Int64Counter("courier_location_events_dropped_total",
		metric.WithDescription("Position events not published to the bus, by reason."))
	if err != nil {
		return nil, fmt.Errorf("dropped counter: %w", err)
	}
	return &Metrics{positions: positions, age: age, dropped: dropped}, nil
}

// PositionsReceived implements ports.Metrics.
func (m *Metrics) PositionsReceived(accepted, stale int) {
	ctx := context.Background()
	m.positions.Add(ctx, int64(accepted), metric.WithAttributes(attribute.String("result", "accepted")))
	m.positions.Add(ctx, int64(stale), metric.WithAttributes(attribute.String("result", "stale")))
}

// PositionAge implements ports.Metrics.
func (m *Metrics) PositionAge(age time.Duration) {
	m.age.Record(context.Background(), max(age, 0).Seconds())
}

// EventDropped counts a position event that was not published.
func (m *Metrics) EventDropped(reason string) {
	m.dropped.Add(context.Background(), 1, metric.WithAttributes(attribute.String("reason", reason)))
}
