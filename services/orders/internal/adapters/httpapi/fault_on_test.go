//go:build faultinject

package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/orders/internal/adapters/httpapi"
)

// Run with: go test -tags faultinject -run TestFault ./internal/adapters/httpapi
func TestFaultFailsAShareOfTheAPIAndNeverTheHealthChecks(t *testing.T) {
	f := &fakeOrders{created: true}
	h := httpapi.NewHandler(f, httpapi.NewHealth(time.Second), slog.New(slog.NewTextHandler(io.Discard, nil)))
	failed, ok := 0, 0
	for range 400 {
		switch rec := do(t, h, http.MethodPost, "/v1/orders", newOrderBody); rec.Code {
		case http.StatusInternalServerError:
			failed++
		case http.StatusCreated:
			ok++
		default:
			t.Fatalf("unexpected status %d", rec.Code)
		}
	}
	// 30% by default: 400 requests land far inside these bounds unless something is wrong.
	if failed < 80 || failed > 170 || ok < 230 {
		t.Fatalf("failed %d, ok %d of 400: the fault should fail about 30%%", failed, ok)
	}
	for _, p := range []string{"/healthz", "/readyz"} {
		if rec := do(t, h, http.MethodGet, p, ""); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: the pod must stay ready while its API fails", p, rec.Code)
		}
	}
}
