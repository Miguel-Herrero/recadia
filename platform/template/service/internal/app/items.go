// Package app holds the use cases. It depends only on the domain and on ports.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/ports"
)

// ProjectionConsumer names the consumer that keeps category counts, for deduplication.
const ProjectionConsumer = "category-counts"

// Deps are the ports the use cases need.
type Deps struct {
	Items       ports.ItemRepository
	Projections ports.Projections
	Tasks       ports.TaskQueue
	Categorizer ports.Categorizer
	IDs         ports.IDGenerator
	Now         func() time.Time
	Log         *slog.Logger
}

// Service implements the item use cases.
type Service struct{ d Deps }

// New returns a Service. Every dependency is required except Now and Log.
func New(d Deps) (*Service, error) {
	if d.Items == nil || d.Projections == nil || d.Tasks == nil || d.Categorizer == nil || d.IDs == nil {
		return nil, errors.New("app: missing dependency")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{d: d}, nil
}

// CreateItem validates and stores an item and records an ItemCreated event.
func (s *Service) CreateItem(ctx context.Context, name string) (domain.Item, error) {
	if _, err := domain.NewItem("pending", name, "", s.d.Now()); err != nil {
		return domain.Item{}, err
	}
	category, err := s.d.Categorizer.Categorize(ctx, name)
	if err != nil {
		// The categorizer is not critical: fall back instead of failing the request.
		s.d.Log.WarnContext(ctx, "categorizer failed, using fallback", "error", err)
		category = domain.UncategorizedCategory
	}
	item, err := domain.NewItem(domain.ItemID(s.d.IDs.NewID()), name, category, s.d.Now())
	if err != nil {
		return domain.Item{}, err
	}
	event, err := domain.NewItemCreated(s.d.IDs.NewID(), item)
	if err != nil {
		return domain.Item{}, err
	}
	if err := s.d.Items.Create(ctx, item, event); err != nil {
		return domain.Item{}, fmt.Errorf("create item: %w", err)
	}
	return item, nil
}

// GetItem returns an item, or domain.ErrNotFound.
func (s *Service) GetItem(ctx context.Context, id domain.ItemID) (domain.Item, error) {
	return s.d.Items.Get(ctx, id)
}

// HandleItemCreated reacts to an ItemCreated event. It is safe to call more
// than once with the same event: the projection is applied once, and the
// task is deduplicated by event ID.
func (s *Service) HandleItemCreated(ctx context.Context, e domain.Event) error {
	p, err := domain.ParseItemCreated(e)
	if err != nil {
		return err
	}
	applied, err := s.d.Projections.ApplyItemCreated(ctx, ProjectionConsumer, e.ID, p.Category)
	if err != nil {
		return fmt.Errorf("apply projection: %w", err)
	}
	if !applied {
		s.d.Log.InfoContext(ctx, "event already applied", "event_id", e.ID)
	}
	// Enqueued even when the projection was already applied: a previous
	// attempt may have failed after applying it and before enqueuing.
	if err := s.d.Tasks.EnqueueIndexItem(ctx, p.ItemID, e.ID); err != nil {
		return fmt.Errorf("enqueue index: %w", err)
	}
	return nil
}

// IndexItem is the deferred work for an item. Here it only checks the item exists.
func (s *Service) IndexItem(ctx context.Context, id domain.ItemID) error {
	item, err := s.d.Items.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("index %s: %w", id, err)
	}
	s.d.Log.InfoContext(ctx, "item indexed", "item_id", item.ID, "category", item.Category)
	return nil
}
