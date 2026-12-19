package provider

import (
	"context"
	"strings"
)

// Fake is a deterministic stand-in for the provider, used locally, in the
// city simulation and in tests. Every external provider has one.
type Fake struct {
	// Err, if set, is returned by every call.
	Err error
}

// Categorize derives a category from keywords in the name.
func (f Fake) Categorize(_ context.Context, name string) (string, error) {
	if f.Err != nil {
		return "", f.Err
	}
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "bread"), strings.Contains(n, "cake"):
		return "bakery", nil
	case strings.Contains(n, "milk"), strings.Contains(n, "cheese"):
		return "dairy", nil
	default:
		return "grocery", nil
	}
}
