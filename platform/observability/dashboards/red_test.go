package dashboards_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/Miguel-Herrero/recadia/platform/observability/dashboards"
)

// The committed JSON is what Grafana provisions, so it must match the code.
func TestCommittedDashboardIsUpToDate(t *testing.T) {
	want, err := dashboards.REDJSON()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../grafana/dashboards/" + dashboards.REDUID + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("grafana/dashboards is stale: run make dashboards and commit the result")
	}
}

func TestQueriesAreScopedToTheSelectedService(t *testing.T) {
	for _, q := range dashboards.REDQueries() {
		if n := strings.Count(q.Expr, "_seconds_"); n != strings.Count(q.Expr, `{job="$job"`) {
			t.Errorf("%s: every selector must filter on job=\"$job\": %s", q.Panel, q.Expr)
		}
		if strings.Contains(q.Expr, "vector(0)") {
			t.Errorf("%s: or vector(0) hides missing series: %s", q.Panel, q.Expr)
		}
	}
}
