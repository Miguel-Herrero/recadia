package courierlocation

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

func newClient(t *testing.T, url string, attempts int) *Client {
	t.Helper()
	c, err := New(Config{BaseURL: url, Timeout: 200 * time.Millisecond, MaxAttempts: attempts,
		BaseBackoff: time.Millisecond, MaxBackoff: 2 * time.Millisecond, RetryRatio: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNearbyParsesCouriersNearestFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/couriers/nearby" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"couriers":[{"courier_id":"a","lat":1,"lng":2,"recorded_at":"2026-01-01T00:00:00Z","distance_m":10.5},{"courier_id":"b","distance_m":20}]}`))
	}))
	defer srv.Close()
	got, err := newClient(t, srv.URL, 1).Nearby(context.Background(), domain.Point{Lat: 40, Lng: -3}, 1000, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].CourierID != "a" || got[0].Distance != 10.5 || got[1].CourierID != "b" {
		t.Errorf("got %+v", got)
	}
}

func TestNearbyRetriesTransientErrorsOnly(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"couriers":[]}`))
	}))
	defer srv.Close()
	if _, err := newClient(t, srv.URL, 3).Nearby(context.Background(), domain.Point{}, 100, 5); err != nil {
		t.Fatalf("two 503s then success: %v", err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d, want 3", calls.Load())
	}

	calls.Store(0)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer bad.Close()
	_, err := newClient(t, bad.URL, 3).Nearby(context.Background(), domain.Point{}, 100, 5)
	if !errors.Is(err, ErrPermanent) || calls.Load() != 1 {
		t.Errorf("a 400 must fail once as permanent: err=%v calls=%d", err, calls.Load())
	}
}

func TestNearbyTimesOutAsTransient(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release) // runs first: lets the stuck handler go, or Close would wait for it
	_, err := newClient(t, srv.URL, 1).Nearby(context.Background(), domain.Point{}, 100, 5)
	if !errors.Is(err, ErrTransient) {
		t.Errorf("err = %v, want transient", err)
	}
}

func TestRetryBudgetStopsRetryStorms(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL, Timeout: time.Second, MaxAttempts: 5, BaseBackoff: time.Millisecond, MaxBackoff: time.Millisecond, RetryRatio: 0}, nil)
	c.budget = NewRetryBudget(0, 1) // one retry in reserve, none earned
	_, err := c.Nearby(context.Background(), domain.Point{}, 100, 5)
	if err == nil || !strings.Contains(err.Error(), "retry budget exhausted") || !errors.Is(err, ErrTransient) {
		t.Errorf("err = %v, want a transient error saying the retry budget is exhausted", err)
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	if _, err := New(Config{BaseURL: "not a url", Timeout: time.Second, MaxAttempts: 1}, nil); err == nil {
		t.Error("a relative URL must be rejected")
	}
	if _, err := New(Config{BaseURL: "http://x", MaxAttempts: 1}, nil); err == nil {
		t.Error("no timeout must be rejected")
	}
}

func TestFakeNearestFirstWithinRadius(t *testing.T) {
	f := &Fake{}
	f.Place("far", domain.Point{Lat: 40.4168 + 0.01, Lng: -3.7038})
	f.Place("near", domain.Point{Lat: 40.4168 + 0.001, Lng: -3.7038})
	f.Place("out", domain.Point{Lat: 41, Lng: -3.7038})
	got, err := f.Nearby(context.Background(), domain.Point{Lat: 40.4168, Lng: -3.7038}, 2000, 10)
	if err != nil || len(got) != 2 || got[0].CourierID != "near" || got[1].CourierID != "far" {
		t.Errorf("got %+v, %v", got, err)
	}
}
