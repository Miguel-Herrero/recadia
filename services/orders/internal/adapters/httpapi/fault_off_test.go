//go:build !faultinject

package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/httpapi"
)

// A normal image cannot be made to fail requests, whatever its environment says (ADR 0022).
func TestNoFaultInNormalBuild(t *testing.T) {
	t.Setenv("FAULT_ERROR_RATE", "1")
	h := httpapi.NewHandler(&fakeOrders{created: true}, httpapi.NewHealth(time.Second), slog.New(slog.NewTextHandler(io.Discard, nil)))
	for range 200 {
		if rec := do(t, h, http.MethodPost, "/v1/orders", newOrderBody); rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201: a normal build must never inject a fault", rec.Code)
		}
	}
}
