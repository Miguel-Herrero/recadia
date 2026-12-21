//go:build faultinject

package httpapi

import (
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
)

// defaultFaultRate is the share of API requests that fail in a faultinject image when
// FAULT_ERROR_RATE is not set, so that a manifest needs no setting to turn the fault on.
const defaultFaultRate = 0.3

// faultRate reads FAULT_ERROR_RATE (0 to 1); anything else means the default.
func faultRate(raw string) float64 {
	if raw == "" {
		return defaultFaultRate
	}
	r, err := strconv.ParseFloat(raw, 64)
	if err != nil || r < 0 || r > 1 {
		return defaultFaultRate
	}
	return r
}

var injectedRate = faultRate(os.Getenv("FAULT_ERROR_RATE"))

// fault fails a share of API requests with a 500 before the use case runs, so nothing is
// written and a retry with the same idempotency key is safe. Health endpoints are not wrapped:
// the pod stays ready, which is what makes this a bad version and not a broken one.
// Only built with `-tags faultinject` (ADR 0022).
func fault(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rand.Float64() < injectedRate { //nolint:gosec // test fault, not security
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "injected fault"})
			return
		}
		h(w, r)
	}
}
