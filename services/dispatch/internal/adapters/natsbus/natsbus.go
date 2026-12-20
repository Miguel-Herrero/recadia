// Package natsbus publishes and consumes domain events on NATS JetStream.
package natsbus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/semconv/v1.45.0/messagingconv"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

// envelope is the wire format shared with the orders service. Schemas move to
// protobuf with a registry after M1.
type envelope struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	AggregateID string          `json:"aggregate_id"`
	OccurredAt  time.Time       `json:"occurred_at"`
	Payload     json.RawMessage `json:"payload"`
}

// EnsureStream creates or updates the stream that holds the service's own events.
// The subject of an event is its type. The duplicate window makes publishing the
// same event ID twice a no-op.
func EnsureStream(ctx context.Context, js jetstream.JetStream, name, subjectFilter string) (jetstream.Stream, error) {
	s, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       name,
		Subjects:   []string{subjectFilter},
		Storage:    jetstream.FileStorage,
		Retention:  jetstream.LimitsPolicy,
		MaxAge:     7 * 24 * time.Hour,
		Duplicates: 10 * time.Minute,
	})
	if err != nil {
		return nil, fmt.Errorf("ensure stream %s: %w", name, err)
	}
	return s, nil
}

// WaitForStream returns a stream owned by another service, waiting until it
// exists: dispatch may start before orders has ever run.
func WaitForStream(ctx context.Context, js jetstream.JetStream, name string, log *slog.Logger) (jetstream.Stream, error) {
	for {
		s, err := js.Stream(ctx, name)
		if err == nil {
			return s, nil
		}
		log.WarnContext(ctx, "stream not available yet", "stream", name, "error", err)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for stream %s: %w", name, errors.Join(err, ctx.Err()))
		case <-time.After(2 * time.Second):
		}
	}
}

// Publisher implements ports.EventPublisher.
type Publisher struct{ js jetstream.JetStream }

// NewPublisher returns a Publisher.
func NewPublisher(js jetstream.JetStream) *Publisher { return &Publisher{js: js} }

// Publish waits for the stream's acknowledgement. The event ID is the message
// ID, so JetStream drops a republished event inside the duplicate window.
func (p *Publisher) Publish(ctx context.Context, e domain.Event) error {
	data, err := json.Marshal(envelope{ID: e.ID, Type: e.Type, AggregateID: e.AggregateID, OccurredAt: e.OccurredAt, Payload: e.Payload})
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	msg := &nats.Msg{Subject: e.Type, Data: data, Header: nats.Header{}}
	msg.Header.Set("Event-Type", e.Type)
	if _, err := p.js.PublishMsg(ctx, msg, jetstream.WithMsgID(e.ID)); err != nil {
		return fmt.Errorf("publish %s: %w", e.Type, err)
	}
	return nil
}

// Handler processes one event. Returning an error wrapping domain.ErrInvalid
// stops redelivery; any other error means "try again later".
type Handler func(ctx context.Context, e domain.Event) error

// ConsumerConfig configures a durable consumer.
type ConsumerConfig struct {
	Durable    string
	Subject    string
	MaxDeliver int
	AckWait    time.Duration
	// Backoff between redeliveries after a failure.
	Backoff time.Duration
	// NewOnly starts a consumer that does not exist yet at the end of the stream
	// instead of at its beginning. An existing consumer keeps its position.
	NewOnly bool
}

// Consume starts a durable pull consumer. Messages that keep failing stop
// after MaxDeliver attempts; JetStream then emits a max-deliveries advisory,
// which is the dead-letter signal to alert on. Stop the returned context to stop.
func Consume(ctx context.Context, s jetstream.Stream, cfg ConsumerConfig, h Handler, log *slog.Logger) (jetstream.ConsumeContext, error) {
	deliver := jetstream.DeliverAllPolicy
	if cfg.NewOnly {
		deliver = jetstream.DeliverNewPolicy
	}
	c, err := s.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:       cfg.Durable,
		FilterSubject: cfg.Subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: deliver,
		MaxDeliver:    cfg.MaxDeliver,
		AckWait:       cfg.AckWait,
	})
	if err != nil {
		return nil, fmt.Errorf("consumer %s: %w", cfg.Durable, err)
	}
	duration, err := messagingconv.NewProcessDuration(otel.Meter("natsbus"))
	if err != nil {
		return nil, fmt.Errorf("process duration metric: %w", err)
	}
	return c.Consume(func(msg jetstream.Msg) {
		start := time.Now()
		outcome := handle(ctx, msg, cfg, h, log)
		attrs := []attribute.KeyValue{duration.AttrDestinationName(cfg.Subject), duration.AttrConsumerGroupName(cfg.Durable)}
		if outcome != "" {
			attrs = append(attrs, duration.AttrErrorType(messagingconv.ErrorTypeAttr(outcome)))
		}
		duration.Record(ctx, time.Since(start).Seconds(), "process", messagingconv.SystemNameAttr("nats"), attrs...)
	})
}

// handle processes one message and returns "" on success, or the error type
// recorded in the processing metric.
func handle(ctx context.Context, msg jetstream.Msg, cfg ConsumerConfig, h Handler, log *slog.Logger) string {
	var env envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil || env.ID == "" {
		log.ErrorContext(ctx, "dropping malformed message", "subject", msg.Subject(), "error", err)
		_ = msg.Term()
		return "malformed"
	}
	e := domain.Event{ID: env.ID, Type: env.Type, AggregateID: env.AggregateID, OccurredAt: env.OccurredAt, Payload: env.Payload}
	err := h(ctx, e)
	switch {
	case err == nil:
		if err := msg.Ack(); err != nil {
			log.WarnContext(ctx, "ack failed; the event will be redelivered", "event_id", e.ID, "error", err)
			return "ack_failed"
		}
		return ""
	case errors.Is(err, domain.ErrInvalid):
		log.ErrorContext(ctx, "dropping event that can never succeed", "event_id", e.ID, "error", err)
		_ = msg.Term()
		return "invalid"
	default:
		log.WarnContext(ctx, "event failed; will retry", "event_id", e.ID, "error", err)
		_ = msg.NakWithDelay(cfg.Backoff)
		return "retry"
	}
}
