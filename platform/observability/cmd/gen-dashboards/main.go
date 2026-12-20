// Command gen-dashboards writes the generated dashboards to the directory
// Grafana provisions them from: go run ./cmd/gen-dashboards <dir>
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Miguel-Herrero/recadia/platform/observability/dashboards"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gen-dashboards <dir>")
		os.Exit(2)
	}
	data, err := dashboards.REDJSON()
	if err == nil {
		err = os.WriteFile(filepath.Join(os.Args[1], dashboards.REDUID+".json"), data, 0o644) //nolint:gosec // read by Grafana inside a container, as another user
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
