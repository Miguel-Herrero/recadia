package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/metric"
)

// OutboxAgeMetric is the OpenTelemetry name of the oldest-unpublished-event
// gauge of a service. Prometheus stores it as <service>_outbox_oldest_pending_age_seconds,
// the name the Service RED dashboard and the outbox alert of that service read.
func OutboxAgeMetric(serviceName string) string {
	return serviceName + ".outbox.oldest_pending.age"
}

// RegisterOutboxAge exposes how long the oldest unpublished outbox event has
// been waiting, 0 when there is none. age is read each time metrics are
// collected. When it fails nothing is reported for that collection, so the
// series goes stale instead of showing a healthy 0.
func RegisterOutboxAge(m metric.Meter, serviceName string, log *slog.Logger, age func(context.Context) (time.Duration, error)) error {
	g, err := m.Float64ObservableGauge(OutboxAgeMetric(serviceName),
		metric.WithUnit("s"),
		metric.WithDescription("Seconds the oldest unpublished outbox event has been waiting; 0 when none is."))
	if err != nil {
		return fmt.Errorf("outbox age gauge: %w", err)
	}
	_, err = m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		d, err := age(ctx)
		if err != nil {
			log.WarnContext(ctx, "outbox age not collected", "error", err)
			return nil
		}
		o.ObserveFloat64(g, d.Seconds())
		return nil
	}, g)
	if err != nil {
		return fmt.Errorf("outbox age callback: %w", err)
	}
	return nil
}
