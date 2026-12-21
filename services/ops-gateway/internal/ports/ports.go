// Package ports holds the interfaces the use case needs from the outside.
package ports

import (
	"context"
	"time"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

// Reader reads what the services keep, and nothing else. It returns raw records, personal data
// included: masking happens in the use case, so that no adapter can forget it. Every method takes
// the most rows it may return; a Reader that returns more is wrong.
type Reader interface {
	// Order returns domain.ErrNotFound when there is no such order.
	Order(ctx context.Context, id string) (domain.Order, error)
	// OrderHistory returns the states an order reached, oldest first.
	OrderHistory(ctx context.Context, id string, limit int) ([]domain.StateChange, error)
	// OrdersInState returns orders in state whose last change is before cutoff, oldest first.
	// An empty city means any.
	OrdersInState(ctx context.Context, state string, cutoff time.Time, city string, limit int) ([]domain.Order, error)
	// DispatchOrder returns domain.ErrNotFound when dispatch never saw the order.
	DispatchOrder(ctx context.Context, id string) (domain.DispatchOrder, error)
	// Offers returns the offers made for an order, oldest first.
	Offers(ctx context.Context, id string, limit int) ([]domain.Offer, error)
}

// Auditor keeps the record of every call. It only ever adds.
type Auditor interface {
	Record(ctx context.Context, e domain.AuditEntry) error
}

// Metrics counts what the gateway does.
type Metrics interface {
	Call(operation, outcome string, took time.Duration)
	AuditFailed()
}
