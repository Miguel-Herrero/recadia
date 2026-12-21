package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
	"time"
)

// Point is a place on the map.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// City is where a scenario happens, with the company-scale figures of docs/company/targets.md
// divided by its eight cities: 400 orders a minute at the peak and 9,000 couriers online.
type City struct {
	Center           Point
	RadiusM          float64 // couriers and shops are placed within this distance of the centre
	PeakOrdersPerMin float64
	Couriers         int
	Shops            int
}

// Cities the simulator knows.
var Cities = map[string]City{
	"madrid":    {Center: Point{40.4168, -3.7038}, RadiusM: 2000, PeakOrdersPerMin: 50, Couriers: 1125, Shops: 1500},
	"barcelona": {Center: Point{41.3874, 2.1686}, RadiusM: 2000, PeakOrdersPerMin: 50, Couriers: 1125, Shops: 1500},
	"lisbon":    {Center: Point{38.7223, -9.1393}, RadiusM: 2000, PeakOrdersPerMin: 50, Couriers: 1125, Shops: 1500},
}

// CityNames lists the known cities, sorted.
func CityNames() []string {
	names := make([]string, 0, len(Cities))
	for n := range Cities {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Verdict is what a courier does with an offer.
type Verdict string

// What a courier can do with an offer.
const (
	Accept Verdict = "accept"
	Reject Verdict = "reject"
	Ignore Verdict = "ignore" // lets the offer expire
)

// Answer is how a courier reacts to the n-th offer an order gets.
type Answer struct {
	Verdict Verdict
	// After is how long the courier takes to answer, in real time: offers expire in real time,
	// however fast the evening is played.
	After time.Duration
}

// PlannedCourier is a courier online for the whole scenario, who rides in straight lines.
type PlannedCourier struct {
	ID      string
	Start   Point
	SpeedMS float64 // metres per simulated second
}

// PlannedOrder is a customer's order and how everybody around it will behave.
type PlannedOrder struct {
	Ref        string
	At         time.Duration // simulated time since the start: when the customer places it
	ShopID     string
	CustomerID string
	Pickup     Point
	Dropoff    Point
	// AcceptAfter is how long the shop takes to accept, Prep how long it then takes to have the
	// food ready; both in simulated time.
	AcceptAfter time.Duration
	Prep        time.Duration
	// Answers[n % len(Answers)] is how the courier offered the order for the n-th time reacts.
	Answers []Answer
}

// Plan is everything a scenario decides before a single call is made. It depends on the
// scenario alone: running it twice gives the same plan, so two runs can be compared.
type Plan struct {
	Scenario string
	Seed     int64
	Couriers []PlannedCourier
	Orders   []PlannedOrder
}

const answersPerOrder = 8

// NewPlan draws the plan of a scenario from its seed. Every random choice is made in a fixed
// order from one generator, and nothing here reads the clock.
func NewPlan(s Scenario) (Plan, error) {
	if err := s.Validate(); err != nil {
		return Plan{}, err
	}
	city := Cities[s.City]
	seed := uint64(s.Seed)                                      //nolint:gosec // a seed is just bits
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)) //nolint:gosec // a seeded, replayable generator is the point: nothing here is secret
	p := Plan{Scenario: s.Name, Seed: s.Seed}

	for i := range max(1, int(math.Round(float64(city.Couriers)*s.Scale))) {
		p.Couriers = append(p.Couriers, PlannedCourier{
			ID:      fmt.Sprintf("sim-%s-c%03d", s.City, i+1),
			Start:   within(rng, city.Center, city.RadiusM),
			SpeedMS: 5 + 3*rng.Float64(), // a bicycle or a scooter in traffic: 18 to 29 km/h
		})
	}
	shops := make([]Point, max(5, int(math.Round(float64(city.Shops)*s.Scale))))
	for i := range shops {
		shops[i] = within(rng, city.Center, city.RadiusM*0.6)
	}

	// Orders arrive as a Poisson process whose rate follows the demand curve: draw arrivals at
	// the highest rate, and keep each with the probability level(t) / highest level.
	peak := s.peakLevel()
	ratePerSec := city.PeakOrdersPerMin * s.Scale * peak / 60
	var at time.Duration
	for {
		at += time.Duration(rng.ExpFloat64() / ratePerSec * float64(time.Second)).Round(time.Millisecond)
		if at >= s.Duration.Std() {
			break
		}
		if rng.Float64() >= s.LevelAt(at)/peak {
			continue
		}
		p.Orders = append(p.Orders, newOrder(rng, len(p.Orders)+1, at, shops, len(p.Couriers)))
	}
	return p, nil
}

func newOrder(rng *rand.Rand, n int, at time.Duration, shops []Point, couriers int) PlannedOrder {
	shop := rng.IntN(len(shops))
	o := PlannedOrder{
		Ref:         fmt.Sprintf("o%04d", n),
		At:          at,
		ShopID:      fmt.Sprintf("shop-%03d", shop+1),
		CustomerID:  fmt.Sprintf("customer-%04d", 1+rng.IntN(max(2000, couriers*20))),
		Pickup:      shops[shop],
		AcceptAfter: seconds(rng, 15, 90),
		Prep:        seconds(rng, 240, 540),
	}
	o.Dropoff = within(rng, o.Pickup, 400+1400*rng.Float64())
	for range answersPerOrder {
		a := Answer{Verdict: Accept, After: millis(rng, 300, 1500)}
		switch x := rng.Float64(); {
		case x < 0.15:
			a.Verdict = Ignore
		case x < 0.30:
			a.Verdict = Reject
		}
		o.Answers = append(o.Answers, a)
	}
	return o
}

// within draws a point uniformly in the disc of radius r metres around c.
func within(rng *rand.Rand, c Point, r float64) Point {
	d, bearing := r*math.Sqrt(rng.Float64()), 2*math.Pi*rng.Float64()
	return Offset(c, d*math.Cos(bearing), d*math.Sin(bearing))
}

func seconds(rng *rand.Rand, lo, hi float64) time.Duration {
	return time.Duration((lo + (hi-lo)*rng.Float64()) * float64(time.Second)).Round(time.Second)
}

func millis(rng *rand.Rand, lo, hi float64) time.Duration {
	return time.Duration((lo + (hi-lo)*rng.Float64()) * float64(time.Millisecond)).Round(time.Millisecond)
}

const metresPerDegree = 111_320.0

// Offset moves a point north and east by some metres.
func Offset(p Point, northM, eastM float64) Point {
	return Point{p.Lat + northM/metresPerDegree, p.Lng + eastM/(metresPerDegree*math.Cos(p.Lat*math.Pi/180))}
}

// DistanceM is the straight-line distance between two points, in metres.
func DistanceM(a, b Point) float64 {
	dN := (b.Lat - a.Lat) * metresPerDegree
	dE := (b.Lng - a.Lng) * metresPerDegree * math.Cos((a.Lat+b.Lat)/2*math.Pi/180)
	return math.Hypot(dN, dE)
}

// Lerp is the point a share f of the way from a to b.
func Lerp(a, b Point, f float64) Point {
	f = min(max(f, 0), 1)
	return Point{a.Lat + (b.Lat-a.Lat)*f, a.Lng + (b.Lng-a.Lng)*f}
}

// Lines is the plan as text, one planned action per line, in the order they happen. Two plans
// are the same plan when their lines are the same. Numbers are rounded so a last-bit difference
// in arithmetic between machines is not a different plan.
func (p Plan) Lines() []string {
	type row struct {
		at   time.Duration
		line string
	}
	var rows []row
	for _, c := range p.Couriers {
		rows = append(rows, row{0, fmt.Sprintf("+00:00:00.000 courier_online %s at %s speed %.2f m/s", c.ID, fmtPoint(c.Start), c.SpeedMS)})
	}
	for _, o := range p.Orders {
		rows = append(rows,
			row{o.At, fmt.Sprintf("%s order_placed %s shop %s customer %s from %s to %s", clock(o.At), o.Ref, o.ShopID, o.CustomerID, fmtPoint(o.Pickup), fmtPoint(o.Dropoff))},
			row{o.At + o.AcceptAfter, fmt.Sprintf("%s order_accepted %s prep %s answers %s", clock(o.At+o.AcceptAfter), o.Ref, o.Prep, fmtAnswers(o.Answers))},
		)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].at < rows[j].at })
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.line
	}
	return out
}

// Digest is a short fingerprint of the whole plan.
func (p Plan) Digest() string {
	sum := sha256.Sum256([]byte(strings.Join(p.Lines(), "\n")))
	return hex.EncodeToString(sum[:])[:16]
}

func fmtPoint(p Point) string { return fmt.Sprintf("%.5f,%.5f", p.Lat, p.Lng) }

func clock(d time.Duration) string {
	d = d.Round(time.Millisecond)
	return fmt.Sprintf("+%02d:%02d:%02d.%03d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60, d.Milliseconds()%1000)
}

func fmtAnswers(as []Answer) string {
	parts := make([]string, len(as))
	for i, a := range as {
		parts[i] = fmt.Sprintf("%s@%s", a.Verdict, a.After)
	}
	return strings.Join(parts, ",")
}
