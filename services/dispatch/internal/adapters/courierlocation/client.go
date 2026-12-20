// Package courierlocation is the outbound HTTP adapter (ports.Couriers) to the
// courier-location service, with the resilience defaults every outbound client
// must have: a timeout, classified errors, backoff with jitter, Retry-After
// and a retry budget.
package courierlocation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

var (
	// ErrPermanent means retrying cannot help: bad request, auth, not found.
	ErrPermanent = errors.New("permanent courier-location error")
	// ErrTransient means the same call may succeed later: timeouts, 429, 5xx.
	ErrTransient = errors.New("transient courier-location error")
)

// Config configures the client.
type Config struct {
	BaseURL     string
	Timeout     time.Duration // per attempt
	MaxAttempts int
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
	// RetryRatio is the share of requests that may be retried (0.1 = 10%).
	RetryRatio float64
}

// Client calls the courier-location service.
type Client struct {
	cfg    Config
	base   *url.URL
	http   *http.Client
	budget *RetryBudget
	sleep  func(context.Context, time.Duration) error
}

// New returns a Client. transport may be nil (http.DefaultTransport).
func New(cfg Config, transport http.RoundTripper) (*Client, error) {
	base, err := url.Parse(cfg.BaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("courier-location base URL %q is not absolute", cfg.BaseURL)
	}
	if cfg.Timeout <= 0 || cfg.MaxAttempts < 1 {
		return nil, errors.New("courier-location: timeout and max attempts are required")
	}
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &Client{
		cfg:    cfg,
		base:   base,
		http:   &http.Client{Timeout: cfg.Timeout, Transport: otelhttp.NewTransport(transport)},
		budget: NewRetryBudget(cfg.RetryRatio, 10),
		sleep:  sleepCtx,
	}, nil
}

// Nearby returns the couriers near p whose position is fresh, nearest first.
func (c *Client) Nearby(ctx context.Context, p domain.Point, radiusMeters float64, limit int) ([]domain.Candidate, error) {
	body, err := json.Marshal(map[string]any{"lat": p.Lat, "lng": p.Lng, "radius_m": radiusMeters, "limit": limit})
	if err != nil {
		return nil, fmt.Errorf("%w: encode request: %w", ErrPermanent, err)
	}
	c.budget.Request()
	var lastErr error
	for attempt := 1; attempt <= c.cfg.MaxAttempts; attempt++ {
		found, retryAfter, err := c.once(ctx, body)
		if err == nil {
			return found, nil
		}
		lastErr = err
		if !errors.Is(err, ErrTransient) || attempt == c.cfg.MaxAttempts {
			break
		}
		if !c.budget.Withdraw() {
			return nil, fmt.Errorf("retry budget exhausted: %w", err)
		}
		if err := c.sleep(ctx, max(retryAfter, c.backoff(attempt))); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrTransient, err)
		}
	}
	return nil, lastErr
}

func (c *Client) once(ctx context.Context, body []byte) ([]domain.Candidate, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.JoinPath("v1", "couriers", "nearby").String(), bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("%w: build request: %w", ErrPermanent, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %w", ErrTransient, err) // network errors and timeouts
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("%w: read body: %w", ErrTransient, err)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return nil, retryAfter(resp.Header.Get("Retry-After")), fmt.Errorf("%w: status %d", ErrTransient, resp.StatusCode)
	case resp.StatusCode >= 400:
		return nil, 0, fmt.Errorf("%w: status %d", ErrPermanent, resp.StatusCode)
	}
	var out struct {
		Couriers []struct {
			CourierID string  `json:"courier_id"`
			DistanceM float64 `json:"distance_m"`
		} `json:"couriers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, 0, fmt.Errorf("%w: unexpected response body", ErrPermanent)
	}
	found := make([]domain.Candidate, len(out.Couriers))
	for i, k := range out.Couriers {
		found[i] = domain.Candidate{CourierID: domain.CourierID(k.CourierID), Distance: k.DistanceM}
	}
	return found, 0, nil
}

// backoff is exponential with full jitter.
func (c *Client) backoff(attempt int) time.Duration {
	d := min(c.cfg.BaseBackoff<<(attempt-1), c.cfg.MaxBackoff)
	if d <= 0 {
		return 0
	}
	return rand.N(d) //nolint:gosec // jitter does not need a secure source
}

func retryAfter(h string) time.Duration {
	if s, err := strconv.Atoi(h); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		return max(time.Until(t), 0)
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// RetryBudget allows retries only while they stay under a ratio of requests,
// so a struggling service is not hit by a retry storm.
type RetryBudget struct {
	mu        sync.Mutex
	ratio     float64
	tokens    float64
	maxTokens float64
}

// NewRetryBudget allows ratio retries per request, starting with (and capped
// at) maxTokens retries in reserve.
func NewRetryBudget(ratio, maxTokens float64) *RetryBudget {
	return &RetryBudget{ratio: ratio, tokens: maxTokens, maxTokens: maxTokens}
}

// Request records a request and earns its share of a retry.
func (b *RetryBudget) Request() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens = min(b.tokens+b.ratio, b.maxTokens)
}

// Withdraw spends one retry, if the budget has one.
func (b *RetryBudget) Withdraw() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
