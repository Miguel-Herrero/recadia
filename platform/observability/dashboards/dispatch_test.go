package dashboards_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/Miguel-Herrero/recadia/platform/observability/dashboards"
)

func TestCommittedDispatchDashboardIsUpToDate(t *testing.T) {
	want, err := dashboards.DispatchJSON()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../grafana/dashboards/" + dashboards.DispatchUID + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("grafana/dashboards is stale: run make dashboards and commit the result")
	}
}

// The dashboard must show the SLO (from the rules Sloth generates) and the unassigned-order age.
func TestDispatchDashboardShowsTheSLOAndTheOldestOrder(t *testing.T) {
	var slo, age, outbox bool
	for _, q := range dashboards.DispatchQueries() {
		slo = slo || strings.Contains(q.Expr, `slo:sli_error:ratio_rate5m{sloth_service="dispatch", sloth_slo="first-offer-within-30s"}`)
		age = age || strings.Contains(q.Expr, `max by (city) (dispatch_unassigned_order_oldest_age_seconds{job="dispatch"})`)
		outbox = outbox || strings.Contains(q.Expr, `dispatch_outbox_oldest_pending_age_seconds`)
		if strings.Contains(q.Expr, "vector(0)") {
			t.Errorf("%s: or vector(0) hides missing series: %s", q.Panel, q.Expr)
		}
	}
	if !slo || !age || !outbox {
		t.Errorf("SLO panel: %v, unassigned age panel: %v, outbox panel: %v", slo, age, outbox)
	}
}
