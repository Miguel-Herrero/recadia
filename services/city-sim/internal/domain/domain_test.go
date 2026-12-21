package domain_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
)

const valid = `{
  "name": "test-evening", "description": "d", "city": "madrid", "seed": 42, "duration": "1h",
  "scale": 0.05, "speed": 60,
  "demand": [{"at": "0s", "level": 0.2}, {"at": "30m", "level": 1}, {"at": "1h", "level": 0.2}],
  "checks": {"first_offer_within": "30s", "first_offer_share": 0.99, "min_orders": 150}
}`

func scenario(t *testing.T, mutate func(string) string) (domain.Scenario, error) {
	t.Helper()
	return domain.ParseScenario([]byte(mutate(valid)))
}

func TestShippedScenariosAreValid(t *testing.T) {
	files, err := filepath.Glob("../../scenarios/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no scenarios found: %v", err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // paths from a glob of the repository's scenarios
		if err != nil {
			t.Fatal(err)
		}
		s, err := domain.ParseScenario(data)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if filepath.Base(f) != s.Name+".json" {
			t.Errorf("%s declares the name %q", f, s.Name)
		}
		if _, err := domain.NewPlan(s); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestDinnerPeakIsOneCityAtOneTwentieth(t *testing.T) {
	data, err := os.ReadFile("../../scenarios/dinner-peak.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := domain.ParseScenario(data)
	if err != nil {
		t.Fatal(err)
	}
	if s.Scale != 0.05 || s.City == "" {
		t.Errorf("scale %v in %q, want 1/20 in one city", s.Scale, s.City)
	}
	if s.Checks.FirstOfferShare != 0.99 || s.Checks.FirstOfferWithin.Std() != 30*time.Second {
		t.Errorf("the dispatch target is not declared as 99%% within 30s: %+v", s.Checks)
	}
	p, err := domain.NewPlan(s)
	if err != nil {
		t.Fatal(err)
	}
	// Enough orders that one late one is under 1%, or the target could not be told apart.
	if len(p.Orders) < 100 {
		t.Errorf("%d orders planned: too few to tell 99%% from 100%%", len(p.Orders))
	}
}

func TestInvalidScenarios(t *testing.T) {
	cases := map[string]struct {
		mutate func(string) string
		want   string
	}{
		"unknown field": {func(s string) string { return strings.Replace(s, `"speed"`, `"sped"`, 1) }, "unknown field"},
		"unknown city":  {func(s string) string { return strings.Replace(s, `"madrid"`, `"gotham"`, 1) }, "gotham"},
		"no seed":       {func(s string) string { return strings.Replace(s, `"seed": 42,`, "", 1) }, "seed"},
		"bad duration":  {func(s string) string { return strings.Replace(s, `"1h"`, `"soon"`, 1) }, "duration"},
		"scale above 1": {func(s string) string { return strings.Replace(s, `0.05`, `5`, 1) }, "scale"},
		"speed zero":    {func(s string) string { return strings.Replace(s, `"speed": 60`, `"speed": 0`, 1) }, "speed"},
		"curve ends early": {func(s string) string {
			return strings.Replace(s, `{"at": "1h", "level": 0.2}`, `{"at": "50m", "level": 0.2}`, 1)
		}, "lasts"},
		"curve out of order": {func(s string) string { return strings.Replace(s, `"30m"`, `"2h"`, 1) }, "increasing"},
		"nothing ordered": {func(s string) string {
			return strings.NewReplacer(`"level": 1`, `"level": 0`, `"level": 0.2`, `"level": 0`).Replace(s)
		}, "zero"},
		"share without time":  {func(s string) string { return strings.Replace(s, `"first_offer_within": "30s", `, "", 1) }, "go together"},
		"too few for 99%":     {func(s string) string { return strings.Replace(s, `"min_orders": 150`, `"min_orders": 40`, 1) }, "too few"},
		"name not a filename": {func(s string) string { return strings.Replace(s, `test-evening`, `Test Evening`, 1) }, "name"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := scenario(t, c.mutate)
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

func TestValidScenario(t *testing.T) {
	s, err := scenario(t, func(s string) string { return s })
	if err != nil {
		t.Fatal(err)
	}
	if got := s.WallClock(); got != time.Minute {
		t.Errorf("an hour at 60x takes %s, want 1m", got)
	}
	if got := s.LevelAt(15 * time.Minute); got < 0.59 || got > 0.61 {
		t.Errorf("halfway up the curve the level is %v, want 0.6", got)
	}
}

func plan(t *testing.T, seed int64) domain.Plan {
	t.Helper()
	s, err := scenario(t, func(s string) string { return s })
	if err != nil {
		t.Fatal(err)
	}
	s.Seed = seed
	p, err := domain.NewPlan(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSameSeedSamePlan(t *testing.T) {
	a, b := plan(t, 42), plan(t, 42)
	if !reflect.DeepEqual(a, b) || !slices.Equal(a.Lines(), b.Lines()) || a.Digest() != b.Digest() {
		t.Fatal("two plans of the same seed differ")
	}
	if len(a.Orders) == 0 || len(a.Couriers) != 56 {
		t.Fatalf("%d orders and %d couriers: the plan is empty or the fleet is not 1/20 of Madrid's", len(a.Orders), len(a.Couriers))
	}
}

func TestDifferentSeedDifferentPlan(t *testing.T) {
	a, b := plan(t, 42), plan(t, 43)
	if a.Digest() == b.Digest() || slices.Equal(a.Lines(), b.Lines()) {
		t.Fatal("two seeds gave the same plan")
	}
}

func TestPlanFollowsTheDemandCurve(t *testing.T) {
	p := plan(t, 42)
	var edges, middle int
	for _, o := range p.Orders {
		switch {
		case o.At < 15*time.Minute || o.At >= 45*time.Minute:
			edges++
		default:
			middle++
		}
	}
	// The middle half hour is at 0.6 to 1.0 of the peak, the rest at 0.2 to 0.6: more than twice the orders.
	if middle < edges {
		t.Errorf("%d orders in the busy half hour, %d in the other half: demand does not follow the curve", middle, edges)
	}
}

func TestPlanIsInTimeOrderAndComplete(t *testing.T) {
	p := plan(t, 42)
	lines := p.Lines()
	if want := len(p.Couriers) + 2*len(p.Orders); len(lines) != want {
		t.Fatalf("%d lines, want %d", len(lines), want)
	}
	if !slices.IsSorted(lines[len(p.Couriers):]) {
		t.Error("planned actions are not in time order")
	}
	seen := map[string]bool{}
	for _, o := range p.Orders {
		if seen[o.Ref] {
			t.Errorf("order %s planned twice", o.Ref)
		}
		seen[o.Ref] = true
		if o.At <= 0 || o.At >= time.Hour || len(o.Answers) == 0 || o.AcceptAfter <= 0 || o.Prep <= 0 {
			t.Errorf("order %+v is not plausible", o)
		}
	}
}

func TestPlanDoesNotDependOnTheSpeed(t *testing.T) {
	// Speed changes how long a run takes, not what happens in it.
	a := plan(t, 42)
	s, _ := scenario(t, func(s string) string { return strings.Replace(s, `"speed": 60`, `"speed": 600`, 1) })
	b, err := domain.NewPlan(s)
	if err != nil {
		t.Fatal(err)
	}
	if a.Digest() != b.Digest() {
		t.Error("the plan changed with the speed")
	}
}

func TestRides(t *testing.T) {
	a := domain.Point{Lat: 40.4168, Lng: -3.7038}
	b := domain.Offset(a, 1000, 0)
	if d := domain.DistanceM(a, b); d < 999 || d > 1001 {
		t.Errorf("distance %v, want 1000", d)
	}
	// 1 km at 5 m/s is 200 s, played at 20x it is 10 s.
	d := domain.RideTime(a, b, 5, 20)
	if d < 9990*time.Millisecond || d > 10010*time.Millisecond {
		t.Errorf("ride time %s, want 10s", d)
	}
	start := time.Now()
	leg := domain.Leg{From: a, To: b, Start: start, Duration: d}
	if got := leg.At(start); got != a {
		t.Errorf("at the start: %v", got)
	}
	if got := leg.At(start.Add(d * 2)); got != b {
		t.Errorf("after the end: %v", got)
	}
	if mid := leg.At(start.Add(d / 2)); domain.DistanceM(a, mid) < 490 || domain.DistanceM(a, mid) > 510 {
		t.Errorf("halfway is %vm along", domain.DistanceM(a, mid))
	}
}
