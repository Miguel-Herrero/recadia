// Package httpapi is the HTTP adapter: the public API and the health endpoints.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

// Orders is the use cases the API exposes.
type Orders interface {
	PlaceOrder(ctx context.Context, idempotencyKey string, in domain.NewOrderInput) (order domain.Order, created bool, err error)
	GetOrder(ctx context.Context, id domain.OrderID) (domain.Order, error)
	Transition(ctx context.Context, id domain.OrderID, to domain.State, reason string) (domain.Order, error)
}

// Check reports whether one dependency is usable.
type Check struct {
	Name string
	Fn   func(context.Context) error
}

// Health serves liveness and readiness. Liveness only says the process
// answers; readiness checks dependencies and turns false while draining.
type Health struct {
	checks   []Check
	draining atomic.Bool
	timeout  time.Duration
}

// NewHealth returns a Health with the given readiness checks.
func NewHealth(timeout time.Duration, checks ...Check) *Health {
	return &Health{checks: checks, timeout: timeout}
}

// Drain makes readiness fail so load balancers stop sending traffic.
func (h *Health) Drain() { h.draining.Store(true) }

func (h *Health) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Health) ready(w http.ResponseWriter, r *http.Request) {
	if h.draining.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "draining"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	failed := map[string]string{}
	for _, c := range h.checks {
		if err := c.Fn(ctx); err != nil {
			failed[c.Name] = err.Error()
		}
	}
	if len(failed) > 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not ready", "failed": failed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// NewHandler returns the service's HTTP handler, instrumented with OpenTelemetry.
func NewHandler(orders Orders, health *Health, log *slog.Logger) http.Handler {
	a := api{orders: orders, log: log}
	mux := http.NewServeMux()
	// fault is the identity unless the image is built with -tags faultinject (ADR 0022). It wraps
	// placing and reading an order, not the transitions: city-sim does not retry a transition, so
	// failing them would make the canary evidence depend on luck (ADR 0022).
	mux.HandleFunc("POST /v1/orders", fault(a.create))
	mux.HandleFunc("GET /v1/orders/{id}", fault(a.get))
	mux.HandleFunc("POST /v1/orders/{id}/transitions", a.transition)
	mux.HandleFunc("GET /healthz", health.live)
	mux.HandleFunc("GET /readyz", health.ready)
	return otelhttp.NewHandler(accessLog(mux, log), "http",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + r.Pattern }),
		otelhttp.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/healthz" && r.URL.Path != "/readyz" }),
	)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// accessLog logs every API request, inside the span so the line carries trace_id.
func accessLog(next *http.ServeMux, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		_, pattern := next.Handler(r)
		log.InfoContext(r.Context(), "request", "method", r.Method, "route", pattern,
			"status", rec.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

// NewServer returns an http.Server with every timeout set.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
}

type api struct {
	orders Orders
	log    *slog.Logger
}

type orderJSON struct {
	ID                string             `json:"id"`
	ShopID            string             `json:"shop_id"`
	CustomerID        string             `json:"customer_id"`
	Pickup            domain.Coordinates `json:"pickup"`
	Dropoff           domain.Coordinates `json:"dropoff"`
	City              string             `json:"city"`
	State             domain.State       `json:"state"`
	CancelReason      string             `json:"cancel_reason,omitempty"`
	CancelledWithCost bool               `json:"cancelled_with_cost,omitempty"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
}

func toJSON(o domain.Order) orderJSON {
	return orderJSON{
		ID: string(o.ID), ShopID: o.ShopID, CustomerID: o.CustomerID, Pickup: o.Pickup, Dropoff: o.Dropoff,
		City: o.City, State: o.State, CancelReason: o.CancelReason, CancelledWithCost: o.CancelledWithCost,
		CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt,
	}
}

// decode reads a JSON body of at most 64 KiB and rejects unknown fields.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid JSON body"))
		return false
	}
	return true
}

func (a api) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ShopID     string             `json:"shop_id"`
		CustomerID string             `json:"customer_id"`
		Pickup     domain.Coordinates `json:"pickup"`
		Dropoff    domain.Coordinates `json:"dropoff"`
		City       string             `json:"city"`
	}
	if !decode(w, r, &in) {
		return
	}
	o, created, err := a.orders.PlaceOrder(r.Context(), r.Header.Get("Idempotency-Key"), domain.NewOrderInput{
		ShopID: in.ShopID, CustomerID: in.CustomerID, Pickup: in.Pickup, Dropoff: in.Dropoff, City: in.City,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/orders/"+string(o.ID))
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	writeJSON(w, status, toJSON(o))
}

func (a api) get(w http.ResponseWriter, r *http.Request) {
	o, err := a.orders.GetOrder(r.Context(), domain.OrderID(r.PathValue("id")))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(o))
}

func (a api) transition(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To     domain.State `json:"to"`
		Reason string       `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	o, err := a.orders.Transition(r.Context(), domain.OrderID(r.PathValue("id")), in.To, in.Reason)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(o))
}

func (a api) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidTransition):
		writeJSON(w, http.StatusConflict, errorBody(err.Error()))
	case errors.Is(err, domain.ErrIdempotencyConflict):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody(err.Error()))
	case errors.Is(err, domain.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, errorBody(err.Error()))
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
	default:
		a.log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.Pattern, "error", err)
		writeJSON(w, http.StatusInternalServerError, errorBody("internal error"))
	}
}

func errorBody(msg string) map[string]string { return map[string]string{"error": msg} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
