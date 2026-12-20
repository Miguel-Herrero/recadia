package dashboards_test

import (
	"bytes"
	"os"
	"regexp"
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

// A metric name ending in _seconds, _seconds_count or _seconds_bucket, followed by its selector.
var metricSelector = regexp.MustCompile(`_seconds(_count|_bucket)?\{`)

func TestOutboxAgePanelSitsWithTheREDPanels(t *testing.T) {
	var found bool
	for _, q := range dashboards.REDQueries() {
		if q.Panel == "Oldest unpublished outbox entry" {
			found = true
			if !strings.Contains(q.Expr, `{job="$job", __name__=~".+_outbox_oldest_pending_age_seconds"}`) {
				t.Errorf("wrong metric or scope: %s", q.Expr)
			}
		}
	}
	if !found {
		t.Fatal("no outbox age panel")
	}
}

func TestQueriesAreScopedToTheSelectedService(t *testing.T) {
	for _, q := range dashboards.REDQueries() {
		// A selector is a metric name followed by {, or a {job, __name__=~ regex} one.
		n := len(metricSelector.FindAllString(q.Expr, -1)) + strings.Count(q.Expr, `{job="$job", __name__=~`)
		if n != strings.Count(q.Expr, `{job="$job"`) {
			t.Errorf("%s: every selector must filter on job=\"$job\": %s", q.Panel, q.Expr)
		}
		if strings.Contains(q.Expr, "vector(0)") {
			t.Errorf("%s: or vector(0) hides missing series: %s", q.Panel, q.Expr)
		}
	}
}
