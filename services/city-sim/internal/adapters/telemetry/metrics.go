package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
)

// Prometheus names, as the lite Prometheus stores them:
//
//	city_sim_orders_total{scenario, run, stage}          orders that reached a stage
//	city_sim_courier_answers_total{scenario, run, answer} couriers' answers to offers
//	city_sim_first_offer_total{scenario, run, result}    accepted orders by within / late / never
//	city_sim_first_offer_seconds{scenario, run}          accept to first offer on the bus
//	city_sim_failures_total{scenario, run, what}         calls to the services that did not work
//
// "run" is one execution: a counter that restarts with the next run cannot be confused with the last.
const (
	OrdersMetric       = "city_sim.orders"
	AnswersMetric      = "city_sim.courier_answers"
	FirstOfferMetric   = "city_sim.first_offer"
	FirstOfferDuration = "city_sim.first_offer.duration"
	FailuresMetric     = "city_sim.failures"
)

// Metrics implements ports.Metrics.
type Metrics struct {
	base     metric.MeasurementOption
	orders   metric.Int64Counter
	answers  metric.Int64Counter
	first    metric.Int64Counter
	firstDur metric.Float64Histogram
	failures metric.Int64Counter
}

// NewMetrics registers the counters of one run.
func NewMetrics(m metric.Meter, scenario, run string) (*Metrics, error) {
	x := &Metrics{base: metric.WithAttributes(attribute.String("scenario", scenario), attribute.String("run", run))}
	var err error
	if x.orders, err = m.Int64Counter(OrdersMetric, metric.WithUnit("{order}"),
		metric.WithDescription("Simulated orders that reached a stage of their life.")); err != nil {
		return nil, fmt.Errorf("orders counter: %w", err)
	}
	if x.answers, err = m.Int64Counter(AnswersMetric, metric.WithUnit("{answer}"),
		metric.WithDescription("Simulated couriers' answers to offers.")); err != nil {
		return nil, fmt.Errorf("answers counter: %w", err)
	}
	if x.first, err = m.Int64Counter(FirstOfferMetric, metric.WithUnit("{order}"),
		metric.WithDescription("Accepted simulated orders by whether the first offer came in time.")); err != nil {
		return nil, fmt.Errorf("first offer counter: %w", err)
	}
	if x.firstDur, err = m.Float64Histogram(FirstOfferDuration, metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(1, 2, 5, 10, 20, 30, 45, 60, 120),
		metric.WithDescription("Time from the shop's accept to the first offer on the bus.")); err != nil {
		return nil, fmt.Errorf("first offer histogram: %w", err)
	}
	if x.failures, err = m.Int64Counter(FailuresMetric, metric.WithUnit("{call}"),
		metric.WithDescription("Calls to the services that did not work.")); err != nil {
		return nil, fmt.Errorf("failures counter: %w", err)
	}
	return x, nil
}

// ActiveRunsMetric is the gauge a running service always reports, which is also what makes
// its target_info (and so the ServiceDown alert) work while no scenario is being played.
const ActiveRunsMetric = "city_sim.runs.active"

// RegisterActiveRuns reports how many scenarios are being played now: 0 or 1.
func RegisterActiveRuns(m metric.Meter, active func() int) error {
	g, err := m.Int64ObservableGauge(ActiveRunsMetric, metric.WithUnit("{run}"),
		metric.WithDescription("Scenarios being played now."))
	if err != nil {
		return fmt.Errorf("active runs gauge: %w", err)
	}
	if _, err := m.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(g, int64(active()))
		return nil
	}, g); err != nil {
		return fmt.Errorf("active runs callback: %w", err)
	}
	return nil
}

func (x *Metrics) with(k, v string) metric.MeasurementOption {
	return metric.WithAttributeSet(attribute.NewSet(attribute.String(k, v)))
}

// Order counts an order reaching a stage.
func (x *Metrics) Order(stage string) {
	x.orders.Add(context.Background(), 1, x.base, x.with("stage", stage))
}

// Answer counts a courier's answer.
func (x *Metrics) Answer(v domain.Verdict) {
	x.answers.Add(context.Background(), 1, x.base, x.with("answer", string(v)))
}

// FirstOffer counts an accepted order's first offer.
func (x *Metrics) FirstOffer(result string, after time.Duration) {
	x.first.Add(context.Background(), 1, x.base, x.with("result", result))
	if result != "never" {
		x.firstDur.Record(context.Background(), after.Seconds(), x.base)
	}
}

// Failure counts a call that did not work.
func (x *Metrics) Failure(what string) {
	x.failures.Add(context.Background(), 1, x.base, x.with("what", what))
}
