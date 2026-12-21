package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/ports"
)

// Prometheus names, as the lite Prometheus stores them:
//
//	ops_gateway_calls_total{operation,outcome}        calls by operation and what became of them
//	ops_gateway_call_duration_seconds{operation}      how long a call took, refused ones included
//	ops_gateway_audit_failures_total                  calls whose answer was withheld because it could not be recorded
//
// operation is a name of the catalog or "unknown"; outcome is one of domain.Outcomes.
const (
	CallsMetric         = "ops_gateway.calls"
	DurationMetric      = "ops_gateway.call.duration"
	AuditFailuresMetric = "ops_gateway.audit.failures"
)

// Metrics implements ports.Metrics.
type Metrics struct {
	calls    metric.Int64Counter
	duration metric.Float64Histogram
	failures metric.Int64Counter
}

var _ ports.Metrics = (*Metrics)(nil)

// NewMetrics registers the instruments. Every operation and outcome is counted once at zero, so
// "has not happened yet" is not mistaken for "not reported".
func NewMetrics(m metric.Meter, operations, outcomes []string) (*Metrics, error) {
	x := &Metrics{}
	var err error
	if x.calls, err = m.Int64Counter(CallsMetric, metric.WithUnit("{call}"),
		metric.WithDescription("Calls to the gateway, by operation and outcome.")); err != nil {
		return nil, fmt.Errorf("calls counter: %w", err)
	}
	if x.duration, err = m.Float64Histogram(DurationMetric, metric.WithUnit("s"),
		metric.WithDescription("How long a call took.")); err != nil {
		return nil, fmt.Errorf("duration histogram: %w", err)
	}
	if x.failures, err = m.Int64Counter(AuditFailuresMetric, metric.WithUnit("{call}"),
		metric.WithDescription("Calls not answered because the audit log could not be written.")); err != nil {
		return nil, fmt.Errorf("audit failures counter: %w", err)
	}
	ctx := context.Background()
	for _, op := range append(append([]string{}, operations...), "unknown") {
		for _, o := range outcomes {
			x.calls.Add(ctx, 0, attrs(op, o))
		}
	}
	x.failures.Add(ctx, 0)
	return x, nil
}

func attrs(op, outcome string) metric.AddOption {
	return metric.WithAttributeSet(attribute.NewSet(attribute.String("operation", op), attribute.String("outcome", outcome)))
}

// Call counts one call and times it.
func (x *Metrics) Call(operation, outcome string, took time.Duration) {
	ctx := context.Background()
	x.calls.Add(ctx, 1, attrs(operation, outcome))
	x.duration.Record(ctx, took.Seconds(), metric.WithAttributeSet(attribute.NewSet(attribute.String("operation", operation))))
}

// AuditFailed counts a call whose answer was withheld.
func (x *Metrics) AuditFailed() { x.failures.Add(context.Background(), 1) }
