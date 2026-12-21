package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/ports"
)

// Prometheus names, as the lite Prometheus stores them:
//
//	city_view_events_received_total{kind}   events read off the bus: position, order, assignment
//	city_view_events_malformed_total        events of a known type that could not be used
//	city_view_changes_total{kind}           changes the view decided to tell browsers, once each
//	city_view_events_streamed_total{kind}   changes written to a browser, once per browser
//	city_view_clients_dropped_total         browsers cut off for not keeping up
//	city_view_clients                       browsers connected now
//	city_view_open_orders                   orders on the map now
//
// changes / received for kind="position" is how much the throttle coalesces.
const (
	ReceivedMetric  = "city_view.events.received"
	MalformedMetric = "city_view.events.malformed"
	ChangesMetric   = "city_view.changes"
	StreamedMetric  = "city_view.events.streamed"
	DroppedMetric   = "city_view.clients.dropped"
	ClientsMetric   = "city_view.clients"
	OpenMetric      = "city_view.open_orders"
)

// Metrics implements ports.Metrics.
type Metrics struct {
	received  metric.Int64Counter
	malformed metric.Int64Counter
	changes   metric.Int64Counter
	streamed  metric.Int64Counter
	dropped   metric.Int64Counter
}

var _ ports.Metrics = (*Metrics)(nil)

// NewMetrics registers the counters. kinds are the kinds of change that exist: they are counted
// once at zero, so a series that has not happened yet is present and "none yet" is not mistaken
// for "not reported".
func NewMetrics(m metric.Meter, receivedKinds, changeKinds []string) (*Metrics, error) {
	x := &Metrics{}
	var err error
	if x.received, err = m.Int64Counter(ReceivedMetric, metric.WithUnit("{event}"),
		metric.WithDescription("Events read off the bus, by what they are about.")); err != nil {
		return nil, fmt.Errorf("received counter: %w", err)
	}
	if x.malformed, err = m.Int64Counter(MalformedMetric, metric.WithUnit("{event}"),
		metric.WithDescription("Events of a type the view reads whose body could not be used.")); err != nil {
		return nil, fmt.Errorf("malformed counter: %w", err)
	}
	if x.changes, err = m.Int64Counter(ChangesMetric, metric.WithUnit("{change}"),
		metric.WithDescription("Changes of the city told to browsers, counted once however many are watching.")); err != nil {
		return nil, fmt.Errorf("changes counter: %w", err)
	}
	if x.streamed, err = m.Int64Counter(StreamedMetric, metric.WithUnit("{event}"),
		metric.WithDescription("Server-Sent Events written to browsers.")); err != nil {
		return nil, fmt.Errorf("streamed counter: %w", err)
	}
	if x.dropped, err = m.Int64Counter(DroppedMetric, metric.WithUnit("{client}"),
		metric.WithDescription("Browsers cut off because they did not keep up.")); err != nil {
		return nil, fmt.Errorf("dropped counter: %w", err)
	}
	ctx := context.Background()
	for _, k := range receivedKinds {
		x.received.Add(ctx, 0, kind(k))
	}
	for _, k := range changeKinds {
		x.changes.Add(ctx, 0, kind(k))
		x.streamed.Add(ctx, 0, kind(k))
	}
	x.malformed.Add(ctx, 0)
	x.dropped.Add(ctx, 0)
	return x, nil
}

func kind(k string) metric.AddOption {
	return metric.WithAttributeSet(attribute.NewSet(attribute.String("kind", k)))
}

// Received counts an event read off the bus.
func (x *Metrics) Received(k string) { x.received.Add(context.Background(), 1, kind(k)) }

// Malformed counts an event that could not be used.
func (x *Metrics) Malformed() { x.malformed.Add(context.Background(), 1) }

// Changed counts a change the view decided to tell browsers.
func (x *Metrics) Changed(k string) { x.changes.Add(context.Background(), 1, kind(k)) }

// Streamed counts a change written to one browser.
func (x *Metrics) Streamed(k string) { x.streamed.Add(context.Background(), 1, kind(k)) }

// Dropped counts a browser cut off.
func (x *Metrics) Dropped() { x.dropped.Add(context.Background(), 1) }

// RegisterGauges reports how many browsers are connected and how many orders are on the map. A
// running service always reports them, which is also what makes its target_info (and so the
// ServiceDown alert) work while nobody is watching.
func RegisterGauges(m metric.Meter, clients, open func() int) error {
	c, err := m.Int64ObservableGauge(ClientsMetric, metric.WithUnit("{client}"), metric.WithDescription("Browsers connected now."))
	if err != nil {
		return fmt.Errorf("clients gauge: %w", err)
	}
	o, err := m.Int64ObservableGauge(OpenMetric, metric.WithUnit("{order}"), metric.WithDescription("Orders on the map now."))
	if err != nil {
		return fmt.Errorf("open orders gauge: %w", err)
	}
	if _, err := m.RegisterCallback(func(_ context.Context, ob metric.Observer) error {
		ob.ObserveInt64(c, int64(clients()))
		ob.ObserveInt64(o, int64(open()))
		return nil
	}, c, o); err != nil {
		return fmt.Errorf("gauges callback: %w", err)
	}
	return nil
}
