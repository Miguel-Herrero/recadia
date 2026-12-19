// Package provider is an example outbound HTTP adapter (ports.Categorizer),
// with the resilience defaults every outbound client must have: a timeout,
// classified errors, backoff with jitter, Retry-After, and a retry budget.
package provider

import (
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
)

var (
	// ErrPermanent means retrying cannot help: bad request, auth, not found.
	ErrPermanent = errors.New("permanent provider error")
	// ErrTransient means the same call may succeed later: timeouts, 429, 5xx.
	ErrTransient = errors.New("transient provider error")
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

// Client calls the categorization provider.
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
		return nil, fmt.Errorf("provider base URL %q is not absolute", cfg.BaseURL)
	}
	if cfg.Timeout <= 0 || cfg.MaxAttempts < 1 {
		return nil, errors.New("provider: timeout and max attempts are required")
	}
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &Client{
		cfg:    cfg,
		base:   base,
		http:   &http.Client{Timeout: cfg.Timeout, Transport: transport},
		budget: NewRetryBudget(cfg.RetryRatio, 10),
		sleep:  sleepCtx,
	}, nil
}

// Categorize returns the provider's category for name.
func (c *Client) Categorize(ctx context.Context, name string) (string, error) {
	c.budget.Request()
	var lastErr error
	for attempt := 1; attempt <= c.cfg.MaxAttempts; attempt++ {
		category, retryAfter, err := c.once(ctx, name)
		if err == nil {
			return category, nil
		}
		lastErr = err
		if !errors.Is(err, ErrTransient) || attempt == c.cfg.MaxAttempts {
			break
		}
		if !c.budget.Withdraw() {
			return "", fmt.Errorf("retry budget exhausted: %w", err)
		}
		wait := max(retryAfter, c.backoff(attempt))
		if err := c.sleep(ctx, wait); err != nil {
			return "", fmt.Errorf("%w: %w", ErrTransient, err)
		}
	}
	return "", lastErr
}

func (c *Client) once(ctx context.Context, name string) (string, time.Duration, error) {
	u := c.base.JoinPath("v1", "categorize")
	u.RawQuery = url.Values{"name": {name}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return "", 0, fmt.Errorf("%w: build request: %w", ErrPermanent, err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// Network errors and timeouts.
		return "", 0, fmt.Errorf("%w: %w", ErrTransient, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, fmt.Errorf("%w: read body: %w", ErrTransient, err)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return "", retryAfter(resp.Header.Get("Retry-After")), fmt.Errorf("%w: status %d", ErrTransient, resp.StatusCode)
	case resp.StatusCode >= 400:
		return "", 0, fmt.Errorf("%w: status %d", ErrPermanent, resp.StatusCode)
	}
	var out struct {
		Category string `json:"category"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Category == "" {
		return "", 0, fmt.Errorf("%w: unexpected response body", ErrPermanent)
	}
	return out.Category, 0, nil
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
// so a struggling provider is not hit by a retry storm.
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
