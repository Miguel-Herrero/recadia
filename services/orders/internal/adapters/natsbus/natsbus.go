// Package natsbus publishes domain events on NATS JetStream.
package natsbus

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

// DuplicateWindow is how long the stream remembers event IDs. Publishing an ID
// again inside the window is a no-op, which is what makes a relay that died
// after publishing and before marking safe to retry. The relay retries within
// seconds, far inside the window.
const DuplicateWindow = 24 * time.Hour

// envelope is the wire format. Schemas move to protobuf with a registry after M1.
type envelope struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	AggregateID string          `json:"aggregate_id"`
	OccurredAt  time.Time       `json:"occurred_at"`
	Payload     json.RawMessage `json:"payload"`
}

// EnsureStream creates or updates the stream that holds the events whose
// subjects match subjectFilter (for example "orders.>"). The subject of an event
// is its type.
func EnsureStream(ctx context.Context, js jetstream.JetStream, name, subjectFilter string) (jetstream.Stream, error) {
	s, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       name,
		Subjects:   []string{subjectFilter},
		Storage:    jetstream.FileStorage,
		Retention:  jetstream.LimitsPolicy,
		MaxAge:     7 * 24 * time.Hour,
		Duplicates: DuplicateWindow,
	})
	if err != nil {
		return nil, fmt.Errorf("ensure stream %s: %w", name, err)
	}
	return s, nil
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
