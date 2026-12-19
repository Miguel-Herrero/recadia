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

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

type fakeItems struct{ err error }

func (f fakeItems) CreateItem(_ context.Context, name string) (domain.Item, error) {
	if f.err != nil {
		return domain.Item{}, f.err
	}
	return domain.NewItem("i1", name, "bakery", time.Now())
}

func (f fakeItems) GetItem(_ context.Context, id domain.ItemID) (domain.Item, error) {
	if id != "i1" {
		return domain.Item{}, domain.ErrNotFound
	}
	return domain.NewItem("i1", "Bread", "bakery", time.Now())
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAPI(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	health := httpapi.NewHealth(time.Second)
	h := httpapi.NewHandler(fakeItems{}, health, log)
	failing := httpapi.NewHandler(fakeItems{err: errors.New("db down")}, health, log)
	invalid := httpapi.NewHandler(fakeItems{err: domain.ErrInvalid}, health, log)

	tests := []struct {
		name         string
		h            http.Handler
		method, path string
		body         string
		want         int
	}{
		{"create", h, http.MethodPost, "/v1/items", `{"name":"Bread"}`, http.StatusCreated},
		{"create bad JSON", h, http.MethodPost, "/v1/items", `{`, http.StatusBadRequest},
		{"create invalid", invalid, http.MethodPost, "/v1/items", `{"name":""}`, http.StatusBadRequest},
		{"create internal error hides detail", failing, http.MethodPost, "/v1/items", `{"name":"x"}`, http.StatusInternalServerError},
		{"get", h, http.MethodGet, "/v1/items/i1", "", http.StatusOK},
		{"get missing", h, http.MethodGet, "/v1/items/nope", "", http.StatusNotFound},
		{"wrong method", h, http.MethodDelete, "/v1/items/i1", "", http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, tt.h, tt.method, tt.path, tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.want, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "db down") {
				t.Error("internal error leaked to the client")
			}
		})
	}
}

func TestAccessLogUsesTheRoutePattern(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := httpapi.NewHandler(fakeItems{}, httpapi.NewHealth(time.Second), log)
	do(t, h, http.MethodGet, "/v1/items/i1", "")
	do(t, h, http.MethodGet, "/healthz", "")
	out := buf.String()
	if !strings.Contains(out, `"route":"GET /v1/items/{id}"`) || !strings.Contains(out, `"status":200`) {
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
	h := httpapi.NewHandler(fakeItems{}, health, log)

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
