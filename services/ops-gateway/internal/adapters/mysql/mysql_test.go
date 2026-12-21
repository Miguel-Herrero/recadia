package mysql_test

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

func dsn(user, password, host, port string) string {
	return user + ":" + password + "@tcp(" + net.JoinHostPort(host, port) + ")/"
}

type env struct {
	root, reader, audit *sql.DB
	r                   *mysql.Reader
	a                   *mysql.Audit
}

func newEnv(t *testing.T) *env {
	t.Helper()
	host, port := testinfra.MySQL(t)
	open := func(user, password, database string) *sql.DB {
		db, err := mysql.Open(dsn(user, password, host, port), database, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	ordersDB := open("ops_reader", testinfra.ReaderPassword, testinfra.OrdersDB)
	e := &env{
		root:   open("root", testinfra.RootPassword, ""),
		reader: ordersDB,
		audit:  open("ops_audit", testinfra.AuditPassword, testinfra.OpsDB),
		r:      mysql.NewReader(ordersDB, open("ops_reader", testinfra.ReaderPassword, testinfra.DispatchDB)),
	}
	e.a = mysql.NewAudit(e.audit)
	return e
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.root.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func (e *env) seedOrder(t *testing.T, id, state, city string, updated time.Time) {
	t.Helper()
	e.exec(t, "INSERT INTO recadia.orders (id, idempotency_key, shop_id, customer_id, pickup_lat, pickup_lng, dropoff_lat, dropoff_lng, city, state, cancel_reason, created_at, updated_at) VALUES (?, ?, 'shop-1', 'customer-secret-77', 40.4168, -3.7038, 40.43217, -3.68123, ?, ?, ?, ?, ?)",
		id, "key-"+id, city, state, sql.NullString{String: "call me on 555-0100", Valid: state == "cancelled"}, t0.Add(-5*time.Hour), updated)
}

func TestReaderReadsOrdersAndTheirHistory(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedOrder(t, "o-1", "cancelled", "madrid", t0)
	e.seedOrder(t, "o-2", "accepted", "madrid", t0.Add(-3*time.Hour))
	e.seedOrder(t, "o-3", "accepted", "lisbon", t0.Add(-2*time.Hour))
	e.seedOrder(t, "o-4", "accepted", "madrid", t0.Add(-10*time.Minute))
	for i, s := range []string{"placed", "accepted", "cancelled"} {
		e.exec(t, "INSERT INTO recadia.outbox (id, event_type, aggregate_id, payload, occurred_at) VALUES (?, ?, 'o-1', ?, ?)",
			"00000000-0000-0000-0000-00000000000"+string(rune('1'+i)), "orders.order."+s+".v1", `{"customer_id":"customer-secret-77"}`, t0.Add(time.Duration(i)*time.Minute))
	}
	e.exec(t, "INSERT INTO recadia.outbox (id, event_type, aggregate_id, payload, occurred_at) VALUES ('00000000-0000-0000-0000-0000000000ff', 'dispatch.something.v1', 'o-1', '{}', ?)", t0)

	o, err := e.r.Order(ctx, "o-1")
	if err != nil || o.State != "cancelled" || o.CustomerID != "customer-secret-77" || o.CancelReasonLength != len("call me on 555-0100") || o.Dropoff.Lat != 40.43217 {
		t.Fatalf("order = %+v, %v", o, err)
	}
	if _, err := e.r.Order(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a missing order: %v", err)
	}

	h, err := e.r.OrderHistory(ctx, "o-1", 10)
	if err != nil || len(h) != 3 || h[0].State != "placed" || h[2].State != "cancelled" || !h[1].At.Equal(t0.Add(time.Minute)) {
		t.Fatalf("history = %+v, %v", h, err)
	}
	if h, _ = e.r.OrderHistory(ctx, "o-1", 2); len(h) != 2 {
		t.Errorf("the limit was not applied: %d rows", len(h))
	}

	stuck, err := e.r.OrdersInState(ctx, "accepted", t0.Add(-time.Hour), "", 10)
	if err != nil || len(stuck) != 2 || stuck[0].ID != "o-2" || stuck[1].ID != "o-3" {
		t.Fatalf("stuck = %+v, %v; want o-2 then o-3, oldest first, and not the recent o-4", stuck, err)
	}
	if stuck, _ = e.r.OrdersInState(ctx, "accepted", t0.Add(-time.Hour), "lisbon", 10); len(stuck) != 1 || stuck[0].ID != "o-3" {
		t.Errorf("city filter: %+v", stuck)
	}
	if stuck, _ = e.r.OrdersInState(ctx, "accepted", t0.Add(-time.Hour), "", 1); len(stuck) != 1 {
		t.Errorf("the limit was not applied: %d rows", len(stuck))
	}
}

func TestReaderReadsDispatch(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.exec(t, "INSERT INTO recadia_dispatch.dispatch_orders (id, city, pickup_lat, pickup_lng, accepted_at, state, courier_id, next_attempt_at, first_offer_at, first_offer_outcome) VALUES ('o-1', 'madrid', 40.4, -3.7, ?, 'assigned', 'courier-secret-9', ?, ?, 'within')", t0, t0, t0.Add(time.Minute))
	e.exec(t, "INSERT INTO recadia_dispatch.dispatch_orders (id, city, pickup_lat, pickup_lng, accepted_at, state, next_attempt_at) VALUES ('o-2', 'madrid', 40.4, -3.7, ?, 'waiting', ?)", t0, t0)
	for i, c := range []string{"courier-secret-8", "courier-secret-9"} {
		e.exec(t, "INSERT INTO recadia_dispatch.offers (id, order_id, courier_id, status, created_at, expires_at) VALUES (?, 'o-1', ?, 'open', ?, ?)",
			"00000000-0000-0000-0000-00000000000"+string(rune('1'+i)), c, t0.Add(time.Duration(i)*time.Minute), t0.Add(time.Hour))
	}

	d, err := e.r.DispatchOrder(ctx, "o-1")
	if err != nil || d.State != "assigned" || d.CourierID != "courier-secret-9" || d.FirstOfferAt == nil || d.FirstOfferOutcome != "within" {
		t.Fatalf("dispatch = %+v, %v", d, err)
	}
	d, err = e.r.DispatchOrder(ctx, "o-2")
	if err != nil || d.CourierID != "" || d.FirstOfferAt != nil {
		t.Errorf("an order not yet offered = %+v, %v", d, err)
	}
	if _, err := e.r.DispatchOrder(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a missing order: %v", err)
	}
	offers, err := e.r.Offers(ctx, "o-1", 10)
	if err != nil || len(offers) != 2 || offers[0].CourierID != "courier-secret-8" {
		t.Errorf("offers = %+v, %v", offers, err)
	}
}

func TestTheAccountsCanDoOnlyWhatTheyAreFor(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedOrder(t, "o-1", "accepted", "madrid", t0)

	denied := func(db *sql.DB, what, q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err == nil {
			t.Errorf("%s: the database allowed it", what)
		} else if !strings.Contains(err.Error(), "denied") {
			t.Errorf("%s: %v (want an access denied)", what, err)
		}
	}
	for what, q := range map[string]string{
		"reader updating an order":             "UPDATE recadia.orders SET state = 'delivered'",
		"reader deleting an order":             "DELETE FROM recadia.orders",
		"reader inserting an offer":            "INSERT INTO recadia_dispatch.offers (id, order_id, courier_id, status, created_at, expires_at) VALUES ('x','x','x','x',NOW(),NOW())",
		"reader reading the idempotency key":   "SELECT idempotency_key FROM recadia.orders",
		"reader reading an event's payload":    "SELECT payload FROM recadia.outbox",
		"reader reading the courier holds":     "SELECT * FROM recadia_dispatch.courier_holds",
		"reader reading the audit log":         "SELECT * FROM recadia_ops.audit_log",
		"reader writing the audit log":         "INSERT INTO recadia_ops.audit_log (at, caller, purpose, operation, arguments, outcome, rows_returned) VALUES (NOW(),'x','x','x','{}','ok',0)",
		"reader reading star from orders":      "SELECT * FROM recadia.orders",
		"reader creating a table":              "CREATE TABLE recadia.x (a int)",
		"audit account reading the audit log":  "SELECT * FROM recadia_ops.audit_log",
		"audit account changing the audit log": "UPDATE recadia_ops.audit_log SET caller = 'x'",
		"audit account deleting from the log":  "DELETE FROM recadia_ops.audit_log",
		"audit account reading an order":       "SELECT id FROM recadia.orders",
	} {
		db := e.reader
		if strings.HasPrefix(what, "audit") {
			db = e.audit
		}
		denied(db, what, q)
	}
}

func TestAuditRecordsACall(t *testing.T) {
	e := newEnv(t)
	err := e.a.Record(context.Background(), domain.AuditEntry{
		At: t0, Caller: "agent:builder", Purpose: "issue:85", Operation: "get_order", Arguments: `{"order_id":"o-1"}`, Outcome: "ok", Rows: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	var caller, purpose, op, args, outcome string
	var rows int
	row := e.root.QueryRowContext(context.Background(), "SELECT caller, purpose, operation, arguments, outcome, rows_returned FROM recadia_ops.audit_log")
	if err := row.Scan(&caller, &purpose, &op, &args, &outcome, &rows); err != nil {
		t.Fatal(err)
	}
	if caller != "agent:builder" || purpose != "issue:85" || op != "get_order" || args != `{"order_id":"o-1"}` || outcome != "ok" || rows != 3 {
		t.Errorf("row = %v %v %v %v %v %v", caller, purpose, op, args, outcome, rows)
	}
}

func TestAnExpiredContextIsADeadlineError(t *testing.T) {
	e := newEnv(t)
	e.seedOrder(t, "o-1", "accepted", "madrid", t0)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := e.r.Order(ctx, "o-1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v; want a deadline error", err)
	}
}
