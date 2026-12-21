// Package domain holds what city-sim decides without touching anything: what a scenario
// declares, and the plan of actions the same seed always produces.
package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Duration is a time.Duration written as text in a scenario ("2h30m").
type Duration time.Duration

// UnmarshalJSON reads a duration such as "30s" or "2h30m".
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("a duration is text such as \"2h30m\": %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("duration %q: %w", s, err)
	}
	*d = Duration(v)
	return nil
}

// MarshalJSON writes the duration as text.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

// Std returns the standard library duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

// DemandPoint says how busy the city is at a moment of the scenario: Level is a share of the
// city's peak (1 is the busiest minute of the company's day), and the curve is straight lines
// between points.
type DemandPoint struct {
	At    Duration `json:"at"`
	Level float64  `json:"level"`
}

// Checks are what a run must show to count as a pass. Every field is optional.
type Checks struct {
	// FirstOfferWithin and FirstOfferShare: at least this share of accepted orders gets its first
	// courier offer within this time of the shop's accept, measured on the bus.
	FirstOfferWithin Duration `json:"first_offer_within"`
	FirstOfferShare  float64  `json:"first_offer_share"`
	// MinOrders is how many orders the run must accept for the share above to mean anything:
	// with fewer than 1/(1-share) orders, one late order already breaks the target.
	MinOrders int `json:"min_orders"`
}

// Scenario is one simulated evening, as written in services/city-sim/scenarios/<name>.json.
type Scenario struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	City        string        `json:"city"`
	Seed        int64         `json:"seed"`
	Duration    Duration      `json:"duration"` // simulated time
	Scale       float64       `json:"scale"`    // share of the company's volume: 0.05 is 1/20
	Speed       float64       `json:"speed"`    // simulated seconds per wall-clock second
	Demand      []DemandPoint `json:"demand"`
	Checks      Checks        `json:"checks"`
}

// ErrInvalidScenario wraps everything that is wrong with a scenario.
var ErrInvalidScenario = errors.New("invalid scenario")

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,40}$`)

// ParseScenario reads and validates a scenario. Unknown fields are an error, so a misspelt
// setting cannot silently fall back to a default.
func ParseScenario(data []byte) (Scenario, error) {
	var s Scenario
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Scenario{}, fmt.Errorf("%w: %w", ErrInvalidScenario, err)
	}
	if err := s.Validate(); err != nil {
		return Scenario{}, err
	}
	return s, nil
}

// Validate lists everything wrong with the scenario at once.
func (s Scenario) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if !nameRe.MatchString(s.Name) {
		bad("name %q: lowercase letters, digits and dashes, starting with a letter", s.Name)
	}
	if _, ok := Cities[s.City]; !ok {
		bad("city %q is not one the simulator knows (%v)", s.City, CityNames())
	}
	if s.Seed == 0 {
		bad("seed must be declared and not zero: it is what makes the evening replayable")
	}
	if d := s.Duration.Std(); d < 5*time.Minute || d > 24*time.Hour {
		bad("duration %s: between 5m and 24h of simulated time", d)
	}
	if s.Scale <= 0 || s.Scale > 1 {
		bad("scale %v: a share of company volume, above 0 and at most 1 (0.05 is 1/20)", s.Scale)
	}
	if s.Speed < 1 || s.Speed > 1000 {
		bad("speed %v: between 1 and 1000 simulated seconds per second", s.Speed)
	}
	errs = append(errs, s.validateDemand()...)
	errs = append(errs, s.validateChecks()...)
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrInvalidScenario, errors.Join(errs...))
}

func (s Scenario) validateDemand() []error {
	var errs []error
	if len(s.Demand) < 2 {
		return []error{errors.New("demand needs at least two points: the curve is straight lines between them")}
	}
	if s.Demand[0].At != 0 {
		errs = append(errs, errors.New("demand must start at 0s"))
	}
	for i, p := range s.Demand {
		if p.Level < 0 || p.Level > 1.5 {
			errs = append(errs, fmt.Errorf("demand[%d]: level %v is a share of the peak, between 0 and 1.5", i, p.Level))
		}
		if i > 0 && p.At <= s.Demand[i-1].At {
			errs = append(errs, fmt.Errorf("demand[%d]: points must be in strictly increasing time", i))
		}
	}
	if last := s.Demand[len(s.Demand)-1].At; last != s.Duration {
		errs = append(errs, fmt.Errorf("demand ends at %s but the scenario lasts %s", last.Std(), s.Duration.Std()))
	}
	if s.peakLevel() == 0 {
		errs = append(errs, errors.New("demand is zero everywhere: nothing would be ordered"))
	}
	return errs
}

func (s Scenario) validateChecks() []error {
	c := s.Checks
	var errs []error
	if c.FirstOfferWithin < 0 || c.FirstOfferShare < 0 || c.FirstOfferShare > 1 || c.MinOrders < 0 {
		errs = append(errs, errors.New("checks: negative values, or a share above 1"))
	}
	if (c.FirstOfferWithin == 0) != (c.FirstOfferShare == 0) {
		errs = append(errs, errors.New("checks: first_offer_within and first_offer_share go together"))
	}
	if c.FirstOfferShare > 0 && c.MinOrders > 0 && float64(c.MinOrders)*(1-c.FirstOfferShare) < 1 {
		errs = append(errs, fmt.Errorf("checks: with %d orders a single late one is already %.2f%%, too few to tell %.0f%% apart",
			c.MinOrders, 100/float64(c.MinOrders), c.FirstOfferShare*100))
	}
	return errs
}

func (s Scenario) peakLevel() float64 {
	var m float64
	for _, p := range s.Demand {
		m = max(m, p.Level)
	}
	return m
}

// LevelAt is the demand level at a simulated offset.
func (s Scenario) LevelAt(at time.Duration) float64 {
	d := s.Demand
	for i := 1; i < len(d); i++ {
		if at <= d[i].At.Std() {
			a, b := d[i-1], d[i]
			span := float64(b.At - a.At)
			return a.Level + (b.Level-a.Level)*float64(at-a.At.Std())/span
		}
	}
	return d[len(d)-1].Level
}

// WallClock is how long a run takes in real time.
func (s Scenario) WallClock() time.Duration {
	return time.Duration(float64(s.Duration) / s.Speed)
}
