package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, srv *httptest.Server, cfg Config) (*Client, *[]time.Duration) {
	t.Helper()
	cfg.BaseURL = srv.URL
	if cfg.Timeout == 0 {
		cfg.Timeout = time.Second
	}
	if cfg.MaxAttempts == 0 {
		cfg.MaxAttempts = 3
	}
	cfg.BaseBackoff, cfg.MaxBackoff = 10*time.Millisecond, 100*time.Millisecond
	c, err := New(cfg, srv.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return c, &waits
}

// sequence answers each call with the next status code; 200 returns a category.
func sequence(statuses ...int) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		status := statuses[min(i, len(statuses)-1)]
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "2")
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"category":"bakery"}`))
		}
	}))
	return srv, &calls
}

func TestRetriesTransientErrorsOnly(t *testing.T) {
	tests := []struct {
		name      string
		statuses  []int
		wantCalls int32
		wantErr   error
	}{
		{"success", []int{200}, 1, nil},
		{"5xx then success", []int{503, 200}, 2, nil},
		{"5xx every time", []int{500, 502, 503}, 3, ErrTransient},
		{"4xx is permanent", []int{400}, 1, ErrPermanent},
		{"404 is permanent", []int{404}, 1, ErrPermanent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, calls := sequence(tt.statuses...)
			defer srv.Close()
			c, _ := newTestClient(t, srv, Config{RetryRatio: 1})
			got, err := c.Categorize(context.Background(), "bread")
			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && got != "bakery" {
				t.Errorf("category = %q", got)
			}
			if calls.Load() != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls.Load(), tt.wantCalls)
			}
		})
	}
}

func TestHonoursRetryAfter(t *testing.T) {
	srv, _ := sequence(429, 200)
	defer srv.Close()
	c, waits := newTestClient(t, srv, Config{RetryRatio: 1})
	if _, err := c.Categorize(context.Background(), "bread"); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 1 || (*waits)[0] != 2*time.Second {
		t.Errorf("waits = %v, want [2s]", *waits)
	}
}

func TestTimeoutIsTransient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	c, _ := newTestClient(t, srv, Config{Timeout: 50 * time.Millisecond, MaxAttempts: 1})
	if _, err := c.Categorize(context.Background(), "bread"); !errors.Is(err, ErrTransient) {
		t.Fatalf("err = %v, want ErrTransient", err)
	}
}

func TestRetryBudgetStopsRetryStorms(t *testing.T) {
	srv, calls := sequence(503)
	defer srv.Close()
	c, _ := newTestClient(t, srv, Config{MaxAttempts: 3, RetryRatio: 0.1})
	c.budget = NewRetryBudget(0.1, 2)

	for range 10 {
		_, _ = c.Categorize(context.Background(), "bread")
	}
	// 10 requests; the budget holds 2 retries plus 0.1 per request, so at
	// most 2 + 1 = 3 retries happen, not the 20 that MaxAttempts would allow.
	if got := calls.Load(); got > 13 {
		t.Errorf("calls = %d, want at most 13", got)
	}
}

func TestFake(t *testing.T) {
	got, err := Fake{}.Categorize(context.Background(), "Sourdough bread")
	if err != nil || got != "bakery" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := (Fake{Err: ErrTransient}).Categorize(context.Background(), "x"); !errors.Is(err, ErrTransient) {
		t.Errorf("err = %v", err)
	}
}
