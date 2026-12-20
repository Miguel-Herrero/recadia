package httpapi_test

import (
	"context"
	"errors"
	"fmt"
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

type fakeLocations struct {
	batch  []app.Report
	search domain.Search
	err    error
}

func (f *fakeLocations) ReportPositions(_ context.Context, batch []app.Report) (app.ReportResult, error) {
	f.batch = batch
	return app.ReportResult{Stored: len(batch)}, f.err
}

func (f *fakeLocations) CouriersNear(_ context.Context, q domain.Search) ([]domain.Nearby, error) {
	f.search = q
	if f.err != nil {
		return nil, f.err
	}
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	return []domain.Nearby{{Position: domain.Position{Courier: "c1", Point: domain.Point{Lat: 40.1, Lng: -3.1}, SentAt: at}, DistanceM: 12.5}}, nil
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func handler(f *fakeLocations, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return httpapi.NewHandler(f, httpapi.NewHealth(time.Second), log)
}

func TestReportPositions(t *testing.T) {
	f := &fakeLocations{}
	h := handler(f, nil)
	rec := do(t, h, http.MethodPost, "/v1/positions",
		`{"positions":[{"courier_id":"c1","lat":40.4,"lng":-3.7,"at":"2026-12-20T12:00:00Z"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stored":1`) {
		t.Fatalf("report = %d %s", rec.Code, rec.Body)
	}
	if len(f.batch) != 1 || f.batch[0].CourierID != "c1" || f.batch[0].Point.Lat != 40.4 {
		t.Errorf("batch = %+v", f.batch)
	}
	for name, body := range map[string]string{
		"not JSON":    `{`,
		"no latitude": `{"positions":[{"courier_id":"c1","lng":-3.7,"at":"2026-12-20T12:00:00Z"}]}`,
	} {
		if rec := do(t, h, http.MethodPost, "/v1/positions", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	f.err = fmt.Errorf("position 0: %w", domain.ErrInvalid)
	if rec := do(t, h, http.MethodPost, "/v1/positions", `{"positions":[{"courier_id":"c1","lat":0,"lng":0}]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid position: %d", rec.Code)
	}
}

func TestNearby(t *testing.T) {
	f := &fakeLocations{}
	h := handler(f, nil)
	rec := do(t, h, http.MethodGet, "/v1/couriers/nearby?lat=40&lng=-3&radius_m=500&limit=5", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"courier_id":"c1"`) || !strings.Contains(rec.Body.String(), `"distance_m":12.5`) {
		t.Fatalf("nearby = %d %s", rec.Code, rec.Body)
	}
	if f.search.RadiusM != 500 || f.search.Limit != 5 || f.search.Center.Lat != 40 {
		t.Errorf("search = %+v", f.search)
	}
	for _, q := range []string{"lat=40&lng=-3", "lat=north&lng=-3&radius_m=5", "lat=40&lng=-3&radius_m=5&limit=many"} {
		if rec := do(t, h, http.MethodGet, "/v1/couriers/nearby?"+q, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
	f.err = errors.New("valkey down")
	if rec := do(t, h, http.MethodGet, "/v1/couriers/nearby?lat=40&lng=-3&radius_m=5", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("store failure: %d", rec.Code)
	}
}

func TestLogsCarryNoPositions(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	f := &fakeLocations{err: errors.New("valkey down")}
	h := handler(f, log)
	do(t, h, http.MethodPost, "/v1/positions", `{"positions":[{"courier_id":"c1","lat":40.123456,"lng":-3.654321,"at":"2026-12-20T12:00:00Z"}]}`)
	do(t, h, http.MethodGet, "/v1/couriers/nearby?lat=40.123456&lng=-3.654321&radius_m=5", "")
	do(t, h, http.MethodGet, "/healthz", "")
	out := buf.String()
	if !strings.Contains(out, `"route":"POST /v1/positions"`) || !strings.Contains(out, `"status":500`) {
		t.Errorf("access log = %s", out)
	}
	for _, leak := range []string{"40.123456", "3.654321", "healthz"} {
		if strings.Contains(out, leak) {
			t.Errorf("the log contains %q: %s", leak, out)
		}
	}
}

func TestReadiness(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var depErr error
	health := httpapi.NewHealth(time.Second, httpapi.Check{Name: "valkey", Fn: func(context.Context) error { return depErr }})
	h := httpapi.NewHandler(&fakeLocations{}, health, log)
	if rec := do(t, h, http.MethodGet, "/readyz", ""); rec.Code != http.StatusOK {
		t.Fatalf("ready = %d", rec.Code)
	}
	depErr = errors.New("connection refused")
	if rec := do(t, h, http.MethodGet, "/readyz", ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "valkey") {
		t.Fatalf("ready with a failing dependency = %d %s", rec.Code, rec.Body)
	}
	depErr = nil
	health.Drain()
	if rec := do(t, h, http.MethodGet, "/readyz", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ready while draining = %d", rec.Code)
	}
}
