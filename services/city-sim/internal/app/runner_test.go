package app_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/fake"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
)

// five minutes of a quiet evening, played 600 times faster.
const evening = `{
  "name": "unit-evening", "description": "d", "city": "madrid", "seed": %SEED%, "duration": "5m",
  "scale": 0.05, "speed": 600,
  "demand": [{"at": "0s", "level": 0.8}, {"at": "5m", "level": 1}],
  "checks": {"first_offer_within": "%WITHIN%", "first_offer_share": 0.99}
}`

func setup(t *testing.T, within string) (*app.Runner, *fake.City) {
	t.Helper()
	text := strings.NewReplacer("%SEED%", "99", "%WITHIN%", within).Replace(evening)
	s, err := domain.ParseScenario([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	p, err := domain.NewPlan(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Orders) < 5 {
		t.Fatalf("only %d orders planned", len(p.Orders))
	}
	var ids []string
	for _, c := range p.Couriers {
		ids = append(ids, c.ID)
	}
	city := fake.New(ids)
	return &app.Runner{
		Services: app.Services{Orders: city, Fleet: city, Dispatch: city, Feed: city, Metrics: city, Log: slog.New(slog.NewTextHandler(io.Discard, nil))},
		Scenario: s, Plan: p, RunID: "unit", ReportEvery: 50 * time.Millisecond, Drain: 20 * time.Second,
	}, city
}

// happy is one run with everything working, shared by the tests that read it: a run takes seconds.
var happy struct {
	once sync.Once
	r    *app.Runner
	city *fake.City
	rep  app.Report
	err  error
}

func happyRun(t *testing.T) (*app.Runner, *fake.City, app.Report) {
	t.Helper()
	happy.once.Do(func() {
		happy.r, happy.city = setup(t, "30s")
		happy.rep, happy.err = happy.r.Run(context.Background())
		happy.city.Wait()
	})
	if happy.err != nil {
		t.Fatal(happy.err)
	}
	return happy.r, happy.city, happy.rep
}

func TestEveryOrderIsTakenThroughItsWholeLife(t *testing.T) {
	r, city, rep := happyRun(t)
	n := len(r.Plan.Orders)
	for _, stage := range []string{"placed", "accepted", "offered", "picked_up", "delivered"} {
		if rep.Stages[stage] != n {
			t.Errorf("%d orders reached %s, want all %d", rep.Stages[stage], stage, n)
		}
		if city.Counts[stage] != n {
			t.Errorf("the metrics counted %d orders at %s, want %d", city.Counts[stage], stage, n)
		}
	}
	for id, state := range city.States() {
		if state != "delivered" {
			t.Errorf("order %s ended %s", id, state)
		}
	}
	if rep.FailureCount != 0 || rep.Unfinished != 0 || rep.Never != 0 {
		t.Errorf("failures %d, unfinished %d, never offered %d", rep.FailureCount, rep.Unfinished, rep.Never)
	}
	if rep.Within != n || city.FirstOffs["within"] != n {
		t.Errorf("%d first offers within the target (%d in the metrics), want %d", rep.Within, city.FirstOffs["within"], n)
	}
	if problems := rep.Verify(r.Scenario.Checks); len(problems) > 0 {
		t.Errorf("the run should pass: %v", problems)
	}
	if got := rep.Answers["accept"] + rep.Answers["reject"] + rep.Answers["ignore"]; got < n {
		t.Errorf("%d answers for %d orders", got, n)
	}
}

func TestCouriersKeepReportingAndMove(t *testing.T) {
	r, city, _ := happyRun(t)
	if len(city.Reports) < 3 {
		t.Fatalf("positions reported %d times", len(city.Reports))
	}
	first, last := city.Reports[0], city.Reports[len(city.Reports)-1]
	if len(first) != len(r.Plan.Couriers) {
		t.Errorf("%d positions in a report, want one per courier (%d)", len(first), len(r.Plan.Couriers))
	}
	moved := 0
	for i := range first {
		if first[i].CourierID != last[i].CourierID {
			t.Fatal("reports are not in the same order")
		}
		if domain.DistanceM(first[i].At, last[i].At) > 100 {
			moved++
		}
	}
	if moved == 0 {
		t.Error("no courier moved: deliveries are not ridden")
	}
}

func TestALateFirstOfferFailsTheCheck(t *testing.T) {
	r, city := setup(t, "1ms") // dispatch takes 20 ms, so every first offer is late
	city.OfferDelay = 20 * time.Millisecond
	rep, err := r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	city.Wait()
	if rep.Late != len(r.Plan.Orders) || rep.Within != 0 {
		t.Errorf("late %d within %d of %d", rep.Late, rep.Within, len(r.Plan.Orders))
	}
	problems := rep.Verify(r.Scenario.Checks)
	if len(problems) != 1 || !strings.Contains(problems[0], "first offer within 1ms") {
		t.Errorf("problems %v", problems)
	}
}

func TestAFailedCallIsCountedAndFailsTheRun(t *testing.T) {
	r, city := setup(t, "30s")
	city.FailPlace = 2
	rep, err := r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	city.Wait()
	if rep.FailureCount != 1 || city.Failures != 1 {
		t.Errorf("%d failures (%d in the metrics), want 1", rep.FailureCount, city.Failures)
	}
	if rep.Stages["placed"] != len(r.Plan.Orders)-1 {
		t.Errorf("%d orders placed of %d with one refused", rep.Stages["placed"], len(r.Plan.Orders))
	}
	if problems := rep.Verify(r.Scenario.Checks); len(problems) == 0 || !strings.Contains(problems[0], "failed") {
		t.Errorf("problems %v", problems)
	}
}

func TestTooFewOrdersForTheTargetFails(t *testing.T) {
	rep := app.Report{Stages: map[string]int{"accepted": 50, "delivered": 50}, Within: 50}
	problems := rep.Verify(domain.Checks{MinOrders: 150})
	if len(problems) != 1 || !strings.Contains(problems[0], "at least 150") {
		t.Errorf("problems %v", problems)
	}
}

func TestAnOrderNobodyOffersCountsAsNever(t *testing.T) {
	rep := app.Report{Stages: map[string]int{"accepted": 100, "delivered": 99}, Within: 98, Late: 1, Never: 1}
	problems := rep.Verify(domain.Checks{FirstOfferWithin: domain.Duration(30 * time.Second), FirstOfferShare: 0.99})
	if len(problems) != 1 || !strings.Contains(problems[0], "98.00%") {
		t.Errorf("problems %v", problems)
	}
}

func TestOrdersLeftInFlightAreCancelledSoTheyDoNotLeakIntoTheNextRun(t *testing.T) {
	r, city := setup(t, "30s")
	r.Drain = 0 // the run stops as the last order is placed: some are still in flight
	rep, err := r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	city.Wait()
	if rep.Unfinished == 0 {
		t.Fatal("the test needs orders still in flight when the run stops")
	}
	for id, state := range city.States() {
		if state != "delivered" && state != "cancelled" {
			t.Errorf("order %s was left %s: it would keep competing for couriers", id, state)
		}
	}
}
