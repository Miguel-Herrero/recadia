// Package mysql implements the storage ports on MySQL 8.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	driver "github.com/go-sql-driver/mysql"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

const errDuplicateKey = 1062

// Open connects with sane pool limits and checks the connection.
func Open(ctx context.Context, dsn string) (*sql.DB, error) {
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse MySQL DSN: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = 30 * time.Second
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	connector, err := driver.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("MySQL connector: %w", err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping MySQL: %w", err)
	}
	return db, nil
}

// Store implements ports.ItemRepository, ports.Outbox and ports.Projections.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a Store on db.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

// Create stores the item and its events in one transaction.
func (s *Store) Create(ctx context.Context, item domain.Item, events ...domain.Event) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO items (id, name, category, created_at) VALUES (?, ?, ?, ?)`,
			item.ID, item.Name, item.Category, item.CreatedAt); err != nil {
			return fmt.Errorf("insert item: %w", err)
		}
		for _, e := range events {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO outbox (id, event_type, aggregate_id, payload, occurred_at) VALUES (?, ?, ?, ?, ?)`,
				e.ID, e.Type, e.AggregateID, e.Payload, e.OccurredAt.UTC()); err != nil {
				return fmt.Errorf("insert outbox event: %w", err)
			}
		}
		return nil
	})
}

// Get returns an item, or domain.ErrNotFound.
func (s *Store) Get(ctx context.Context, id domain.ItemID) (domain.Item, error) {
	var it domain.Item
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, category, created_at FROM items WHERE id = ?`, id).
		Scan(&it.ID, &it.Name, &it.Category, &it.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Item{}, fmt.Errorf("item %s: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Item{}, fmt.Errorf("select item: %w", err)
	}
	return it, nil
}

// PublishPending locks a batch of unpublished events (SKIP LOCKED, so several
// relays can run), publishes them in order and marks them published. It stops
// at the first failure so events of one aggregate keep their order.
func (s *Store) PublishPending(ctx context.Context, limit int, publish func(context.Context, domain.Event) error) (int, error) {
	published := 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		events, err := pendingEvents(ctx, tx, limit)
		if err != nil {
			return err
		}
		for _, e := range events {
			if err := publish(ctx, e); err != nil {
				return fmt.Errorf("publish event %s: %w", e.ID, err)
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE outbox SET published_at = ? WHERE id = ?`, s.now().UTC(), e.ID); err != nil {
				return fmt.Errorf("mark event %s published: %w", e.ID, err)
			}
			published++
		}
		return nil
	})
	if err != nil && published > 0 {
		// The transaction rolled back, so the published events stay pending and
		// will be published again. Consumers deduplicate by event ID.
		published = 0
	}
	return published, err
}

// OldestPendingAge is how long the oldest unpublished event has been waiting,
// or 0 when there is none. It reads, never locks, so it does not compete with the relay.
func (s *Store) OldestPendingAge(ctx context.Context) (time.Duration, error) {
	var oldest sql.NullTime
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(occurred_at) FROM outbox WHERE published_at IS NULL`).Scan(&oldest); err != nil {
		return 0, fmt.Errorf("select oldest pending event: %w", err)
	}
	if !oldest.Valid {
		return 0, nil
	}
	return max(0, s.now().Sub(oldest.Time)), nil
}

func pendingEvents(ctx context.Context, tx *sql.Tx, limit int) ([]domain.Event, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, event_type, aggregate_id, payload, occurred_at FROM outbox
		 WHERE published_at IS NULL ORDER BY occurred_at, id LIMIT ? FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return nil, fmt.Errorf("select pending events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var events []domain.Event
	for rows.Next() {
		var e domain.Event
		if err := rows.Scan(&e.ID, &e.Type, &e.AggregateID, &e.Payload, &e.OccurredAt); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read pending events: %w", err)
	}
	return events, nil
}

// ApplyItemCreated records the event for consumer and updates the count in
// one transaction. A duplicate event changes nothing and returns false.
func (s *Store) ApplyItemCreated(ctx context.Context, consumer, eventID, category string) (bool, error) {
	applied := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO processed_events (consumer, event_id, processed_at) VALUES (?, ?, ?)`,
			consumer, eventID, s.now().UTC())
		var mysqlErr *driver.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == errDuplicateKey {
			return nil
		}
		if err != nil {
			return fmt.Errorf("record processed event: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO category_counts (category, items) VALUES (?, 1)
			 ON DUPLICATE KEY UPDATE items = items + 1`, category); err != nil {
			return fmt.Errorf("update category count: %w", err)
		}
		applied = true
		return nil
	})
	return applied, err
}

// CategoryCount returns how many items a category has.
func (s *Store) CategoryCount(ctx context.Context, category string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT items FROM category_counts WHERE category = ?`, category).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("select category count: %w", err)
	}
	return n, nil
}

func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
