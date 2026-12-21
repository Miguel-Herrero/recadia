// Package httpapi is the HTTP adapter: the page, the Server-Sent Events stream behind it, and the
// health endpoints. It is the only way data reaches a browser.
package httpapi

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/ports"
)

//go:embed web
var webFiles embed.FS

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

// Map is how the page draws the map. The tile provider's usage policy is the operator's to keep
// when changing it: see docs/adr/0017-city-view-service.md.
type Map struct {
	// TileURL is a raster tile template ({z}/{x}/{y}).
	TileURL string `json:"tile_url"`
	// Attribution is shown on the map, as the provider's policy asks.
	Attribution string `json:"attribution"`
	// MaxZoom is the deepest level the page asks tiles for.
	MaxZoom int `json:"max_zoom"`
	// Center and Zoom are where the map starts, until the city has something to show.
	Center [2]float64 `json:"center"` // lat, lng
	Zoom   float64    `json:"zoom"`
}

// Options of the handler.
type Options struct {
	Map       Map
	Keepalive time.Duration
	// WriteTimeout bounds one write to a browser, so that one that stopped reading is let go.
	WriteTimeout time.Duration
}

type api struct {
	live    ports.Live
	metrics ports.Metrics
	log     *slog.Logger
	opt     Options
}

// NewHandler returns the service's HTTP handler, instrumented with OpenTelemetry.
func NewHandler(live ports.Live, m ports.Metrics, health *Health, opt Options, log *slog.Logger) (http.Handler, error) {
	if opt.Keepalive <= 0 {
		opt.Keepalive = 15 * time.Second
	}
	if opt.WriteTimeout <= 0 {
		opt.WriteTimeout = 10 * time.Second
	}
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		return nil, fmt.Errorf("embedded page: %w", err)
	}
	csp, err := contentSecurityPolicy(opt.Map.TileURL)
	if err != nil {
		return nil, err
	}
	a := &api{live: live, metrics: m, log: log, opt: opt}
	mux := http.NewServeMux()
	mux.Handle("GET /", page(csp, http.FileServerFS(web)))
	mux.HandleFunc("GET /events", a.events)
	mux.HandleFunc("GET /healthz", health.live)
	mux.HandleFunc("GET /readyz", health.ready)
	return otelhttp.NewHandler(accessLog(mux, log), "http",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + r.Pattern }),
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz" && r.URL.Path != "/readyz" && r.URL.Path != "/events"
		}),
	), nil
}

// contentSecurityPolicy is what the page may load: scripts and stylesheets only from this service
// (the pinned files under web/vendor), and tiles only from the tile provider's origin. Nothing
// third-party can run or style the page, whatever the HTML says. Styles set on elements by
// MapLibre need style-src-attr; stylesheets and <style> elements stay same-origin. MapLibre runs
// its worker from a blob: URL it builds from the pinned script.
func contentSecurityPolicy(tileURL string) (string, error) {
	u, err := url.Parse(tileURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || strings.ContainsAny(u.Host, "{}*") {
		return "", fmt.Errorf("tile URL %q: want an http(s) URL with a fixed host", tileURL)
	}
	tiles := u.Scheme + "://" + u.Host
	return strings.Join([]string{
		"default-src 'none'",
		"script-src 'self'",
		"style-src-elem 'self'",
		"style-src-attr 'unsafe-inline'",
		"worker-src blob:",
		"img-src 'self' data: blob: " + tiles,
		"connect-src 'self' " + tiles,
		"base-uri 'none'",
		"form-action 'none'",
		"object-src 'none'",
		"frame-ancestors 'none'",
	}, "; "), nil
}

// page adds the headers of the page: no sniffing, no framing, the origin of the page sent
// to the tile provider, which its usage policy asks for, and the Content-Security-Policy.
func page(csp string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// events is the Server-Sent Events stream: the state now, then every change.
func (a *api) events(w http.ResponseWriter, r *http.Request) {
	snap, sub, err := a.live.Subscribe()
	switch {
	case errors.Is(err, ports.ErrClosed), errors.Is(err, ports.ErrTooManyClients):
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	case err != nil:
		a.log.ErrorContext(r.Context(), "subscribe failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	defer sub.Close()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	s := &stream{w: w, rc: http.NewResponseController(w), timeout: a.opt.WriteTimeout, metrics: a.metrics}
	// A dropped connection is retried by the browser after a second, and gets the state again.
	s.raw("retry: 1000\n\n")
	s.event("config", a.opt.Map)
	s.event("snapshot", snap)
	if !s.flush() {
		return
	}

	keepalive := time.NewTicker(a.opt.Keepalive)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			s.raw(": keepalive\n\n")
		case c, ok := <-sub.Changes():
			if !ok {
				return // cut off or shutting down: the browser reconnects
			}
			s.change(c)
			// Whatever else is waiting goes out in the same write.
		more:
			for {
				select {
				case c, ok := <-sub.Changes():
					if !ok {
						s.flush()
						return
					}
					s.change(c)
				default:
					break more
				}
			}
		}
		if !s.flush() {
			return
		}
	}
}

// stream writes events to one browser, each write with its own deadline.
type stream struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	timeout time.Duration
	metrics ports.Metrics
	failed  bool
}

func (s *stream) raw(text string) {
	if s.failed {
		return
	}
	_ = s.rc.SetWriteDeadline(time.Now().Add(s.timeout))
	if _, err := s.w.Write([]byte(text)); err != nil {
		s.failed = true
	}
}

func (s *stream) event(name string, v any) {
	var buf bytes.Buffer
	buf.WriteString("event: " + name + "\ndata: ")
	if err := json.NewEncoder(&buf).Encode(v); err != nil { // Encode ends with a newline
		s.failed = true
		return
	}
	buf.WriteString("\n")
	s.raw(buf.String())
	if !s.failed {
		s.metrics.Streamed(name)
	}
}

func (s *stream) change(c domain.Change) { s.event(c.Kind, c) }

// flush sends what was written, and says whether the browser is still there.
func (s *stream) flush() bool {
	if s.failed {
		return false
	}
	_ = s.rc.SetWriteDeadline(time.Now().Add(s.timeout))
	if err := s.rc.Flush(); err != nil {
		s.failed = true
	}
	return !s.failed
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the real writer: streaming needs it.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// accessLog logs every request but the probes and the stream, whose line would be one per
// browser connection and say nothing a log should keep. It runs inside the span, so the line
// carries trace_id.
func accessLog(next *http.ServeMux, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/events" {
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

// NewServer returns an http.Server with every timeout set. The stream sets its own write deadline
// before each write, so WriteTimeout only bounds the other routes.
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
