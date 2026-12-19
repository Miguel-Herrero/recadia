package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

// ItemCreatedType is the type of the event published when an item is created.
// The version suffix changes only with a breaking change to the payload.
const ItemCreatedType = "item.created.v1"

// Event is a fact that happened. It is stored in the outbox in the same
// transaction as the change, then published; consumers deduplicate by ID.
type Event struct {
	ID          string
	Type        string
	AggregateID string
	OccurredAt  time.Time
	Payload     []byte
}

// ItemCreatedPayload is the body of an ItemCreatedType event.
type ItemCreatedPayload struct {
	ItemID   ItemID `json:"item_id"`
	Name     string `json:"name"`
	Category string `json:"category"`
}

// NewItemCreated builds the event for a newly created item.
func NewItemCreated(eventID string, item Item) (Event, error) {
	if eventID == "" {
		return Event{}, fmt.Errorf("%w: empty event id", ErrInvalid)
	}
	payload, err := json.Marshal(ItemCreatedPayload{ItemID: item.ID, Name: item.Name, Category: item.Category})
	if err != nil {
		return Event{}, fmt.Errorf("encode %s: %w", ItemCreatedType, err)
	}
	return Event{
		ID:          eventID,
		Type:        ItemCreatedType,
		AggregateID: string(item.ID),
		OccurredAt:  item.CreatedAt,
		Payload:     payload,
	}, nil
}

// ParseItemCreated decodes the payload of an ItemCreatedType event.
func ParseItemCreated(e Event) (ItemCreatedPayload, error) {
	if e.Type != ItemCreatedType {
		return ItemCreatedPayload{}, fmt.Errorf("%w: event type %q, want %q", ErrInvalid, e.Type, ItemCreatedType)
	}
	var p ItemCreatedPayload
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		return ItemCreatedPayload{}, fmt.Errorf("%w: decode %s: %w", ErrInvalid, e.Type, err)
	}
	if p.ItemID == "" || p.Category == "" {
		return ItemCreatedPayload{}, fmt.Errorf("%w: %s without item id or category", ErrInvalid, e.Type)
	}
	return p, nil
}
