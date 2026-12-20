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

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

func collectAll(t *testing.T, reader *sdkmetric.ManualReader) map[string]metricdata.Metrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func TestUnassignedAgePerCityAndBackToZero(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ages := map[string]time.Duration{"madrid": 11 * time.Minute, "lisbon": 30 * time.Second}
	var failure error
	err := telemetry.RegisterUnassignedAge(mp.Meter("test"), log, time.Now, func(context.Context, time.Time) (map[string]time.Duration, error) {
		return ages, failure
	})
	if err != nil {
		t.Fatal(err)
	}
	values := func() map[string]float64 {
		got := map[string]float64{}
		m, ok := collectAll(t, reader)[telemetry.UnassignedAgeMetric]
		if !ok {
			return got
		}
		if m.Unit != "s" {
			t.Errorf("unit %q, want s", m.Unit)
		}
		for _, dp := range m.Data.(metricdata.Gauge[float64]).DataPoints {
			city, _ := dp.Attributes.Value("city")
			got[city.AsString()] = dp.Value
		}
		return got
	}

	if got := values(); len(got) != 2 || got["madrid"] != 660 || got["lisbon"] != 30 {
		t.Errorf("got %v, want madrid 660 and lisbon 30", got)
	}
	ages = map[string]time.Duration{"lisbon": 5 * time.Second} // madrid has nothing waiting any more
	if got := values(); len(got) != 2 || got["madrid"] != 0 || got["lisbon"] != 5 {
		t.Errorf("got %v: a city that emptied must report 0, not vanish", got)
	}
	failure = errors.New("db down")
	if got := values(); len(got) != 0 {
		t.Errorf("got %v: a failed read must not look like a healthy 0", got)
	}
}

func TestFirstOfferCounterByResult(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	f, err := telemetry.NewFirstOffers(mp.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	f.FirstOffer(context.Background(), domain.FirstOfferWithin)
	f.FirstOffer(context.Background(), domain.FirstOfferWithin)
	f.FirstOffer(context.Background(), domain.FirstOfferLate)
	got := map[string]int64{}
	for _, dp := range collectAll(t, reader)[telemetry.FirstOfferMetric].Data.(metricdata.Sum[int64]).DataPoints {
		r, _ := dp.Attributes.Value("result")
		got[r.AsString()] = dp.Value
	}
	if got["within"] != 2 || got["late"] != 1 || len(got) != 2 {
		t.Errorf("got %v, want within 2 and late 1", got)
	}
}
