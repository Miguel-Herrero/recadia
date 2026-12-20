// Package httpapi is the HTTP adapter: the public API and the health endpoints.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/app"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

// Positions is the use cases the API exposes.
type Positions interface {
	Record(ctx context.Context, in []app.PositionInput) (app.RecordResult, error)
	Nearby(ctx context.Context, q domain.Query) ([]domain.Nearby, error)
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
func NewHandler(positions Positions, health *Health, log *slog.Logger) http.Handler {
	a := api{positions: positions, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/positions", a.record)
	// POST, not GET: coordinates in a URL end up in proxy logs and traces.
	mux.HandleFunc("POST /v1/couriers/nearby", a.nearby)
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

// maxBody bounds a request: a full batch is about 60 KB.
const maxBody = 256 << 10

type api struct {
	positions Positions
	log       *slog.Logger
}

type positionJSON struct {
	CourierID  string    `json:"courier_id"`
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	RecordedAt time.Time `json:"recorded_at"`
}

// positionIn is a position as received. The coordinates are pointers so that a
// missing one is an error, not a courier at 0,0.
type positionIn struct {
	CourierID  string    `json:"courier_id"`
	Lat        *float64  `json:"lat"`
	Lng        *float64  `json:"lng"`
	RecordedAt time.Time `json:"recorded_at"`
}

// record takes a batch of positions: {"positions":[{courier_id, lat, lng, recorded_at}]}.
// Positions are stored before the response, so a 200 means they can be queried.
// Sending a batch again is harmless.
func (a api) record(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Positions []positionIn `json:"positions"`
	}
	if !decode(w, r, &in) {
		return
	}
	batch := make([]app.PositionInput, len(in.Positions))
	for i, p := range in.Positions {
		if p.Lat == nil || p.Lng == nil {
			writeJSON(w, http.StatusBadRequest, errorBody(fmt.Sprintf("position %d: lat and lng are required", i)))
			return
		}
		batch[i] = app.PositionInput{CourierID: domain.CourierID(p.CourierID), Point: domain.Point{Lat: *p.Lat, Lng: *p.Lng}, RecordedAt: p.RecordedAt}
	}
	res, err := a.positions.Record(r.Context(), batch)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"accepted": res.Accepted, "stale": res.Stale})
}

type nearbyJSON struct {
	positionJSON
	DistanceM float64 `json:"distance_m"`
}

const defaultNearbyLimit, maxNearbyLimit = 20, 100

// nearby takes {"lat", "lng", "radius_m", "limit"} and returns the couriers
// whose last position is under 30 seconds old, nearest first.
func (a api) nearby(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Lat     *float64 `json:"lat"`
		Lng     *float64 `json:"lng"`
		RadiusM float64  `json:"radius_m"`
		Limit   int      `json:"limit"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Lat == nil || in.Lng == nil {
		writeJSON(w, http.StatusBadRequest, errorBody("lat and lng are required"))
		return
	}
	if in.Limit == 0 {
		in.Limit = defaultNearbyLimit
	}
	if in.Limit < 0 || in.Limit > maxNearbyLimit {
		writeJSON(w, http.StatusBadRequest, errorBody("limit must be between 1 and 100"))
		return
	}
	found, err := a.positions.Nearby(r.Context(), domain.Query{Center: domain.Point{Lat: *in.Lat, Lng: *in.Lng}, RadiusMeters: in.RadiusM, Limit: in.Limit})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := make([]nearbyJSON, len(found))
	for i, c := range found {
		out[i] = nearbyJSON{
			positionJSON: positionJSON{CourierID: string(c.CourierID), Lat: c.Point.Lat, Lng: c.Point.Lng, RecordedAt: c.RecordedAt},
			DistanceM:    c.DistanceMeters,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"couriers": out})
}

// decode reads a JSON body, rejecting unknown fields, and answers 400 itself
// on failure. The error text never repeats the body.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid JSON body"))
		return false
	}
	return true
}

func (a api) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, errorBody(err.Error()))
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
