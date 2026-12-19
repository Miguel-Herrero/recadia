// Package fixture must fail the httptimeout check.
package fixture

import "net/http"

func NewClient() *http.Client { return &http.Client{} }
