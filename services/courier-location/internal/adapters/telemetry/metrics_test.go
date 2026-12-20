package telemetry_test

import (
	"context"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/telemetry"
)

func TestMetricsCountPositionsAndDroppedEvents(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	m, err := telemetry.NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	m.PositionsReceived(3, 1)
	m.PositionAge(1500 * time.Millisecond)
	m.EventDropped("queue_full")

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			seen[md.Name] = true
		}
	}
	for _, name := range []string{"courier_location_positions_total", "courier_location_position_age_seconds", "courier_location_events_dropped_total"} {
		if !seen[name] {
			t.Errorf("metric %s not recorded", name)
		}
	}
}
