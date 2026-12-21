package domain_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

func TestParseAcceptsOnlyTheShapesOfTheOperation(t *testing.T) {
	list, _ := domain.DefaultCatalog().Find(domain.ListOrdersInState)
	get, _ := domain.DefaultCatalog().Find(domain.GetOrder)

	a, err := list.Parse(map[string]any{"state": "accepted", "older_than": "15m", "city": "madrid", "limit": float64(10)})
	if err != nil || a.State != "accepted" || a.OlderThan != 15*time.Minute || a.City != "madrid" || a.Limit != 10 {
		t.Fatalf("valid arguments: %+v, %v", a, err)
	}

	bad := []struct {
		name string
		op   domain.Operation
		args map[string]any
	}{
		{"missing required", get, map[string]any{}},
		{"unknown argument: there is no free query", get, map[string]any{"order_id": "o-1", "sql": "select 1"}},
		{"order id with a quote", get, map[string]any{"order_id": "o-1' OR '1'='1"}},
		{"order id too long", get, map[string]any{"order_id": strings.Repeat("a", 65)}},
		{"order id not a string", get, map[string]any{"order_id": 7}},
		{"state not a state", list, map[string]any{"state": "lost", "older_than": "1m"}},
		{"duration not a duration", list, map[string]any{"state": "placed", "older_than": "yesterday"}},
		{"duration too short", list, map[string]any{"state": "placed", "older_than": "0s"}},
		{"duration too long", list, map[string]any{"state": "placed", "older_than": "9999h"}},
		{"city with spaces", list, map[string]any{"state": "placed", "older_than": "1m", "city": "new york"}},
		{"limit above the operation's maximum", list, map[string]any{"state": "placed", "older_than": "1m", "limit": float64(101)}},
		{"limit fractional", list, map[string]any{"state": "placed", "older_than": "1m", "limit": 1.5}},
		{"limit zero", list, map[string]any{"state": "placed", "older_than": "1m", "limit": float64(0)}},
	}
	for _, c := range bad {
		if _, err := c.op.Parse(c.args); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", c.name, err)
		}
	}
}

// The refusal of an unknown argument is written to the audit log as its detail, so it must not
// repeat what the caller typed as the argument's name.
func TestParseDoesNotEchoAnUnknownArgumentName(t *testing.T) {
	get, _ := domain.DefaultCatalog().Find(domain.GetOrder)
	_, err := get.Parse(map[string]any{"order_id": "o-1", "note 555-0100": "x"})
	if !errors.Is(err, domain.ErrInvalid) || strings.Contains(err.Error(), "555-0100") {
		t.Fatalf("got %v, want ErrInvalid without the argument name", err)
	}
}

func TestIdentityNeedsACallerAndAnIssueOrAlert(t *testing.T) {
	ok := []domain.Request{
		{Caller: "agent:builder", Purpose: "issue:85"},
		{Caller: "maria.lopez", Purpose: "alert:ServiceDown"},
	}
	for _, r := range ok {
		if err := r.CheckIdentity(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := []domain.Request{
		{Purpose: "issue:85"},
		{Caller: "agent:builder"},
		{Caller: "Agent Builder", Purpose: "issue:85"},
		{Caller: "agent:builder", Purpose: "because I want to"},
		{Caller: "agent:builder", Purpose: "issue:85 and call me on 555-0100"},
		{Caller: "agent:builder", Purpose: "issue:"},
	}
	for _, r := range bad {
		if err := r.CheckIdentity(); !errors.Is(err, domain.ErrRefused) {
			t.Errorf("%+v: got %v, want ErrRefused", r, err)
		}
	}
}

func TestCappedOnlyTightens(t *testing.T) {
	c := domain.DefaultCatalog()
	capped := c.Capped(2, time.Millisecond)
	for i, op := range capped {
		if op.MaxRows != 2 || op.TimeLimit != time.Millisecond {
			t.Errorf("%s: %d rows, %s", op.Name, op.MaxRows, op.TimeLimit)
		}
		if c[i].MaxRows == 2 {
			t.Error("the original catalog was changed")
		}
	}
	loosened := c.Capped(100000, time.Hour)
	for i, op := range loosened {
		if op.MaxRows != c[i].MaxRows || op.TimeLimit != c[i].TimeLimit {
			t.Errorf("%s: a cap above the limit loosened it", op.Name)
		}
	}
}

func TestMaskingHidesPersonalDataAndKeepsTheAreaUseful(t *testing.T) {
	m, err := domain.NewMasker([]byte("a-key-of-at-least-16-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	o := domain.Order{
		ID: "o-1", ShopID: "shop-1", CustomerID: "customer-secret-77", City: "madrid",
		Pickup: domain.Coordinates{Lat: 40.41681, Lng: -3.70379}, Dropoff: domain.Coordinates{Lat: 40.43217, Lng: -3.68123},
		State: "cancelled", CancelReasonLength: 31, CancelledWithCost: true, CreatedAt: now, UpdatedAt: now,
	}
	courier := domain.Offer{ID: "of-1", CourierID: "courier-secret-9", Status: "open", CreatedAt: now, ExpiresAt: now}
	rows := []domain.Row{
		m.OrderRow(o), m.StuckRow(o, now.Add(time.Hour)),
		m.OfferRow(courier), m.DispatchRow(domain.DispatchOrder{ID: "o-1", CourierID: "courier-secret-9", AcceptedAt: now}),
	}
	b, _ := json.Marshal(rows)
	for _, clear := range []string{"customer-secret-77", "courier-secret-9", "40.43217", "-3.68123", "40.41681"} {
		if strings.Contains(string(b), clear) {
			t.Errorf("%q reached an answer: %s", clear, b)
		}
	}
	area := m.OrderRow(o)["dropoff_area"].(domain.Row)
	if area["lat"] != 40.43 || area["lng"] != -3.68 {
		t.Errorf("the area was not coarsened to two decimals: %v", area)
	}
	again, _ := domain.NewMasker([]byte("a-key-of-at-least-16-bytes"))
	if m.Customer("customer-secret-77") != again.Customer("customer-secret-77") || m.Customer("a") == m.Customer("b") {
		t.Error("a pseudonym must be stable and tell two customers apart")
	}
	other, _ := domain.NewMasker([]byte("another-key-of-16-bytes"))
	if other.Customer("a") == m.Customer("a") {
		t.Error("a pseudonym must depend on the key")
	}
	if got := m.OrderRow(o)["cancel_reason"]; got != "[free text hidden: 31 characters]" {
		t.Errorf("cancel reason = %v", got)
	}
}

func TestShortKeyIsRefused(t *testing.T) {
	if _, err := domain.NewMasker([]byte("short")); err == nil {
		t.Fatal("a short masking key was accepted")
	}
}
