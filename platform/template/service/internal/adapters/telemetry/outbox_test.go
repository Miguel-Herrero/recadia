package telemetry_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/telemetry"
)

// collect returns the gauge values reported in one collection.
func collect(t *testing.T, age func(context.Context) (time.Duration, error)) []float64 {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := telemetry.RegisterOutboxAge(mp.Meter("test"), "svc", log, age); err != nil {
		t.Fatal(err)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var got []float64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "svc.outbox.oldest_pending.age" {
				continue
			}
			if m.Unit != "s" {
				t.Errorf("unit %q, want s", m.Unit)
			}
			for _, dp := range m.Data.(metricdata.Gauge[float64]).DataPoints {
				got = append(got, dp.Value)
			}
		}
	}
	return got
}

func TestOutboxAgeReportsSecondsAndZeroWhenEmpty(t *testing.T) {
	if got := collect(t, func(context.Context) (time.Duration, error) { return 90 * time.Second, nil }); len(got) != 1 || got[0] != 90 {
		t.Errorf("waiting event: got %v, want [90]", got)
	}
	if got := collect(t, func(context.Context) (time.Duration, error) { return 0, nil }); len(got) != 1 || got[0] != 0 {
		t.Errorf("empty outbox: got %v, want [0]", got)
	}
}

func TestOutboxAgeReportsNothingWhenItCannotBeRead(t *testing.T) {
	if got := collect(t, func(context.Context) (time.Duration, error) { return 0, errors.New("db down") }); len(got) != 0 {
		t.Errorf("got %v, want no value: a failed read must not look like a healthy 0", got)
	}
}
