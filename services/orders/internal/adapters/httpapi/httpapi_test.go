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

	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/orders/internal/domain"
)

type fakeOrders struct {
	err     error
	created bool
	to      domain.State
	reason  string
	key     string
}

func order() domain.Order {
	o, _ := domain.NewOrder("o1", domain.NewOrderInput{
		ShopID: "shop", CustomerID: "cust", City: "madrid",
		Pickup: domain.Coordinates{Lat: 40.4, Lng: -3.7}, Dropoff: domain.Coordinates{Lat: 40.5, Lng: -3.6},
	}, time.Now())
	return o
}

func (f *fakeOrders) PlaceOrder(_ context.Context, key string, _ domain.NewOrderInput) (domain.Order, bool, error) {
	f.key = key
	return order(), f.created, f.err
}

func (f *fakeOrders) GetOrder(_ context.Context, id domain.OrderID) (domain.Order, error) {
	if id != "o1" {
		return domain.Order{}, domain.ErrNotFound
	}
	return order(), nil
}

func (f *fakeOrders) Transition(_ context.Context, _ domain.OrderID, to domain.State, reason string) (domain.Order, error) {
	f.to, f.reason = to, reason
	return order(), f.err
}

func do(t *testing.T, h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const newOrderBody = `{"shop_id":"s","customer_id":"c","city":"madrid","pickup":{"lat":40.4,"lng":-3.7},"dropoff":{"lat":40.5,"lng":-3.6}}`

func TestAPI(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	health := httpapi.NewHealth(time.Second)
	handler := func(f *fakeOrders) http.Handler { return httpapi.NewHandler(f, health, log) }

	tests := []struct {
		name         string
		f            *fakeOrders
		method, path string
		body         string
		want         int
	}{
		{"create", &fakeOrders{created: true}, http.MethodPost, "/v1/orders", newOrderBody, http.StatusCreated},
		{"create replayed key", &fakeOrders{}, http.MethodPost, "/v1/orders", newOrderBody, http.StatusOK},
		{"create key reused for another request", &fakeOrders{err: fmt.Errorf("x: %w", domain.ErrIdempotencyConflict)}, http.MethodPost, "/v1/orders", newOrderBody, http.StatusUnprocessableEntity},
		{"create bad JSON", &fakeOrders{}, http.MethodPost, "/v1/orders", `{`, http.StatusBadRequest},
		{"create unknown field", &fakeOrders{}, http.MethodPost, "/v1/orders", `{"state":"delivered"}`, http.StatusBadRequest},
		{"create invalid", &fakeOrders{err: domain.ErrInvalid}, http.MethodPost, "/v1/orders", newOrderBody, http.StatusBadRequest},
		{"create internal error hides detail", &fakeOrders{err: errors.New("db down")}, http.MethodPost, "/v1/orders", newOrderBody, http.StatusInternalServerError},
		{"get", &fakeOrders{}, http.MethodGet, "/v1/orders/o1", "", http.StatusOK},
		{"get missing", &fakeOrders{}, http.MethodGet, "/v1/orders/nope", "", http.StatusNotFound},
		{"transition", &fakeOrders{}, http.MethodPost, "/v1/orders/o1/transitions", `{"to":"accepted"}`, http.StatusOK},
		{"transition not allowed is a conflict", &fakeOrders{err: fmt.Errorf("x: %w", domain.ErrInvalidTransition)}, http.MethodPost, "/v1/orders/o1/transitions", `{"to":"placed"}`, http.StatusConflict},
		{"transition without reason", &fakeOrders{err: domain.ErrInvalid}, http.MethodPost, "/v1/orders/o1/transitions", `{"to":"cancelled"}`, http.StatusBadRequest},
		{"transition missing order", &fakeOrders{err: domain.ErrNotFound}, http.MethodPost, "/v1/orders/nope/transitions", `{"to":"accepted"}`, http.StatusNotFound},
		{"wrong method", &fakeOrders{}, http.MethodDelete, "/v1/orders/o1", "", http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, handler(tt.f), tt.method, tt.path, tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.want, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "db down") {
				t.Error("internal error leaked to the client")
			}
		})
	}
}

func TestRequestsReachTheUseCase(t *testing.T) {
	f := &fakeOrders{created: true}
	h := httpapi.NewHandler(f, httpapi.NewHealth(time.Second), slog.New(slog.NewTextHandler(io.Discard, nil)))

	rec := do(t, h, http.MethodPost, "/v1/orders", newOrderBody, "Idempotency-Key", "k-1")
	if f.key != "k-1" || rec.Header().Get("Location") != "/v1/orders/o1" {
		t.Errorf("key = %q, location = %q", f.key, rec.Header().Get("Location"))
	}
	do(t, h, http.MethodPost, "/v1/orders/o1/transitions", `{"to":"cancelled","reason":"lost"}`)
	if f.to != domain.Cancelled || f.reason != "lost" {
		t.Errorf("transition got %q %q", f.to, f.reason)
	}
}

func TestAccessLogUsesTheRoutePattern(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := httpapi.NewHandler(&fakeOrders{}, httpapi.NewHealth(time.Second), log)
	do(t, h, http.MethodGet, "/v1/orders/o1", "")
	do(t, h, http.MethodGet, "/healthz", "")
	out := buf.String()
	if !strings.Contains(out, `"route":"GET /v1/orders/{id}"`) || !strings.Contains(out, `"status":200`) {
		t.Errorf("access log = %s", out)
	}
	if strings.Contains(out, "healthz") {
		t.Errorf("health checks must not flood the logs: %s", out)
	}
}

func TestReadiness(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var depErr error
	health := httpapi.NewHealth(time.Second, httpapi.Check{Name: "mysql", Fn: func(context.Context) error { return depErr }})
	h := httpapi.NewHandler(&fakeOrders{}, health, log)

	if rec := do(t, h, http.MethodGet, "/readyz", ""); rec.Code != http.StatusOK {
		t.Fatalf("ready = %d", rec.Code)
	}
	depErr = errors.New("connection refused")
	rec := do(t, h, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "mysql") {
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
