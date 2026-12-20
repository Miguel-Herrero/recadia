package httpapi_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/app"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

type fakePositions struct {
	err    error
	got    []app.PositionInput
	nearby []domain.Nearby
}

func (f *fakePositions) Record(_ context.Context, in []app.PositionInput) (app.RecordResult, error) {
	f.got = in
	return app.RecordResult{Accepted: len(in) - 1, Stale: 1}, f.err
}

func (f *fakePositions) Nearby(context.Context, domain.Query) ([]domain.Nearby, error) {
	return f.nearby, f.err
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const batch = `{"positions":[{"courier_id":"c1","lat":40.4168,"lng":-3.7038,"recorded_at":"2026-12-20T12:00:00Z"},{"courier_id":"c2","lat":40.4,"lng":-3.7,"recorded_at":"2026-12-20T12:00:01Z"}]}`

func TestAPI(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	health := httpapi.NewHealth(time.Second)
	fake := &fakePositions{nearby: []domain.Nearby{{
		Position:       domain.Position{CourierID: "c1", Point: domain.Point{Lat: 40.4168, Lng: -3.7038}, RecordedAt: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)},
		DistanceMeters: 12.5,
	}}}
	h := httpapi.NewHandler(fake, health, log)
	failing := httpapi.NewHandler(&fakePositions{err: errors.New("redis down")}, health, log)
	invalid := httpapi.NewHandler(&fakePositions{err: domain.ErrInvalid}, health, log)

	tests := []struct {
		name         string
		h            http.Handler
		method, path string
		body         string
		want         int
		contains     string
	}{
		{"record", h, http.MethodPost, "/v1/positions", batch, 200, `"accepted":1`},
		{"record bad JSON", h, http.MethodPost, "/v1/positions", `{`, 400, ""},
		{"record without coordinates", h, http.MethodPost, "/v1/positions", `{"positions":[{"courier_id":"c1","recorded_at":"2026-12-20T12:00:00Z"}]}`, 400, "required"},
		{"nearby without coordinates", h, http.MethodPost, "/v1/couriers/nearby", `{"radius_m":500}`, 400, "required"},
		{"record unknown field", h, http.MethodPost, "/v1/positions", `{"positions":[],"x":1}`, 400, ""},
		{"record invalid", invalid, http.MethodPost, "/v1/positions", batch, 400, "invalid"},
		{"record internal error hides detail", failing, http.MethodPost, "/v1/positions", batch, 500, ""},
		{"nearby", h, http.MethodPost, "/v1/couriers/nearby", `{"lat":40.4168,"lng":-3.7038,"radius_m":500}`, 200, `"distance_m":12.5`},
		{"nearby invalid", invalid, http.MethodPost, "/v1/couriers/nearby", `{"lat":99,"lng":0,"radius_m":500}`, 400, ""},
		{"nearby limit too big", h, http.MethodPost, "/v1/couriers/nearby", `{"lat":1,"lng":1,"radius_m":5,"limit":101}`, 400, ""},
		{"nearby internal error", failing, http.MethodPost, "/v1/couriers/nearby", `{"lat":1,"lng":1,"radius_m":5}`, 500, ""},
		{"wrong method", h, http.MethodGet, "/v1/positions", "", 405, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, tt.h, tt.method, tt.path, tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.want, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), tt.contains) {
				t.Errorf("body %s lacks %q", rec.Body, tt.contains)
			}
			if strings.Contains(rec.Body.String(), "redis down") {
				t.Error("internal error leaked to the client")
			}
		})
	}
	if len(fake.got) != 2 || fake.got[0].CourierID != "c1" || fake.got[0].Point.Lat != 40.4168 {
		t.Errorf("batch decoded as %+v", fake.got)
	}
}

func TestAccessLogNeverHoldsAPosition(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := httpapi.NewHandler(&fakePositions{}, httpapi.NewHealth(time.Second), log)
	do(t, h, http.MethodPost, "/v1/positions", batch)
	do(t, h, http.MethodPost, "/v1/couriers/nearby", `{"lat":40.4168,"lng":-3.7038,"radius_m":500}`)
	do(t, h, http.MethodGet, "/healthz", "")
	out := buf.String()
	if !strings.Contains(out, `"route":"POST /v1/positions"`) || !strings.Contains(out, `"status":200`) {
		t.Errorf("access log = %s", out)
	}
	for _, secret := range []string{"40.4168", "3.7038", "c1"} {
		if strings.Contains(out, secret) {
			t.Errorf("access log holds %q: %s", secret, out)
		}
	}
	if strings.Contains(out, "healthz") {
		t.Errorf("health checks must not flood the logs: %s", out)
	}
}

func TestReadiness(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var depErr error
	health := httpapi.NewHealth(time.Second, httpapi.Check{Name: "redis", Fn: func(context.Context) error { return depErr }})
	h := httpapi.NewHandler(&fakePositions{}, health, log)

	if rec := do(t, h, http.MethodGet, "/readyz", ""); rec.Code != http.StatusOK {
		t.Fatalf("ready = %d", rec.Code)
	}
	depErr = errors.New("connection refused")
	rec := do(t, h, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "redis") {
		t.Fatalf("ready with a failing dependency = %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("liveness must not depend on dependencies: %d", rec.Code)
	}
	depErr = nil
	health.Drain()
	if rec := do(t, h, http.MethodGet, "/readyz", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ready while draining = %d", rec.Code)
	}
}
