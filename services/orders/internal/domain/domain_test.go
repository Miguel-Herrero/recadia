package domain_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 123456789, time.UTC)

func validInput() domain.NewOrderInput {
	return domain.NewOrderInput{
		ShopID: "shop-1", CustomerID: "cust-1", City: "madrid",
		Pickup: domain.Coordinates{Lat: 40.41, Lng: -3.70}, Dropoff: domain.Coordinates{Lat: 40.43, Lng: -3.68},
	}
}

func orderIn(t *testing.T, s domain.State) domain.Order {
	t.Helper()
	o, err := domain.NewOrder("o1", validInput(), t0)
	if err != nil {
		t.Fatal(err)
	}
	o.State = s
	return o
}

// legal is the whole life of an order, written out independently of the code under test.
var legal = map[[2]domain.State]bool{
	{domain.Placed, domain.Accepted}:     true,
	{domain.Accepted, domain.Preparing}:  true,
	{domain.Preparing, domain.PickedUp}:  true,
	{domain.PickedUp, domain.Delivered}:  true,
	{domain.Placed, domain.Cancelled}:    true,
	{domain.Accepted, domain.Cancelled}:  true,
	{domain.Preparing, domain.Cancelled}: true,
	{domain.PickedUp, domain.Cancelled}:  true,
}

func TestEveryPairOfStates(t *testing.T) {
	for _, from := range domain.States {
		for _, to := range domain.States {
			t.Run(string(from)+"->"+string(to), func(t *testing.T) {
				o := orderIn(t, from)
				got, err := o.Transition(to, "customer asked", t0.Add(time.Minute))
				if legal[[2]domain.State{from, to}] {
					if err != nil {
						t.Fatalf("want allowed, got %v", err)
					}
					if got.State != to {
						t.Errorf("state = %s, want %s", got.State, to)
					}
					return
				}
				if !errors.Is(err, domain.ErrInvalidTransition) {
					t.Fatalf("err = %v, want ErrInvalidTransition", err)
				}
				if got != o {
					t.Errorf("a rejected transition changed the order: %+v", got)
				}
			})
		}
	}
}

func TestCancelAfterPickupNeedsReasonAndCostsMoney(t *testing.T) {
	late := orderIn(t, domain.PickedUp)
	if _, err := late.Transition(domain.Cancelled, "  ", t0); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid for a missing reason", err)
	}
	got, err := late.Transition(domain.Cancelled, "customer unreachable", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CancelledWithCost || got.CancelReason != "customer unreachable" {
		t.Errorf("late cancellation = %+v", got)
	}

	early, err := orderIn(t, domain.Preparing).Transition(domain.Cancelled, "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if early.CancelledWithCost {
		t.Error("cancelling before pickup must not cost")
	}
}

func TestNewOrderValidates(t *testing.T) {
	bad := map[string]func(*domain.NewOrderInput){
		"no shop":      func(i *domain.NewOrderInput) { i.ShopID = " " },
		"no customer":  func(i *domain.NewOrderInput) { i.CustomerID = "" },
		"no city":      func(i *domain.NewOrderInput) { i.City = "" },
		"long city":    func(i *domain.NewOrderInput) { i.City = strings.Repeat("x", 65) },
		"bad latitude": func(i *domain.NewOrderInput) { i.Pickup.Lat = 91 },
		"bad longitud": func(i *domain.NewOrderInput) { i.Dropoff.Lng = -181 },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			in := validInput()
			mutate(&in)
			if _, err := domain.NewOrder("o1", in, t0); !errors.Is(err, domain.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	o, err := domain.NewOrder("o1", validInput(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if o.State != domain.Placed || o.CreatedAt.Nanosecond()%1000 != 0 || o.CreatedAt.Location() != time.UTC {
		t.Errorf("new order = %+v", o)
	}
}

func TestEventTypeAndPayload(t *testing.T) {
	if got := domain.EventType(domain.PickedUp); got != "orders.order.picked_up.v1" {
		t.Errorf("type = %s", got)
	}
	o, err := orderIn(t, domain.PickedUp).Transition(domain.Cancelled, "lost", t0)
	if err != nil {
		t.Fatal(err)
	}
	e, err := domain.NewOrderEvent("e1", o)
	if err != nil {
		t.Fatal(err)
	}
	var p domain.OrderEventPayload
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if e.Type != "orders.order.cancelled.v1" || e.AggregateID != "o1" || p.State != domain.Cancelled || !p.WithCost || p.Reason != "lost" {
		t.Errorf("event = %+v payload = %+v", e, p)
	}
	if _, err := domain.NewOrderEvent("", o); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid for an empty event id", err)
	}
}
