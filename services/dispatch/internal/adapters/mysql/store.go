// Package mysql implements the storage ports on MySQL 8.
//
// Concurrency rules live here, as constraints: the primary key of courier_holds
// allows one open offer or assignment per courier, the unique key of offers
// allows one offer per courier and order, and the primary key of dispatch_orders
// allows one start per order. Every transaction takes the order's row lock first,
// so two transactions on one order queue up and none on different orders can
// deadlock on them.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	driver "github.com/go-sql-driver/mysql"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/ports"
)

const (
	errDuplicateKey = 1062
	errDeadlock     = 1213
)

// ConsumerName identifies this service's order-event consumer in processed_events.
const ConsumerName = "dispatch-orders"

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
	db.SetMaxOpenConns(30)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping MySQL: %w", err)
	}
	return db, nil
}

// Store implements ports.Dispatches.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

var _ ports.Dispatches = (*Store)(nil)

// NewStore returns a Store on db.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

func isDuplicate(err error) bool {
	var e *driver.MySQLError
	return errors.As(err, &e) && e.Number == errDuplicateKey
}

// recordEvent notes that this consumer handled eventID. It returns false when it had.
func recordEvent(ctx context.Context, tx *sql.Tx, eventID string, at time.Time) (bool, error) {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO processed_events (consumer, event_id, processed_at) VALUES (?, ?, ?)`, ConsumerName, eventID, at.UTC())
	if isDuplicate(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("record processed event: %w", err)
	}
	return true, nil
}

// Start records an accepted order as waiting.
func (s *Store) Start(ctx context.Context, eventID string, o domain.Order) (bool, error) {
	started := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		fresh, err := recordEvent(ctx, tx, eventID, now)
		if err != nil || !fresh {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO dispatch_orders (id, city, pickup_lat, pickup_lng, accepted_at, state, next_attempt_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			// Due since the shop accepted it: the first offer must not wait for anything.
			o.ID, o.City, o.Pickup.Lat, o.Pickup.Lng, o.AcceptedAt.UTC(), domain.Waiting, o.AcceptedAt.UTC())
		if isDuplicate(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("insert order: %w", err)
		}
		started = true
		return nil
	})
	return started, err
}

// Close ends dispatch for an order.
func (s *Store) Close(ctx context.Context, eventID string, o domain.Order) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		fresh, err := recordEvent(ctx, tx, eventID, now)
		if err != nil || !fresh {
			return err
		}
		// Remember an order we never saw, so a late "accepted" for it starts nothing.
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO dispatch_orders (id, city, pickup_lat, pickup_lng, accepted_at, state, next_attempt_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?) ON DUPLICATE KEY UPDATE id = id`,
			o.ID, o.City, o.Pickup.Lat, o.Pickup.Lng, o.AcceptedAt.UTC(), domain.Closed, now); err != nil {
			return fmt.Errorf("insert closed order: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE dispatch_orders SET state = ? WHERE id = ?`, domain.Closed, o.ID); err != nil {
			return fmt.Errorf("close order: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE offers SET status = ? WHERE order_id = ? AND status = ?`, domain.OfferWithdrawn, o.ID, domain.OfferOpen); err != nil {
			return fmt.Errorf("withdraw open offer: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM courier_holds WHERE order_id = ?`, o.ID); err != nil {
			return fmt.Errorf("release courier: %w", err)
		}
		return nil
	})
}

// ClaimWaiting takes the due waiting orders and postpones them by lease.
func (s *Store) ClaimWaiting(ctx context.Context, now time.Time, limit int, lease time.Duration) ([]domain.Order, error) {
	var orders []domain.Order
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		orders = nil
		rows, err := tx.QueryContext(ctx,
			`SELECT id, city, pickup_lat, pickup_lng, accepted_at FROM dispatch_orders
			 WHERE state = ? AND next_attempt_at <= ? ORDER BY accepted_at, id LIMIT ? FOR UPDATE SKIP LOCKED`,
			domain.Waiting, now.UTC(), limit)
		if err != nil {
			return fmt.Errorf("select due orders: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			o := domain.Order{State: domain.Waiting}
			if err := rows.Scan(&o.ID, &o.City, &o.Pickup.Lat, &o.Pickup.Lng, &o.AcceptedAt); err != nil {
				return fmt.Errorf("scan order: %w", err)
			}
			orders = append(orders, o)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read due orders: %w", err)
		}
		_ = rows.Close()
		for _, o := range orders {
			if _, err := tx.ExecContext(ctx,
				`UPDATE dispatch_orders SET next_attempt_at = ? WHERE id = ?`, now.Add(lease).UTC(), o.ID); err != nil {
				return fmt.Errorf("postpone order: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return orders, nil
}

// AskedCouriers lists the couriers already offered the order.
func (s *Store) AskedCouriers(ctx context.Context, id domain.OrderID) (map[domain.CourierID]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT courier_id FROM offers WHERE order_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("select offers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	asked := map[domain.CourierID]bool{}
	for rows.Next() {
		var c domain.CourierID
		if err := rows.Scan(&c); err != nil {
			return nil, fmt.Errorf("scan offer: %w", err)
		}
		asked[c] = true
	}
	return asked, rows.Err()
}

type orderRow struct {
	order   domain.Order
	outcome sql.NullString
}

// lockOrder takes the order's row lock and reads it. domain.ErrNotFound when unknown.
func lockOrder(ctx context.Context, tx *sql.Tx, id domain.OrderID) (orderRow, error) {
	r := orderRow{order: domain.Order{ID: id}}
	var courier sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT city, pickup_lat, pickup_lng, accepted_at, state, courier_id, first_offer_outcome
		 FROM dispatch_orders WHERE id = ? FOR UPDATE`, id).
		Scan(&r.order.City, &r.order.Pickup.Lat, &r.order.Pickup.Lng, &r.order.AcceptedAt, &r.order.State, &courier, &r.outcome)
	if errors.Is(err, sql.ErrNoRows) {
		return orderRow{}, fmt.Errorf("order %s: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return orderRow{}, fmt.Errorf("lock order: %w", err)
	}
	r.order.CourierID = domain.CourierID(courier.String)
	return r, nil
}

// Offer opens an offer for the order to the courier.
func (s *Store) Offer(ctx context.Context, r ports.OfferRequest) (ports.OfferResult, error) {
	var res ports.OfferResult
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		res = ports.OfferResult{}
		row, err := lockOrder(ctx, tx, r.OrderID)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrNotWaiting
		}
		if err != nil {
			return err
		}
		if row.order.State != domain.Waiting {
			return domain.ErrNotWaiting
		}
		now := r.Now.UTC()
		offer := domain.Offer{ID: r.OfferID, OrderID: r.OrderID, CourierID: r.CourierID, Status: domain.OfferOpen, CreatedAt: now, ExpiresAt: now.Add(r.TTL)}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO courier_holds (courier_id, order_id, offer_id) VALUES (?, ?, ?)`, r.CourierID, r.OrderID, r.OfferID); err != nil {
			if isDuplicate(err) {
				return domain.ErrCourierBusy
			}
			return fmt.Errorf("hold courier: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO offers (id, order_id, courier_id, status, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
			offer.ID, offer.OrderID, offer.CourierID, offer.Status, offer.CreatedAt, offer.ExpiresAt); err != nil {
			if isDuplicate(err) {
				return domain.ErrAlreadyOffered
			}
			return fmt.Errorf("insert offer: %w", err)
		}
		outcome := row.outcome.String
		if !row.outcome.Valid {
			outcome = string(domain.FirstOfferLate)
			if now.Sub(row.order.AcceptedAt) <= r.Target {
				outcome = string(domain.FirstOfferWithin)
			}
			res.FirstOffer = domain.FirstOffer(outcome)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE dispatch_orders SET state = ?, first_offer_at = COALESCE(first_offer_at, ?), first_offer_outcome = ? WHERE id = ?`,
			domain.Offered, now, outcome, r.OrderID); err != nil {
			return fmt.Errorf("mark order offered: %w", err)
		}
		ev, err := domain.NewOfferEvent(r.EventID, row.order, offer)
		if err != nil {
			return err
		}
		res.Offer = offer
		return insertEvent(ctx, tx, ev)
	})
	if err != nil {
		return ports.OfferResult{}, err
	}
	return res, nil
}

// Respond records a courier's answer to an offer.
func (s *Store) Respond(ctx context.Context, offerID domain.OfferID, courierID domain.CourierID, accept bool, eventID string, now time.Time) (domain.Offer, error) {
	var offer domain.Offer
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		// The order lock comes first, so find the order without locking the offer.
		var orderID domain.OrderID
		err := tx.QueryRowContext(ctx, `SELECT order_id FROM offers WHERE id = ?`, offerID).Scan(&orderID)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("offer %s: %w", offerID, domain.ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("select offer: %w", err)
		}
		row, err := lockOrder(ctx, tx, orderID)
		if err != nil {
			return err
		}
		offer = domain.Offer{ID: offerID, OrderID: orderID}
		if err := tx.QueryRowContext(ctx,
			`SELECT courier_id, status, created_at, expires_at FROM offers WHERE id = ? FOR UPDATE`, offerID).
			Scan(&offer.CourierID, &offer.Status, &offer.CreatedAt, &offer.ExpiresAt); err != nil {
			return fmt.Errorf("lock offer: %w", err)
		}
		if offer.CourierID != courierID {
			return fmt.Errorf("offer %s: %w", offerID, domain.ErrNotFound) // not yours: indistinguishable from unknown
		}
		if offer.Status != domain.OfferOpen || !now.Before(offer.ExpiresAt) {
			return domain.ErrOfferClosed
		}
		now = now.UTC()
		if accept {
			offer.Status = domain.OfferAccepted
			if _, err := tx.ExecContext(ctx,
				`UPDATE dispatch_orders SET state = ?, courier_id = ? WHERE id = ?`, domain.Assigned, offer.CourierID, orderID); err != nil {
				return fmt.Errorf("assign order: %w", err)
			}
		} else {
			offer.Status = domain.OfferRejected
			if _, err := tx.ExecContext(ctx, `DELETE FROM courier_holds WHERE courier_id = ? AND offer_id = ?`, offer.CourierID, offerID); err != nil {
				return fmt.Errorf("release courier: %w", err)
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE dispatch_orders SET state = ?, next_attempt_at = ? WHERE id = ?`, domain.Waiting, now, orderID); err != nil {
				return fmt.Errorf("reopen order: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE offers SET status = ? WHERE id = ?`, offer.Status, offerID); err != nil {
			return fmt.Errorf("update offer: %w", err)
		}
		if !accept {
			return nil
		}
		ev, err := domain.NewAssignedEvent(eventID, row.order, offer, now)
		if err != nil {
			return err
		}
		return insertEvent(ctx, tx, ev)
	})
	if err != nil {
		return domain.Offer{}, err
	}
	return offer, nil
}

type dueOffer struct {
	offer domain.OfferID
	order domain.OrderID
}

// dueOffers lists the open offers whose time has passed, oldest first, without locking them.
func (s *Store) dueOffers(ctx context.Context, now time.Time, limit int) ([]dueOffer, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, order_id FROM offers WHERE status = ? AND expires_at <= ? ORDER BY expires_at LIMIT ?`,
		domain.OfferOpen, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("select expired offers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var dues []dueOffer
	for rows.Next() {
		var d dueOffer
		if err := rows.Scan(&d.offer, &d.order); err != nil {
			return nil, fmt.Errorf("scan expired offer: %w", err)
		}
		dues = append(dues, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read expired offers: %w", err)
	}
	return dues, nil
}

// ExpireDue expires the open offers whose time has passed.
func (s *Store) ExpireDue(ctx context.Context, now time.Time, limit int) (int, error) {
	dues, err := s.dueOffers(ctx, now, limit)
	if err != nil {
		return 0, err
	}
	expired := 0
	var errs []error
	for _, d := range dues {
		done := false
		err := s.inTx(ctx, func(tx *sql.Tx) error {
			if _, err := lockOrder(ctx, tx, d.order); err != nil {
				return err
			}
			var status domain.OfferStatus
			var courier domain.CourierID
			if err := tx.QueryRowContext(ctx, `SELECT status, courier_id FROM offers WHERE id = ? FOR UPDATE`, d.offer).Scan(&status, &courier); err != nil {
				return fmt.Errorf("lock offer: %w", err)
			}
			if status != domain.OfferOpen {
				return nil // answered between the select and the lock
			}
			if _, err := tx.ExecContext(ctx, `UPDATE offers SET status = ? WHERE id = ?`, domain.OfferExpired, d.offer); err != nil {
				return fmt.Errorf("expire offer: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM courier_holds WHERE courier_id = ? AND offer_id = ?`, courier, d.offer); err != nil {
				return fmt.Errorf("release courier: %w", err)
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE dispatch_orders SET state = ?, next_attempt_at = ? WHERE id = ?`, domain.Waiting, now.UTC(), d.order); err != nil {
				return fmt.Errorf("reopen order: %w", err)
			}
			done = true
			return nil
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if done {
			expired++
		}
	}
	return expired, errors.Join(errs...)
}

// MarkLate marks the orders still without a first offer after target.
func (s *Store) MarkLate(ctx context.Context, now time.Time, target time.Duration) (int, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE dispatch_orders SET first_offer_outcome = ?
		 WHERE state = ? AND first_offer_outcome IS NULL AND accepted_at <= ?`,
		domain.FirstOfferLate, domain.Waiting, now.Add(-target).UTC())
	if err != nil {
		return 0, fmt.Errorf("mark late orders: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// OldestUnassigned is the age of the oldest unassigned order per city.
func (s *Store) OldestUnassigned(ctx context.Context, now time.Time) (map[string]time.Duration, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT city, MIN(accepted_at) FROM dispatch_orders WHERE state IN (?, ?) GROUP BY city`, domain.Waiting, domain.Offered)
	if err != nil {
		return nil, fmt.Errorf("select oldest unassigned orders: %w", err)
	}
	defer func() { _ = rows.Close() }()
	ages := map[string]time.Duration{}
	for rows.Next() {
		var city string
		var oldest time.Time
		if err := rows.Scan(&city, &oldest); err != nil {
			return nil, fmt.Errorf("scan oldest order: %w", err)
		}
		ages[city] = max(0, now.Sub(oldest))
	}
	return ages, rows.Err()
}

func insertEvent(ctx context.Context, tx *sql.Tx, e domain.Event) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO outbox (id, event_type, aggregate_id, payload, occurred_at) VALUES (?, ?, ?, ?, ?)`,
		e.ID, e.Type, e.AggregateID, e.Payload, e.OccurredAt.UTC()); err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}
	return nil
}

// PublishPending locks a batch of unpublished events (SKIP LOCKED, so several
// relays can run), publishes them in order and marks them published. It stops
// at the first failure so events of one aggregate keep their order.
func (s *Store) PublishPending(ctx context.Context, limit int, publish func(context.Context, domain.Event) error) (int, error) {
	published := 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		published = 0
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

// inTx runs fn in a transaction. InnoDB may pick a transaction as the victim of
// a deadlock between index locks of concurrent workers; nothing was changed
// then, so fn runs again (it must start from scratch each time), a few times.
func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	var err error
	for range 3 {
		if err = s.tryTx(ctx, fn); !isDeadlock(err) {
			return err
		}
	}
	return err
}

func isDeadlock(err error) bool {
	var e *driver.MySQLError
	return errors.As(err, &e) && e.Number == errDeadlock
}

func (s *Store) tryTx(ctx context.Context, fn func(*sql.Tx) error) error {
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
