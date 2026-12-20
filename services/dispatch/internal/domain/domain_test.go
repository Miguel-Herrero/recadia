package domain_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

func TestParseOrderEvent(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	good := domain.Event{ID: "e1", Type: domain.OrderAcceptedType, OccurredAt: at,
		Payload: []byte(`{"order_id":"o1","shop_id":"s","city":"madrid","pickup":{"lat":40.4,"lng":-3.7},"dropoff":{"lat":1,"lng":2},"state":"accepted"}`)}
	o, err := domain.ParseOrderEvent(good)
	if err != nil {
		t.Fatal(err)
	}
	if o.ID != "o1" || o.City != "madrid" || o.Pickup.Lat != 40.4 || !o.AcceptedAt.Equal(at) || o.State != domain.Waiting {
		t.Errorf("order = %+v", o)
	}

	for name, payload := range map[string]string{
		"not json":       `nope`,
		"no order":       `{"city":"madrid","pickup":{"lat":1,"lng":1}}`,
		"no city":        `{"order_id":"o1","pickup":{"lat":1,"lng":1}}`,
		"no pickup":      `{"order_id":"o1","city":"madrid"}`,
		"latitude 91":    `{"order_id":"o1","city":"madrid","pickup":{"lat":91,"lng":1}}`,
		"longitude -181": `{"order_id":"o1","city":"madrid","pickup":{"lat":1,"lng":-181}}`,
	} {
		_, err := domain.ParseOrderEvent(domain.Event{ID: "e", Payload: []byte(payload)})
		if !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestEventsCarryTheOrderAndCourier(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	order := domain.Order{ID: "o1", City: "madrid", Pickup: domain.Point{Lat: 40, Lng: -3}}
	offer := domain.Offer{ID: "of1", OrderID: "o1", CourierID: "c1", CreatedAt: now, ExpiresAt: now.Add(20 * time.Second)}

	for _, tt := range []struct {
		name string
		make func() (domain.Event, error)
		typ  string
	}{
		{"offer", func() (domain.Event, error) { return domain.NewOfferEvent("e1", order, offer) }, domain.OfferCreatedType},
		{"assigned", func() (domain.Event, error) { return domain.NewAssignedEvent("e2", order, offer, now) }, domain.OrderAssignedType},
	} {
		e, err := tt.make()
		if err != nil {
			t.Fatal(err)
		}
		var p domain.OfferPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatal(err)
		}
		if e.Type != tt.typ || e.AggregateID != "o1" || p.OrderID != "o1" || p.CourierID != "c1" || p.OfferID != "of1" || p.City != "madrid" {
			t.Errorf("%s event = %+v payload %+v", tt.name, e, p)
		}
	}
	if _, err := domain.NewOfferEvent("", order, offer); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an event without an id: %v, want ErrInvalid", err)
	}
}
