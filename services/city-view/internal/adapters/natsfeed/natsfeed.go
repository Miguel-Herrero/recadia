// Package natsfeed reads the events of the city off NATS JetStream, without owning a thing: it
// creates no stream and keeps no consumer on the server, so a stopped view leaves nothing behind.
package natsfeed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/ports"
)

// Source is one stream and the subject of it the view reads, replayed from a moment in the past.
type Source struct {
	Stream  string
	Subject string
	// Replay is how far back the view starts reading, so that a restarted view knows the open
	// orders and where couriers are without a database.
	Replay time.Duration
}

// The streams of the platform (each service owns its own; this reads them all).
const (
	OrdersStream     = "ORDERS"
	DispatchStream   = "DISPATCH"
	PositionsStream  = "COURIER_LOCATION"
	OrderSubject     = "orders.order.*.v1"
	AssignedSubject  = domain.OrderAssignedType
	PositionSubject  = domain.PositionRecordedType
	waitForStreamGap = 2 * time.Second
)

// envelope is the wire format shared by the services.
type envelope struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Payload    json.RawMessage `json:"payload"`
}

// Feed reads the sources into a sink.
type Feed struct {
	js      jetstream.JetStream
	sources []Source
	sink    ports.Sink
	log     *slog.Logger
	now     func() time.Time

	caughtUp atomic.Int32 // how many sources have read everything that was there when they started
}

// New returns a Feed; call Run to start it.
func New(js jetstream.JetStream, sources []Source, sink ports.Sink, log *slog.Logger) *Feed {
	return &Feed{js: js, sources: sources, sink: sink, log: log, now: time.Now}
}

// CaughtUp says whether every source has read the history it started from: from then on the view
// shows the city as it is, not as it was a minute ago.
func (f *Feed) CaughtUp() bool { return int(f.caughtUp.Load()) >= len(f.sources) }

// Run reads until ctx ends. A stream that does not exist yet is waited for: the view may start
// before the service that owns it has ever run.
func (f *Feed) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	errc := make(chan error, len(f.sources))
	for _, s := range f.sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f.read(ctx, s); err != nil && ctx.Err() == nil {
				errc <- fmt.Errorf("%s: %w", s.Stream, err)
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case err := <-errc:
		return err
	case <-done:
		return nil
	}
}

func (f *Feed) read(ctx context.Context, s Source) error {
	stream, err := f.waitForStream(ctx, s.Stream)
	if err != nil {
		return err
	}
	start := f.now().Add(-s.Replay)
	var once sync.Once
	count := func() {
		once.Do(func() {
			f.caughtUp.Add(1)
			f.log.InfoContext(ctx, "caught up", "stream", s.Stream, "subject", s.Subject)
		})
	}
	if f.nothingSince(ctx, stream, s.Subject, start) {
		count() // no history to wait for
	}
	cons, err := stream.OrderedConsumer(ctx, jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{s.Subject},
		DeliverPolicy:  jetstream.DeliverByStartTimePolicy,
		OptStartTime:   &start,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}
	cc, err := cons.Consume(func(msg jetstream.Msg) {
		f.handle(ctx, msg)
		if md, err := msg.Metadata(); err == nil && md.NumPending == 0 {
			count()
		}
	}, jetstream.ConsumeErrHandler(func(_ jetstream.ConsumeContext, err error) {
		f.log.WarnContext(ctx, "reading interrupted; it resumes by itself", "stream", s.Stream, "error", err)
	}))
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	<-ctx.Done()
	cc.Stop()
	return nil
}

// nothingSince says whether the stream holds no event for the subject since start, so that there
// is no history to wait for.
func (f *Feed) nothingSince(ctx context.Context, stream jetstream.Stream, subject string, start time.Time) bool {
	m, err := stream.GetLastMsgForSubject(ctx, subject)
	if errors.Is(err, jetstream.ErrMsgNotFound) {
		return true
	}
	return err == nil && m.Time.Before(start)
}

func (f *Feed) waitForStream(ctx context.Context, name string) (jetstream.Stream, error) {
	for {
		s, err := f.js.Stream(ctx, name)
		if err == nil {
			return s, nil
		}
		f.log.WarnContext(ctx, "stream not available yet", "stream", name, "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(waitForStreamGap):
		}
	}
}

func (f *Feed) handle(ctx context.Context, msg jetstream.Msg) {
	var e envelope
	if err := json.Unmarshal(msg.Data(), &e); err != nil || e.Type == "" {
		f.log.WarnContext(ctx, "skipping a message that is not an event", "subject", msg.Subject())
		return
	}
	err := f.sink.Apply(domain.Fact{ID: e.ID, Type: e.Type, OccurredAt: e.OccurredAt, Payload: e.Payload})
	if errors.Is(err, domain.ErrInvalid) {
		// Retrying would never help, and the sink has counted it. The text names the event, not a person.
		f.log.WarnContext(ctx, "skipping an event that cannot be used", "subject", msg.Subject(), "event_id", e.ID, "error", err)
	}
}
