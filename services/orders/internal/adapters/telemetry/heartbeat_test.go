package telemetry

import (
	"context"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// An idle service has incremented no counter, yet its export must still carry a metric:
// target_info is sent along with metrics, and ServiceDown depends on it.
func TestHeartbeatIsExportedWithoutTraffic(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	started := time.Unix(1_700_000_000, 0)
	if err := registerHeartbeat(mp, started); err != nil {
		t.Fatal(err)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "service_start_time_seconds" {
				continue
			}
			g, ok := m.Data.(metricdata.Gauge[int64])
			if !ok || len(g.DataPoints) != 1 || g.DataPoints[0].Value != started.Unix() {
				t.Fatalf("unexpected heartbeat data: %#v", m.Data)
			}
			return
		}
	}
	t.Fatal("no service_start_time_seconds in the export of an idle service")
}
