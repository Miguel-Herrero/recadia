package asynqtask

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hibiken/asynq"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/semconv/v1.45.0/messagingconv"
)

func TestMeasureRecordsOutcomePerTask(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	duration, err := messagingconv.NewProcessDuration(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	results := []error{nil, errors.New("boom"), fmt.Errorf("bad: %w", asynq.SkipRetry)}
	for _, want := range results {
		h := measure(duration, "q")(asynq.HandlerFunc(func(context.Context, *asynq.Task) error { return want }))
		if got := h.ProcessTask(context.Background(), asynq.NewTask("item:index", nil)); !errors.Is(got, want) {
			t.Fatalf("middleware changed the error: got %v, want %v", got, want)
		}
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	counts := map[string]uint64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "messaging.process.duration" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Histogram[float64]).DataPoints {
				errType, _ := dp.Attributes.Value("error.type")
				dest, _ := dp.Attributes.Value("messaging.destination.name")
				if dest.AsString() != "item:index" {
					t.Errorf("destination = %q", dest.AsString())
				}
				counts[errType.AsString()] += dp.Count
			}
		}
	}
	want := map[string]uint64{"": 1, "retry": 1, "skip_retry": 1}
	if fmt.Sprint(counts) != fmt.Sprint(want) {
		t.Fatalf("counts by error.type = %v, want %v", counts, want)
	}
}
