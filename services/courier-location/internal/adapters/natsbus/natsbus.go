// Package natsbus publishes position events on NATS JetStream.
package natsbus

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

const (
	// StreamMaxAge is how long the bus keeps a position event. Positions are
	// personal data, so the stream is the shortest-lived copy there is: well
	// inside the one hour the service promises.
	StreamMaxAge = 30 * time.Minute
	// DuplicateWindow is how long the stream remembers event IDs.
	DuplicateWindow = 2 * time.Minute

	queueSize      = 4096
	workers        = 4
	publishTimeout = 2 * time.Second
)

// Reasons an event was not published, for the failure callback.
const (
	ReasonQueueFull = "queue_full"
	ReasonPublish   = "publish_failed"
)

// envelope is the wire format, the same as the other services'.
type envelope struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	AggregateID string          `json:"aggregate_id"`
	OccurredAt  time.Time       `json:"occurred_at"`
	Payload     json.RawMessage `json:"payload"`
}

// EnsureStream creates or updates the stream for subjects matching subjectFilter.
// It is held in memory: a position that a restart loses was replaced four
// seconds later by the next one, and nothing personal reaches a disk.
func EnsureStream(ctx context.Context, js jetstream.JetStream, name, subjectFilter string) (jetstream.Stream, error) {
	s, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       name,
		Subjects:   []string{subjectFilter},
		Storage:    jetstream.MemoryStorage,
		Retention:  jetstream.LimitsPolicy,
		MaxAge:     StreamMaxAge,
		Duplicates: DuplicateWindow,
	})
	if err != nil {
		return nil, fmt.Errorf("ensure stream %s: %w", name, err)
	}
	return s, nil
}

// Publisher implements ports.EventPublisher. Publish never waits for the bus:
// events go to a bounded queue that a few workers empty. When the bus is slow
// or down the queue fills and events are dropped and counted, because the
// stored position matters more than the announcement of it.
type Publisher struct {
	js        jetstream.JetStream
	subject   string
	onFailure func(reason string)
	log       *slog.Logger

	mu     sync.RWMutex
	closed bool
	queue  chan domain.Event
	wg     sync.WaitGroup
}

// NewPublisher starts the workers. onFailure is called with a Reason constant
// for every event that was not published. Call Close to drain and stop.
func NewPublisher(js jetstream.JetStream, subject string, onFailure func(reason string), log *slog.Logger) *Publisher {
	p := &Publisher{js: js, subject: subject, onFailure: onFailure, log: log, queue: make(chan domain.Event, queueSize)}
	for range workers {
		p.wg.Add(1)
		go p.work()
	}
	return p
}

// Publish queues the event without blocking.
func (p *Publisher) Publish(_ context.Context, e domain.Event) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		p.onFailure(ReasonQueueFull)
		return
	}
	select {
	case p.queue <- e:
	default:
		p.onFailure(ReasonQueueFull)
	}
}

// Close publishes what is queued and stops the workers. Publish after Close drops.
func (p *Publisher) Close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.queue)
	}
	p.mu.Unlock()
	p.wg.Wait()
}

func (p *Publisher) work() {
	defer p.wg.Done()
	for e := range p.queue {
		if err := p.send(e); err != nil {
			p.onFailure(ReasonPublish)
			// The error names the subject and stream, never the position.
			p.log.Warn("position event not published", "error", err)
		}
	}
}

// send waits for the stream's acknowledgement. The event ID is the message ID,
// so JetStream drops a republished event inside the duplicate window.
func (p *Publisher) send(e domain.Event) error {
	data, err := json.Marshal(envelope{ID: e.ID, Type: e.Type, AggregateID: string(e.CourierID), OccurredAt: e.OccurredAt, Payload: e.Payload})
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	msg := &nats.Msg{Subject: p.subject, Data: data, Header: nats.Header{}}
	msg.Header.Set("Event-Type", e.Type)
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()
	if _, err := p.js.PublishMsg(ctx, msg, jetstream.WithMsgID(e.ID)); err != nil {
		return fmt.Errorf("publish %s: %w", e.Type, err)
	}
	return nil
}
