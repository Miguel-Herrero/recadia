// Package mysql implements the storage ports on MySQL 8.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	driver "github.com/go-sql-driver/mysql"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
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

// Store implements ports.OrderRepository and ports.Outbox.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a Store on db.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

const orderColumns = `id, shop_id, customer_id, pickup_lat, pickup_lng, dropoff_lat, dropoff_lng, city,
	state, cancel_reason, cancelled_with_cost, created_at, updated_at`

type scanner interface{ Scan(dest ...any) error }

func scanOrder(row scanner) (domain.Order, error) {
	var o domain.Order
	var reason sql.NullString
	err := row.Scan(&o.ID, &o.ShopID, &o.CustomerID, &o.Pickup.Lat, &o.Pickup.Lng, &o.Dropoff.Lat, &o.Dropoff.Lng,
		&o.City, &o.State, &reason, &o.CancelledWithCost, &o.CreatedAt, &o.UpdatedAt)
	o.CancelReason = reason.String
	return o, err
}

func nullable(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func insertEvents(ctx context.Context, tx *sql.Tx, events []domain.Event) error {
	for _, e := range events {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO outbox (id, event_type, aggregate_id, payload, occurred_at) VALUES (?, ?, ?, ?, ?)`,
			e.ID, e.Type, e.AggregateID, e.Payload, e.OccurredAt.UTC()); err != nil {
			return fmt.Errorf("insert outbox event: %w", err)
		}
	}
	return nil
}

// Create stores the order and its events in one transaction. A second order with
// the same idempotency key is not stored: the first one is returned instead.
func (s *Store) Create(ctx context.Context, key string, o domain.Order, events ...domain.Event) (domain.Order, bool, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO orders (id, idempotency_key, shop_id, customer_id, pickup_lat, pickup_lng, dropoff_lat, dropoff_lng,
			   city, state, cancel_reason, cancelled_with_cost, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			o.ID, key, o.ShopID, o.CustomerID, o.Pickup.Lat, o.Pickup.Lng, o.Dropoff.Lat, o.Dropoff.Lng,
			o.City, o.State, nullable(o.CancelReason), o.CancelledWithCost, o.CreatedAt, o.UpdatedAt); err != nil {
			return fmt.Errorf("insert order: %w", err)
		}
		return insertEvents(ctx, tx, events)
	})
	var mysqlErr *driver.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == errDuplicateKey {
		// Rolled back: neither the order nor its events exist. The key was used before.
		existing, getErr := scanOrder(s.db.QueryRowContext(ctx,
			`SELECT `+orderColumns+` FROM orders WHERE idempotency_key = ?`, key))
		if getErr != nil {
			return domain.Order{}, false, fmt.Errorf("select order by idempotency key: %w", errors.Join(err, getErr))
		}
		return existing, false, nil
	}
	if err != nil {
		return domain.Order{}, false, err
	}
	return o, true, nil
}

// Get returns an order, or domain.ErrNotFound.
func (s *Store) Get(ctx context.Context, id domain.OrderID) (domain.Order, error) {
	o, err := scanOrder(s.db.QueryRowContext(ctx, `SELECT `+orderColumns+` FROM orders WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Order{}, fmt.Errorf("order %s: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Order{}, fmt.Errorf("select order: %w", err)
	}
	return o, nil
}

// Transition locks the order row (SELECT ... FOR UPDATE), so concurrent
// transitions of one order queue up and each sees the state the previous left.
func (s *Store) Transition(ctx context.Context, id domain.OrderID,
	apply func(domain.Order) (domain.Order, []domain.Event, error)) (domain.Order, error) {
	var moved domain.Order
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		current, err := scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderColumns+` FROM orders WHERE id = ? FOR UPDATE`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("order %s: %w", id, domain.ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}
		next, events, err := apply(current)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE orders SET state = ?, cancel_reason = ?, cancelled_with_cost = ?, updated_at = ? WHERE id = ?`,
			next.State, nullable(next.CancelReason), next.CancelledWithCost, next.UpdatedAt, id); err != nil {
			return fmt.Errorf("update order: %w", err)
		}
		if err := insertEvents(ctx, tx, events); err != nil {
			return err
		}
		moved = next
		return nil
	})
	if err != nil {
		return domain.Order{}, err
	}
	return moved, nil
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
		// will be published again. The bus drops the repeat by event ID.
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
