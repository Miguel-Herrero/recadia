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

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

// envelope is the wire format. Schemas move to protobuf with a registry in M1.
type envelope struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	AggregateID string          `json:"aggregate_id"`
	OccurredAt  time.Time       `json:"occurred_at"`
	Payload     json.RawMessage `json:"payload"`
}

// Subject returns the subject an event type is published on.
func Subject(prefix, eventType string) string { return prefix + "." + eventType }

// EnsureStream creates or updates the stream that holds the service's events,
// keeping each for maxAge. The duplicate window makes publishing the same
// event ID twice a no-op.
func EnsureStream(ctx context.Context, js jetstream.JetStream, name, subjectPrefix string, maxAge time.Duration) (jetstream.Stream, error) {
	s, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       name,
		Subjects:   []string{subjectPrefix + ".>"},
		Storage:    jetstream.FileStorage,
		Retention:  jetstream.LimitsPolicy,
		MaxAge:     maxAge,
		Duplicates: min(10*time.Minute, maxAge),
	})
	if err != nil {
		return nil, fmt.Errorf("ensure stream %s: %w", name, err)
	}
	return s, nil
}

// Publisher implements ports.EventPublisher.
type Publisher struct {
	js     jetstream.JetStream
	prefix string
}

// NewPublisher returns a Publisher for subjects under prefix.
func NewPublisher(js jetstream.JetStream, subjectPrefix string) *Publisher {
	return &Publisher{js: js, prefix: subjectPrefix}
}

// Publish waits for the stream's acknowledgement. The event ID is the message
// ID, so JetStream drops a republished event inside the duplicate window.
func (p *Publisher) Publish(ctx context.Context, e domain.Event) error {
	data, err := json.Marshal(envelope{ID: e.ID, Type: e.Type, AggregateID: e.AggregateID, OccurredAt: e.OccurredAt, Payload: e.Payload})
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	msg := &nats.Msg{Subject: Subject(p.prefix, e.Type), Data: data, Header: nats.Header{}}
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
}

// Consume starts a durable pull consumer. Messages that keep failing stop
// after MaxDeliver attempts; JetStream then emits a max-deliveries advisory,
// which is the dead-letter signal to alert on. Stop the returned context to stop.
func Consume(ctx context.Context, s jetstream.Stream, cfg ConsumerConfig, h Handler, log *slog.Logger) (jetstream.ConsumeContext, error) {
	c, err := s.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:       cfg.Durable,
		FilterSubject: cfg.Subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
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
