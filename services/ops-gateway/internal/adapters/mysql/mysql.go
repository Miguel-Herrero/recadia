// Package mysql is the gateway's only door to data: a Reader over the databases of orders and
// dispatch, which it opens with an account that can only select the columns it needs, and an audit
// log in the gateway's own database, which its account can only add to.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/ports"
)

// errQueryTimeout is MySQL's "maximum statement execution time exceeded".
const errQueryTimeout = 3024

var identRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Open returns a pool for dsn, on database when it is not empty (the DSN of the audit log names its
// own). It does not connect: readiness reports a database that is not there.
//
// maxStatement, when positive, is given to MySQL as max_execution_time for every statement of the
// pool: the call's own time limit cuts the call, and this makes the server stop a statement that
// outlives it instead of leaving it running on the database.
func Open(dsn, database string, maxStatement time.Duration) (*sql.DB, error) {
	cfg, err := gomysql.ParseDSN(dsn)
	if err != nil {
		return nil, errors.New("the MySQL DSN cannot be parsed")
	}
	if database != "" {
		if !identRE.MatchString(database) {
			return nil, fmt.Errorf("%q is not a database name", database)
		}
		cfg.DBName = database
	}
	cfg.ParseTime, cfg.Loc = true, time.UTC
	if maxStatement > 0 {
		if cfg.Params == nil {
			cfg.Params = map[string]string{}
		}
		cfg.Params["max_execution_time"] = strconv.FormatInt(max(maxStatement.Milliseconds(), 1), 10)
	}
	connector, err := gomysql.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("MySQL connector: %w", err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(10 * time.Minute)
	return db, nil
}

// Every statement the gateway sends to the services' databases. They are constants: only values
// reach them, as parameters, and no argument of a call can change their shape.
const (
	orderColumns = `id, shop_id, customer_id, pickup_lat, pickup_lng, dropoff_lat, dropoff_lng, city, state,
  COALESCE(CHAR_LENGTH(cancel_reason), 0), cancelled_with_cost, created_at, updated_at`

	selectOrder = `SELECT ` + orderColumns + ` FROM orders WHERE id = ?`

	// Orders keeps only the current state; the states an order went through are the events it
	// announced, so the history is read from their type and time. The payload, which holds personal
	// data, is not selected and the account cannot read it.
	selectHistory = `SELECT event_type, occurred_at FROM outbox
  WHERE aggregate_id = ? AND event_type LIKE 'orders.order.%' ORDER BY occurred_at LIMIT ?`

	selectInState = `SELECT ` + orderColumns + ` FROM orders
  WHERE state = ? AND updated_at < ? ORDER BY updated_at, id LIMIT ?`

	selectInStateInCity = `SELECT ` + orderColumns + ` FROM orders
  WHERE state = ? AND updated_at < ? AND city = ? ORDER BY updated_at, id LIMIT ?`

	selectDispatchOrder = `SELECT id, city, state, courier_id, accepted_at, first_offer_at, first_offer_outcome
  FROM dispatch_orders WHERE id = ?`

	selectOffers = `SELECT id, courier_id, status, created_at, expires_at FROM offers
  WHERE order_id = ? ORDER BY created_at, id LIMIT ?`

	insertAudit = `INSERT INTO audit_log (at, caller, purpose, operation, arguments, outcome, rows_returned, detail)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
)

// Reader reads the databases of orders and dispatch.
type Reader struct{ orders, dispatch *sql.DB }

var _ ports.Reader = (*Reader)(nil)

// NewReader returns a Reader over a pool on the database of orders and one on the database of dispatch.
func NewReader(orders, dispatch *sql.DB) *Reader { return &Reader{orders: orders, dispatch: dispatch} }

func mapErr(err error) error {
	var me *gomysql.MySQLError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		return domain.ErrNotFound
	case errors.As(err, &me) && me.Number == errQueryTimeout:
		return context.DeadlineExceeded
	}
	return err
}

type scanner interface{ Scan(dest ...any) error }

func scanOrder(s scanner) (domain.Order, error) {
	var o domain.Order
	var cost bool
	err := s.Scan(&o.ID, &o.ShopID, &o.CustomerID, &o.Pickup.Lat, &o.Pickup.Lng, &o.Dropoff.Lat, &o.Dropoff.Lng,
		&o.City, &o.State, &o.CancelReasonLength, &cost, &o.CreatedAt, &o.UpdatedAt)
	o.CancelledWithCost = cost
	return o, err
}

// Order implements ports.Reader.
func (r *Reader) Order(ctx context.Context, id string) (domain.Order, error) {
	o, err := scanOrder(r.orders.QueryRowContext(ctx, selectOrder, id))
	return o, mapErr(err)
}

// OrderHistory implements ports.Reader.
func (r *Reader) OrderHistory(ctx context.Context, id string, limit int) ([]domain.StateChange, error) {
	rows, err := r.orders.QueryContext(ctx, selectHistory, id, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.StateChange
	for rows.Next() {
		var eventType string
		var s domain.StateChange
		if err := rows.Scan(&eventType, &s.At); err != nil {
			return nil, mapErr(err)
		}
		s.State = stateOf(eventType)
		out = append(out, s)
	}
	return out, mapErr(rows.Err())
}

// stateOf turns "orders.order.picked_up.v1" into "picked_up".
func stateOf(eventType string) string {
	s := strings.TrimPrefix(eventType, "orders.order.")
	state, _, _ := strings.Cut(s, ".")
	return state
}

// OrdersInState implements ports.Reader.
func (r *Reader) OrdersInState(ctx context.Context, state string, cutoff time.Time, city string, limit int) ([]domain.Order, error) {
	var rows *sql.Rows
	var err error
	if city == "" {
		rows, err = r.orders.QueryContext(ctx, selectInState, state, cutoff.UTC(), limit)
	} else {
		rows, err = r.orders.QueryContext(ctx, selectInStateInCity, state, cutoff.UTC(), city, limit)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, mapErr(err)
		}
		out = append(out, o)
	}
	return out, mapErr(rows.Err())
}

// DispatchOrder implements ports.Reader.
func (r *Reader) DispatchOrder(ctx context.Context, id string) (domain.DispatchOrder, error) {
	var d domain.DispatchOrder
	var courier, outcome sql.NullString
	var first sql.NullTime
	err := r.dispatch.QueryRowContext(ctx, selectDispatchOrder, id).
		Scan(&d.ID, &d.City, &d.State, &courier, &d.AcceptedAt, &first, &outcome)
	if err != nil {
		return domain.DispatchOrder{}, mapErr(err)
	}
	d.CourierID, d.FirstOfferOutcome = courier.String, outcome.String
	if first.Valid {
		t := first.Time
		d.FirstOfferAt = &t
	}
	return d, nil
}

// Offers implements ports.Reader.
func (r *Reader) Offers(ctx context.Context, id string, limit int) ([]domain.Offer, error) {
	rows, err := r.dispatch.QueryContext(ctx, selectOffers, id, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Offer
	for rows.Next() {
		var o domain.Offer
		if err := rows.Scan(&o.ID, &o.CourierID, &o.Status, &o.CreatedAt, &o.ExpiresAt); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, o)
	}
	return out, mapErr(rows.Err())
}

// Audit is the audit log, in the gateway's own database. Its account may insert and nothing else,
// so the gateway cannot change or delete what it has written.
type Audit struct{ db *sql.DB }

var _ ports.Auditor = (*Audit)(nil)

// NewAudit returns an Audit over db.
func NewAudit(db *sql.DB) *Audit { return &Audit{db: db} }

// Record implements ports.Auditor.
func (a *Audit) Record(ctx context.Context, e domain.AuditEntry) error {
	_, err := a.db.ExecContext(ctx, insertAudit,
		e.At.UTC(), e.Caller, e.Purpose, e.Operation, e.Arguments, e.Outcome, e.Rows, e.Detail)
	return err
}
