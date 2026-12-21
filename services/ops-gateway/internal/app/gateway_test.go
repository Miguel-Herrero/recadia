package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/fake"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/app"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

type rig struct {
	gw      *app.Gateway
	reader  *fake.Reader
	audit   *fake.Audit
	metrics *fake.Metrics
}

func newRig(t *testing.T, catalog domain.Catalog) *rig {
	t.Helper()
	r := &rig{
		reader: &fake.Reader{
			Orders: map[string]domain.Order{}, History: map[string][]domain.StateChange{},
			Dispatch: map[string]domain.DispatchOrder{}, OffersOf: map[string][]domain.Offer{},
		},
		audit: &fake.Audit{}, metrics: &fake.Metrics{},
	}
	m, err := domain.NewMasker([]byte("a-key-of-at-least-16-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	r.gw, err = app.New(catalog, r.reader, r.audit, m, r.metrics, func() time.Time { return now }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) addOrder(id, state string, since time.Duration) {
	r.reader.Orders[id] = domain.Order{
		ID: id, ShopID: "shop-1", CustomerID: "customer-secret-77", City: "madrid", State: state,
		Dropoff: domain.Coordinates{Lat: 40.43217, Lng: -3.68123}, CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-since),
	}
}

func req(op string, args map[string]any) domain.Request {
	return domain.Request{Caller: "agent:builder", Purpose: "issue:85", Operation: op, Arguments: args}
}

func TestGetOrderAnswersMaskedAndIsAudited(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	r.addOrder("o-1", "accepted", time.Hour)
	r.reader.History["o-1"] = []domain.StateChange{{State: "placed", At: now.Add(-3 * time.Hour)}, {State: "accepted", At: now.Add(-time.Hour)}}

	res, err := r.gw.Call(context.Background(), req(domain.GetOrder, map[string]any{"order_id": "o-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if res.RowCount != 3 || res.Cut != nil {
		t.Fatalf("rows = %d, cut = %v; want the order and two state changes", res.RowCount, res.Cut)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "customer-secret-77") || strings.Contains(string(b), "40.43217") {
		t.Errorf("personal data in the answer: %s", b)
	}
	e := r.audit.Entries()
	if len(e) != 1 || e[0].Caller != "agent:builder" || e[0].Purpose != "issue:85" || e[0].Operation != domain.GetOrder ||
		e[0].Rows != 3 || e[0].Outcome != domain.OutcomeOK || e[0].Arguments != `{"order_id":"o-1"}` {
		t.Errorf("audit = %+v", e)
	}
}

func TestACallWithoutIdentityIsRefusedAndStillAudited(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	r.addOrder("o-1", "accepted", time.Hour)
	for _, c := range []domain.Request{
		{Operation: domain.GetOrder, Arguments: map[string]any{"order_id": "o-1"}},
		{Caller: "agent:builder", Operation: domain.GetOrder, Arguments: map[string]any{"order_id": "o-1"}},
		{Purpose: "issue:85", Operation: domain.GetOrder, Arguments: map[string]any{"order_id": "o-1"}},
	} {
		res, err := r.gw.Call(context.Background(), c)
		if !errors.Is(err, domain.ErrRefused) || len(res.Rows) != 0 {
			t.Errorf("%+v: res %+v, err %v; want refused with no rows", c, res, err)
		}
	}
	e := r.audit.Entries()
	if len(e) != 3 {
		t.Fatalf("%d audit entries for 3 refused calls", len(e))
	}
	for _, x := range e {
		if x.Outcome != domain.OutcomeRefused || x.Operation != domain.GetOrder || x.Rows != 0 || x.Arguments == "" {
			t.Errorf("entry = %+v", x)
		}
	}
}

func TestUnknownOperationAndBadArgumentsAreAudited(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	if _, err := r.gw.Call(context.Background(), req("run_sql", map[string]any{"query": "select * from orders"})); !errors.Is(err, domain.ErrUnknownOperation) {
		t.Errorf("unknown operation: %v", err)
	}
	if _, err := r.gw.Call(context.Background(), req(domain.GetOrder, map[string]any{"order_id": "x' or 1=1"})); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad argument: %v", err)
	}
	if _, err := r.gw.Call(context.Background(), req(domain.GetOrder, map[string]any{"order_id": "nope"})); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("no such order: %v", err)
	}
	if e := r.audit.Entries()[0]; e.Operation != "run_sql" {
		t.Errorf("a well-formed unknown name must be recorded, got %q", e.Operation)
	}
	var got []string
	for _, e := range r.audit.Entries() {
		got = append(got, e.Outcome)
	}
	want := []string{domain.OutcomeUnknownOperation, domain.OutcomeInvalidArguments, domain.OutcomeNotFound}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("outcomes = %v, want %v", got, want)
	}
}

func TestRowLimitCutsAndSaysSo(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog().Capped(2, 0))
	for i, id := range []string{"o-1", "o-2", "o-3", "o-4"} {
		r.addOrder(id, "accepted", time.Duration(i+1)*time.Hour)
	}
	res, err := r.gw.Call(context.Background(), req(domain.ListOrdersInState, map[string]any{"state": "accepted", "older_than": "10m"}))
	if err != nil {
		t.Fatal(err)
	}
	if res.RowCount != 2 || len(res.Rows) != 2 || res.Cut == nil || res.Cut.By != "rows" || !strings.Contains(res.Cut.Message, "cut") {
		t.Fatalf("answer = %+v; want 2 rows and a cut by rows", res)
	}
	if e := r.audit.Entries(); e[0].Outcome != domain.OutcomeCut || e[0].Rows != 2 {
		t.Errorf("audit = %+v", e[0])
	}

	// Exactly at the limit is not a cut.
	r2 := newRig(t, domain.DefaultCatalog().Capped(2, 0))
	r2.addOrder("o-1", "accepted", time.Hour)
	r2.addOrder("o-2", "accepted", time.Hour)
	res, _ = r2.gw.Call(context.Background(), req(domain.ListOrdersInState, map[string]any{"state": "accepted", "older_than": "10m"}))
	if res.RowCount != 2 || res.Cut != nil {
		t.Errorf("answer at the limit = %+v; want 2 rows, no cut", res)
	}
}

func TestGetOrderHistoryIsCutAtTheRowLimitToo(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog().Capped(3, 0))
	r.addOrder("o-1", "delivered", time.Hour)
	for _, s := range domain.OrderStates {
		r.reader.History["o-1"] = append(r.reader.History["o-1"], domain.StateChange{State: s, At: now})
	}
	res, err := r.gw.Call(context.Background(), req(domain.GetOrder, map[string]any{"order_id": "o-1"}))
	if err != nil || res.RowCount != 3 || res.Cut == nil || res.Cut.By != "rows" {
		t.Fatalf("answer = %+v, err %v; want 3 rows and a cut", res, err)
	}
}

func TestTimeLimitCutsAndSaysSo(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog().Capped(0, 20*time.Millisecond))
	r.addOrder("o-1", "accepted", time.Hour)
	r.reader.Block = true
	start := time.Now()
	res, err := r.gw.Call(context.Background(), req(domain.GetOrder, map[string]any{"order_id": "o-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Cut == nil || res.Cut.By != "time" || res.RowCount != 0 {
		t.Fatalf("answer = %+v; want a cut by time and no rows", res)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the call took %s: the limit did not stop it", took)
	}
	if e := r.audit.Entries(); e[0].Outcome != domain.OutcomeCut {
		t.Errorf("audit = %+v", e[0])
	}
}

func TestACallThatCannotBeRecordedIsNotAnswered(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	r.addOrder("o-1", "accepted", time.Hour)
	r.audit.Fail = true
	res, err := r.gw.Call(context.Background(), req(domain.GetOrder, map[string]any{"order_id": "o-1"}))
	if !errors.Is(err, domain.ErrAudit) || len(res.Rows) != 0 {
		t.Fatalf("res %+v, err %v; want ErrAudit and no data", res, err)
	}
	if r.metrics.Failures() != 1 {
		t.Errorf("audit failures counted = %d", r.metrics.Failures())
	}
}

func TestTheDataSourceFailingIsReportedWithoutItsMessage(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	r.reader.Err = errors.New("dial tcp 10.0.0.5:3306: connection refused (user ops_reader)")
	_, err := r.gw.Call(context.Background(), req(domain.GetOrder, map[string]any{"order_id": "o-1"}))
	if !errors.Is(err, domain.ErrUnavailable) || strings.Contains(err.Error(), "10.0.0.5") {
		t.Errorf("err = %v", err)
	}
}

func TestDispatchHistory(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	r.reader.Dispatch["o-1"] = domain.DispatchOrder{ID: "o-1", City: "madrid", State: "assigned", CourierID: "courier-secret-9", AcceptedAt: now}
	r.reader.OffersOf["o-1"] = []domain.Offer{
		{ID: "of-1", CourierID: "courier-secret-8", Status: "rejected", CreatedAt: now, ExpiresAt: now},
		{ID: "of-2", CourierID: "courier-secret-9", Status: "accepted", CreatedAt: now, ExpiresAt: now},
	}
	res, err := r.gw.Call(context.Background(), req(domain.GetDispatchHistory, map[string]any{"order_id": "o-1"}))
	if err != nil || res.RowCount != 3 {
		t.Fatalf("res %+v, err %v", res, err)
	}
	if b, _ := json.Marshal(res); strings.Contains(string(b), "courier-secret") {
		t.Errorf("a courier reference in clear: %s", b)
	}
}

func TestACatalogAndItsImplementationsMustMatch(t *testing.T) {
	extra := append(domain.DefaultCatalog(), domain.Operation{Name: "run_sql", MaxRows: 1, TimeLimit: time.Second})
	m, _ := domain.NewMasker([]byte("a-key-of-at-least-16-bytes"))
	_, err := app.New(extra, &fake.Reader{}, &fake.Audit{}, m, &fake.Metrics{}, time.Now, slog.Default())
	if err == nil || !strings.Contains(err.Error(), "run_sql") {
		t.Errorf("err = %v; want the operation without implementation named", err)
	}
	_, err = app.New(domain.DefaultCatalog()[:2], &fake.Reader{}, &fake.Audit{}, m, &fake.Metrics{}, time.Now, slog.Default())
	if err == nil || !strings.Contains(err.Error(), domain.GetDispatchHistory) {
		t.Errorf("err = %v; want the missing operation named", err)
	}
}

func TestFreeTextInTheIdentityOrTheOperationNameIsNotRecorded(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	note := "call me on 555-0100"
	for _, req := range []domain.Request{
		{Caller: "agent:builder", Purpose: "issue:1 and " + note, Operation: domain.GetOrder},
		{Caller: note, Purpose: "issue:1", Operation: domain.GetOrder},
		{Caller: "agent:builder", Purpose: "issue:1", Operation: note},
	} {
		_, _ = r.gw.Call(context.Background(), req)
	}
	for _, e := range r.audit.Entries() {
		if s := fmt.Sprintf("%+v", e); strings.Contains(s, "555-0100") {
			t.Errorf("free text reached the audit entry: %s", s)
		}
	}
}

func TestOperationNameShapeInTheAuditLog(t *testing.T) {
	for name, want := range map[string]string{
		"run_sql":                 "run_sql",
		"run_sql2":                domain.Invalid,
		"joe_555":                 domain.Invalid,
		"call me":                 domain.Invalid,
		"Run_sql":                 domain.Invalid,
		strings.Repeat("a", 40):   strings.Repeat("a", 40),
		strings.Repeat("a", 41):   domain.Invalid,
		domain.GetOrder:           domain.GetOrder,
		domain.ListOrdersInState:  domain.ListOrdersInState,
		domain.GetDispatchHistory: domain.GetDispatchHistory,
	} {
		r := newRig(t, domain.DefaultCatalog())
		_, _ = r.gw.Call(context.Background(), req(name, nil))
		if got := r.audit.Entries()[0].Operation; got != want {
			t.Errorf("operation %q recorded as %q, want %q", name, got, want)
		}
	}
}

func TestArgumentValuesInTheAuditLogHaveTheShapeTheOperationAccepts(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	calls := []domain.Request{
		req(domain.GetOrder, map[string]any{"order_id": "o-1"}),
		req(domain.GetOrder, map[string]any{"order_id": "call me on 555-0100"}),
		req(domain.ListOrdersInState, map[string]any{"state": "accepted", "older_than": "10m", "limit": 5.0}),
		req(domain.ListOrdersInState, map[string]any{"state": "call 555-0100", "older_than": "soon"}),
		req(domain.GetOrder, map[string]any{"order_id": "o-1", "note 555": "x"}),
		req("run_sql", map[string]any{"q": "select 555-0100"}),
	}
	for _, c := range calls {
		_, _ = r.gw.Call(context.Background(), c)
	}
	want := []string{
		`{"order_id":"o-1"}`,
		`{"order_id":"(invalid)"}`,
		`{"limit":5,"older_than":"10m","state":"accepted"}`,
		`{"older_than":"(invalid)","state":"(invalid)"}`,
		`{"(invalid)":"(invalid)","order_id":"o-1"}`,
		`{"q":"(invalid)"}`,
	}
	for i, e := range r.audit.Entries() {
		if e.Arguments != want[i] {
			t.Errorf("call %d arguments = %s, want %s", i, e.Arguments, want[i])
		}
		if strings.Contains(e.Arguments, "555") {
			t.Errorf("free text reached the audit entry: %s", e.Arguments)
		}
	}
}

func TestAuditKeepsAtMostWhatItsColumnsHold(t *testing.T) {
	r := newRig(t, domain.DefaultCatalog())
	long := strings.Repeat("é", 5000)
	_, _ = r.gw.Call(context.Background(), domain.Request{Caller: long, Purpose: long, Operation: long, Arguments: map[string]any{"x": long}})
	e := r.audit.Entries()[0]
	if len(e.Arguments) > 1100 || len(e.Caller) > 200 || len(e.Purpose) > 200 || len(e.Operation) > 200 {
		t.Errorf("entry not bounded: %d %d %d %d", len(e.Arguments), len(e.Caller), len(e.Purpose), len(e.Operation))
	}
}
