//go:build !faultinject

package httpapi

import "net/http"

// fault is the identity in every normal build. The code that can fail requests exists only in an
// image built with `-tags faultinject` (fault_on.go), which the canary evidence builds and no
// manifest in gitops/ references (ADR 0022).
func fault(h http.HandlerFunc) http.HandlerFunc { return h }
