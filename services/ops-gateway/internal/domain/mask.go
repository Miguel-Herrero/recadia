package domain

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"time"
)

// MinMaskKey is the shortest key the masker accepts, in bytes.
const MinMaskKey = 16

// Order is an order as the orders service stores it. It holds personal data and never leaves the
// service: only what Masker makes of it does.
type Order struct {
	ID              string
	ShopID          string
	CustomerID      string
	City            string
	Pickup, Dropoff Coordinates
	State           string
	// CancelReasonLength is the length of the reason given for a cancellation. The text itself is
	// never read from the database: the gateway only ever learns that there was some.
	CancelReasonLength int
	CancelledWithCost  bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Coordinates are a point on the map.
type Coordinates struct{ Lat, Lng float64 }

// StateChange is an order reaching a state.
type StateChange struct {
	State string
	At    time.Time
}

// DispatchOrder is what dispatch keeps of an order it works on.
type DispatchOrder struct {
	ID                string
	City              string
	State             string
	CourierID         string
	AcceptedAt        time.Time
	FirstOfferAt      *time.Time
	FirstOfferOutcome string
}

// Offer is an order offered to a courier.
type Offer struct {
	ID        string
	CourierID string
	Status    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Masker turns what the services store into what an agent may see. It is the only place that
// decides that, and every answer goes through it.
//
//   - References (customer, courier) become a pseudonym: the same reference always gives the same
//     one, so an agent can tell "the same customer twice" without learning who, and the key is not
//     known to it, so it cannot reverse them or build the table.
//   - Locations are rounded to two decimals, about a kilometre: the area stays useful.
//   - Free text is not shown at all, only that there was some and how long it was.
type Masker struct{ key []byte }

// NewMasker returns a Masker keyed with key.
func NewMasker(key []byte) (Masker, error) {
	if len(key) < MinMaskKey {
		return Masker{}, fmt.Errorf("the masking key must be at least %d bytes", MinMaskKey)
	}
	return Masker{key: append([]byte(nil), key...)}, nil
}

func (m Masker) pseudonym(prefix, value string) string {
	if value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, m.key)
	mac.Write([]byte(prefix + ":" + value))
	return prefix + "_" + hex.EncodeToString(mac.Sum(nil))[:12]
}

// Customer masks a customer reference.
func (m Masker) Customer(id string) string { return m.pseudonym("cust", id) }

// Courier masks a courier reference.
func (m Masker) Courier(id string) string { return m.pseudonym("courier", id) }

// Area coarsens a point to two decimals of a degree.
func (Masker) Area(c Coordinates) Row {
	return Row{"lat": round2(c.Lat), "lng": round2(c.Lng), "precision": "about 1 km"}
}

// FreeText says that there was free text of n characters, and nothing else about it.
func (Masker) FreeText(n int) string {
	return fmt.Sprintf("[free text hidden: %d characters]", n)
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// OrderRow is an order, masked.
func (m Masker) OrderRow(o Order) Row {
	r := Row{
		"kind": "order", "order_id": o.ID, "shop_id": o.ShopID, "city": o.City, "state": o.State,
		"customer":     m.Customer(o.CustomerID),
		"pickup_area":  m.Area(o.Pickup),
		"dropoff_area": m.Area(o.Dropoff),
		"created_at":   ts(o.CreatedAt),
		"state_since":  ts(o.UpdatedAt),
	}
	if o.State == "cancelled" {
		r["cancelled_with_cost"] = o.CancelledWithCost
		if o.CancelReasonLength > 0 {
			r["cancel_reason"] = m.FreeText(o.CancelReasonLength)
		}
	}
	return r
}

// StateChangeRow is one step of an order's history.
func (Masker) StateChangeRow(s StateChange) Row {
	return Row{"kind": "state_change", "state": s.State, "at": ts(s.At)}
}

// StuckRow is an order in a list of orders that have waited in a state.
func (m Masker) StuckRow(o Order, now time.Time) Row {
	return Row{
		"kind": "order", "order_id": o.ID, "shop_id": o.ShopID, "city": o.City, "state": o.State,
		"customer":     m.Customer(o.CustomerID),
		"dropoff_area": m.Area(o.Dropoff),
		"state_since":  ts(o.UpdatedAt),
		"waiting_for":  now.Sub(o.UpdatedAt).Round(time.Second).String(),
	}
}

// DispatchRow is what dispatch keeps of an order.
func (m Masker) DispatchRow(d DispatchOrder) Row {
	r := Row{
		"kind": "dispatch", "order_id": d.ID, "city": d.City, "state": d.State,
		"accepted_at": ts(d.AcceptedAt),
	}
	if d.CourierID != "" {
		r["assigned_courier"] = m.Courier(d.CourierID)
	}
	if d.FirstOfferAt != nil {
		r["first_offer_at"] = ts(*d.FirstOfferAt)
	}
	if d.FirstOfferOutcome != "" {
		r["first_offer_outcome"] = d.FirstOfferOutcome
	}
	return r
}

// OfferRow is one offer to a courier.
func (m Masker) OfferRow(o Offer) Row {
	return Row{
		"kind": "offer", "offer_id": o.ID, "courier": m.Courier(o.CourierID), "status": o.Status,
		"offered_at": ts(o.CreatedAt), "expires_at": ts(o.ExpiresAt),
	}
}
