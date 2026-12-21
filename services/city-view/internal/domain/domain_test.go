package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
)

func read(typ, payload string) (domain.Input, error) {
	return domain.Read(domain.Fact{ID: "e", Type: typ, OccurredAt: time.Now(), Payload: []byte(payload)})
}

func TestReadUnderstandsTheThreeKindsOfEvent(t *testing.T) {
	p, err := read(domain.PositionRecordedType, `{"courier_id":"c1","lat":40.4,"lng":-3.7,"recorded_at":"2026-12-21T20:00:00Z"}`)
	if err != nil || p.Position == nil || p.Position.CourierID != "c1" || p.Position.Point.Lat != 40.4 {
		t.Errorf("position: %+v, %v", p, err)
	}
	o, err := read("orders.order.picked_up.v1", `{"order_id":"o1","shop_id":"s","customer_id":"x","pickup":{"lat":40.4,"lng":-3.7},"dropoff":{"lat":40.5,"lng":-3.6}}`)
	if err != nil || o.Order == nil || o.Order.State != domain.StatePickedUp || o.Order.Dropoff.Lat != 40.5 {
		t.Errorf("order: %+v, %v", o, err)
	}
	a, err := read(domain.OrderAssignedType, `{"order_id":"o1","courier_id":"c1","offer_id":"f","city":"madrid"}`)
	if err != nil || a.Assigned == nil || a.Assigned.CourierID != "c1" {
		t.Errorf("assignment: %+v, %v", a, err)
	}
}

func TestACancelledOrderNeedsNoDropoff(t *testing.T) {
	if _, err := read("orders.order.cancelled.v1", `{"order_id":"o1","pickup":{"lat":40.4,"lng":-3.7}}`); err != nil {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := read("orders.order.placed.v1", `{"order_id":"o1","pickup":{"lat":40.4,"lng":-3.7}}`); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("placed without a dropoff: %v", err)
	}
}

func TestReadRefusesWhatCannotBeDrawn(t *testing.T) {
	cases := map[string]string{
		domain.PositionRecordedType: `{"courier_id":"","lat":40,"lng":-3,"recorded_at":"2026-12-21T20:00:00Z"}`,
		"orders.order.placed.v1":    `{"order_id":"o","pickup":{"lat":95,"lng":0},"dropoff":{"lat":1,"lng":1}}`,
		domain.OrderAssignedType:    `[]`,
	}
	for typ, body := range cases {
		if _, err := read(typ, body); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s %s: %v", typ, body, err)
		}
	}
}

func TestReadIgnoresWhatTheViewDoesNotDraw(t *testing.T) {
	for _, typ := range []string{"dispatch.offer.created.v1", "orders.order.teleported.v1", "orders.order.placed.v2", ""} {
		if _, err := read(typ, `{}`); !errors.Is(err, domain.ErrIgnored) {
			t.Errorf("%q: %v", typ, err)
		}
	}
}

func TestOrderStatesOnlyMoveForward(t *testing.T) {
	if !domain.Advances(domain.StatePlaced, domain.StateAccepted) || !domain.Advances(domain.StatePickedUp, domain.StateDelivered) {
		t.Error("forward moves refused")
	}
	if domain.Advances(domain.StatePickedUp, domain.StateAccepted) || domain.Advances(domain.StateAccepted, domain.StateAccepted) {
		t.Error("backward or repeated move accepted")
	}
	if !domain.ShowsDropoff(domain.StatePickedUp) || domain.ShowsDropoff(domain.StateAccepted) {
		t.Error("the dropoff shows too early or too late")
	}
}
