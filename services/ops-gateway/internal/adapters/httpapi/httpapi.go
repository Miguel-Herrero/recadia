// Package httpapi is the gateway's HTTP adapter. It serves the one catalog twice, as a plain HTTP
// API (/v1/operations) and as an MCP server (/mcp), and the health endpoints. Both turn a call into
// the same domain.Request and hand it to the same use case, so neither can offer more than the other.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

// maxBody bounds a request body: a call is a few short strings.
const maxBody = 32 << 10

// Gateway is the use case the API exposes.
type Gateway interface {
	Catalog() domain.Catalog
	Call(ctx context.Context, req domain.Request) (domain.Result, error)
}

// Check reports whether one dependency is usable.
type Check struct {
	Name string
	Fn   func(context.Context) error
}

// Health serves liveness and readiness. Liveness only says the process answers; readiness checks
// dependencies and turns false while draining.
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

type api struct {
	gw      Gateway
	log     *slog.Logger
	version string
}

// NewHandler returns the service's HTTP handler, instrumented with OpenTelemetry.
func NewHandler(gw Gateway, health *Health, version string, log *slog.Logger) http.Handler {
	a := api{gw: gw, log: log, version: version}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/operations", a.catalog)
	mux.Handle("POST /v1/operations/{name}", guard(http.HandlerFunc(a.call)))
	mux.Handle("POST /mcp", guard(http.HandlerFunc(a.mcp)))
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) {
		// No server-initiated stream and no sessions: the server only answers.
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, errorBody(domain.ErrRefused, "use POST"))
	})
	mux.HandleFunc("GET /healthz", health.live)
	mux.HandleFunc("GET /readyz", health.ready)
	return otelhttp.NewHandler(accessLog(mux, log), "http",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + r.Pattern }),
		otelhttp.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/healthz" && r.URL.Path != "/readyz" }),
	)
}

// guard keeps a web page out. A browser sends an Origin header and cannot send JSON to another
// origin without a preflight that this server never approves, so refusing both closes the door to
// a page that tries to reach a gateway on the loopback of someone's machine.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			writeJSON(w, http.StatusForbidden, errorBody(domain.ErrRefused, "requests from a web page are not accepted"))
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, errorBody(domain.ErrInvalid, "send application/json"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// accessLog logs every request, inside the span so the line carries trace_id. It logs the route and
// the status, never the body.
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
		MaxHeaderBytes:    1 << 16,
	}
}

type paramJSON struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

type operationJSON struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Parameters  []paramJSON `json:"parameters"`
	MaxRows     int         `json:"max_rows"`
	TimeLimit   string      `json:"time_limit"`
}

func (a api) catalog(w http.ResponseWriter, _ *http.Request) {
	ops := []operationJSON{}
	for _, op := range a.gw.Catalog() {
		o := operationJSON{Name: op.Name, Description: op.Description, MaxRows: op.MaxRows, TimeLimit: op.TimeLimit.String(), Parameters: []paramJSON{}}
		for _, p := range op.Params {
			o.Parameters = append(o.Parameters, paramJSON{Name: p.Name, Type: jsonType(p.Kind), Description: p.Description, Required: p.Required})
		}
		ops = append(ops, o)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"operations": ops,
		"call":       "POST /v1/operations/{name} with {\"caller\": \"agent:<name>\", \"purpose\": \"issue:<number>\" or \"alert:<name>\", \"arguments\": {...}}",
	})
}

func jsonType(k domain.ParamKind) string {
	if k == domain.KindCount {
		return "integer"
	}
	return "string"
}

type callBody struct {
	Caller    string         `json:"caller"`
	Purpose   string         `json:"purpose"`
	Arguments map[string]any `json:"arguments"`
}

func (a api) call(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body callBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		// A call that cannot be read is still a call: it is written down, as refused.
		_, _ = a.gw.Call(r.Context(), domain.Request{Operation: name})
		writeJSON(w, http.StatusBadRequest, errorBody(domain.ErrInvalid, "the body must be JSON with caller, purpose and arguments"))
		return
	}
	res, err := a.gw.Call(r.Context(), domain.Request{Caller: body.Caller, Purpose: body.Purpose, Operation: name, Arguments: body.Arguments})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a api) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, domain.ErrRefused):
		status = http.StatusForbidden
	case errors.Is(err, domain.ErrUnknownOperation), errors.Is(err, domain.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, domain.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, domain.ErrUnavailable), errors.Is(err, domain.ErrAudit):
		status = http.StatusServiceUnavailable
	default:
		a.log.ErrorContext(r.Context(), "request failed", "route", r.Pattern, "error", err)
		err = errors.New("internal error")
	}
	writeJSON(w, status, errorBody(err, err.Error()))
}

func errorBody(err error, msg string) map[string]string {
	code := "internal"
	for _, c := range []struct {
		err  error
		code string
	}{
		{domain.ErrRefused, "refused"}, {domain.ErrUnknownOperation, "unknown_operation"}, {domain.ErrNotFound, "not_found"},
		{domain.ErrInvalid, "invalid_arguments"}, {domain.ErrUnavailable, "unavailable"}, {domain.ErrAudit, "audit_unavailable"},
	} {
		if errors.Is(err, c.err) {
			code = c.code
		}
	}
	return map[string]string{"error": msg, "code": code}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
