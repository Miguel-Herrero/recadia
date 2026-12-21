// Package httpsvc calls the HTTP APIs of orders, courier-location and dispatch the way their real
// clients do: a customer's app, a shop's tablet and a courier's phone.
//
// Every call has a timeout. A call that failed in a way another try could fix (the network, a 5xx,
// a 429) is tried again, at most twice, after a pause that grows and is jittered, but only where a
// second try is harmless: placing an order carries an idempotency key, and positions and answers
// are no-ops when repeated. A state change is never repeated: if the first try got through, the
// second would be refused and look like a failure that never happened.
package httpsvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

// Timeout bounds each call.
const Timeout = 10 * time.Second

const maxTries = 3

// client is the shared plumbing of the three services.
type client struct {
	base string
	http *http.Client
}

func newClient(base string) client {
	return client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: Timeout}}
}

type response struct {
	status int
	body   []byte
}

// transient marks an error another try could fix.
type transient struct{ error }

func (t transient) Unwrap() error { return t.error }

// post sends a JSON body. retry says a second try is harmless.
func (c client) post(ctx context.Context, path string, headers map[string]string, body any, retry bool) (response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return response{}, err
	}
	tries := 1
	if retry {
		tries = maxTries
	}
	var lastErr error
	for i := range tries {
		if i > 0 {
			pause := time.Duration(1<<i) * 200 * time.Millisecond
			pause += rand.N(pause) //nolint:gosec // jitter, not security
			select {
			case <-ctx.Done():
				return response{}, ctx.Err()
			case <-time.After(pause):
			}
		}
		r, err := c.once(ctx, path, headers, b)
		if err == nil {
			return r, nil
		}
		lastErr = err
		var t transient
		if !errors.As(err, &t) {
			break
		}
	}
	return response{}, lastErr
}

func (c client) once(ctx context.Context, path string, headers map[string]string, body []byte) (response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return response{}, ctx.Err()
		}
		return response{}, transient{err}
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return response{}, transient{err}
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return response{resp.StatusCode, b}, transient{fmt.Errorf("%s: %d %s", path, resp.StatusCode, snippet(b))}
	}
	return response{resp.StatusCode, b}, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func unexpected(what string, r response) error {
	return fmt.Errorf("%s: %d %s", what, r.status, snippet(r.body))
}

type coords struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Orders is the orders service.
type Orders struct {
	client
	city string
}

// NewOrders returns a client of the orders service for orders in a city.
func NewOrders(base, city string) *Orders { return &Orders{client: newClient(base), city: city} }

// Place places an order.
func (o *Orders) Place(ctx context.Context, p domain.PlannedOrder, key string) (string, error) {
	r, err := o.post(ctx, "/v1/orders", map[string]string{"Idempotency-Key": key}, map[string]any{
		"shop_id": p.ShopID, "customer_id": p.CustomerID, "city": o.city,
		"pickup": coords(p.Pickup), "dropoff": coords(p.Dropoff),
	}, true)
	if err != nil {
		return "", fmt.Errorf("place order %s: %w", p.Ref, err)
	}
	// 200 is the same key seen again: the order exists, which is what a retry wants.
	if r.status != http.StatusCreated && r.status != http.StatusOK {
		return "", unexpected("place order "+p.Ref, r)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(r.body, &out); err != nil || out.ID == "" {
		return "", fmt.Errorf("place order %s: unexpected body %s", p.Ref, snippet(r.body))
	}
	return out.ID, nil
}

// Transition moves an order to a state.
func (o *Orders) Transition(ctx context.Context, id, to string) error {
	r, err := o.post(ctx, "/v1/orders/"+id+"/transitions", nil, map[string]string{"to": to, "reason": "city-sim"}, false)
	if err != nil {
		return fmt.Errorf("order %s to %s: %w", id, to, err)
	}
	if r.status != http.StatusOK {
		return unexpected("order "+id+" to "+to, r)
	}
	return nil
}

// Fleet is the courier-location service.
type Fleet struct{ client }

// NewFleet returns a client of courier-location.
func NewFleet(base string) *Fleet { return &Fleet{newClient(base)} }

// Report sends a batch of positions.
func (f *Fleet) Report(ctx context.Context, ps []ports.Position) error {
	type pos struct {
		CourierID  string  `json:"courier_id"`
		Lat        float64 `json:"lat"`
		Lng        float64 `json:"lng"`
		RecordedAt string  `json:"recorded_at"`
	}
	out := make([]pos, len(ps))
	for i, p := range ps {
		out[i] = pos{p.CourierID, p.At.Lat, p.At.Lng, p.RecordedAt.UTC().Format("2006-01-02T15:04:05.000Z")}
	}
	r, err := f.post(ctx, "/v1/positions", nil, map[string]any{"positions": out}, true)
	if err != nil {
		return fmt.Errorf("report positions: %w", err)
	}
	if r.status != http.StatusOK {
		return unexpected("report positions", r)
	}
	return nil
}

// Dispatch is the dispatch service.
type Dispatch struct{ client }

// NewDispatch returns a client of dispatch.
func NewDispatch(base string) *Dispatch { return &Dispatch{newClient(base)} }

// Respond answers an offer. A 409 is not a failure: the offer had expired, or another courier had the order.
func (d *Dispatch) Respond(ctx context.Context, offerID, courierID string, accept bool) (ports.Outcome, error) {
	answer := "reject"
	if accept {
		answer = "accept"
	}
	r, err := d.post(ctx, "/v1/offers/"+offerID+"/response", nil, map[string]string{"courier_id": courierID, "response": answer}, true)
	if err != nil {
		return ports.Gone, fmt.Errorf("answer offer %s: %w", offerID, err)
	}
	switch r.status {
	case http.StatusOK:
		return ports.Taken, nil
	case http.StatusConflict:
		return ports.Gone, nil
	default:
		return ports.Gone, unexpected("answer offer "+offerID, r)
	}
}
