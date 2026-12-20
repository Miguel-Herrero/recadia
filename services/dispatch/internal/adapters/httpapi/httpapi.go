// Package httpapi is the HTTP adapter: the courier's answer to an offer and the health endpoints.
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

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

// Offers is the use case the API exposes.
type Offers interface {
	Respond(ctx context.Context, id domain.OfferID, courier domain.CourierID, accept bool) (domain.Offer, error)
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
func NewHandler(offers Offers, health *Health, log *slog.Logger) http.Handler {
	a := api{offers: offers, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/offers/{id}/response", a.respond)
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

const maxBody = 4 << 10

type api struct {
	offers Offers
	log    *slog.Logger
}

type offerJSON struct {
	ID        string    `json:"id"`
	OrderID   string    `json:"order_id"`
	CourierID string    `json:"courier_id"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
}

// respond takes {"courier_id": "...", "response": "accept" | "reject"}.
// A courier that is not the one the offer was made to gets 404, the same as for
// an offer that does not exist; an offer that is no longer open gets 409.
// There is no courier authentication yet (E8): courier_id is a claim, so
// the service must stay on the internal network until then.
func (a api) respond(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CourierID string `json:"courier_id"`
		Response  string `json:"response"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid JSON body"))
		return
	}
	if in.CourierID == "" || (in.Response != "accept" && in.Response != "reject") {
		writeJSON(w, http.StatusBadRequest, errorBody(`courier_id and a response of "accept" or "reject" are required`))
		return
	}
	offer, err := a.offers.Respond(r.Context(), domain.OfferID(r.PathValue("id")), domain.CourierID(in.CourierID), in.Response == "accept")
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, offerJSON{
			ID: string(offer.ID), OrderID: string(offer.OrderID), CourierID: string(offer.CourierID),
			Status: string(offer.Status), ExpiresAt: offer.ExpiresAt,
		})
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorBody("offer not found"))
	case errors.Is(err, domain.ErrOfferClosed):
		writeJSON(w, http.StatusConflict, errorBody("the offer is no longer open"))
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
