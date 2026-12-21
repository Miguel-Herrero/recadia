// Package app plays a plan against the real services.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

// Services are the systems a run plays against.
type Services struct {
	Orders   ports.Orders
	Fleet    ports.Fleet
	Dispatch ports.Dispatch
	Feed     ports.OfferFeed
	Metrics  ports.Metrics
	Log      *slog.Logger
}

// Runner plays one scenario.
type Runner struct {
	Services
	Scenario domain.Scenario
	Plan     domain.Plan
	RunID    string
	// ReportEvery is how often every courier's phone reports its position. It is real time: the
	// courier-location service forgets a position after 30 seconds, however fast the evening is.
	ReportEvery time.Duration
	// Drain is how long, after the last order is placed, the run waits for the orders in flight.
	Drain time.Duration
}

// DefaultDrain is enough for an order placed at the very end to be offered, picked up and
// delivered: half an hour of simulated time, and half a minute for the services.
func DefaultDrain(s domain.Scenario) time.Duration {
	return domain.WallTime(30*time.Minute, s.Speed) + 30*time.Second
}

// defaultFirstOfferTarget is the dispatch objective of docs/company/targets.md. It is what
// the first-offer counter judges against when a scenario declares no other.
const defaultFirstOfferTarget = 30 * time.Second

// Report is what a run did, counted from the simulator's side.
type Report struct {
	RunID      string
	Scenario   string
	Seed       int64
	PlanDigest string
	Stages     map[string]int // placed, accepted, offered, picked_up, delivered
	Answers    map[string]int // accept, reject, ignore
	Within     int
	Late       int
	Never      int
	Latencies  []time.Duration // accept to first offer on the bus, sorted
	Failures   []string        // first few; FailureCount has them all
	// FailureCount is every call that did not work.
	FailureCount int
	// Unfinished is how many accepted orders had not been delivered when the run stopped waiting.
	Unfinished int
}

// Percentile is the q-th quantile (0 to 1) of the time from accept to first offer.
func (r Report) Percentile(q float64) time.Duration {
	if len(r.Latencies) == 0 {
		return 0
	}
	return r.Latencies[min(len(r.Latencies)-1, int(q*float64(len(r.Latencies))))]
}

// Verify returns what is wrong with a run: calls that failed, and the scenario's checks.
func (r Report) Verify(c domain.Checks) []string {
	var out []string
	if r.FailureCount > 0 {
		out = append(out, fmt.Sprintf("%d calls to the services failed", r.FailureCount))
	}
	accepted := r.Stages["accepted"]
	if accepted > 0 && r.Stages["delivered"] == 0 {
		out = append(out, "no order was delivered: the evening did not go through the whole life of an order")
	}
	if c.MinOrders > 0 && accepted < c.MinOrders {
		out = append(out, fmt.Sprintf("%d orders were accepted, the scenario needs at least %d for its checks to mean anything", accepted, c.MinOrders))
	}
	if c.FirstOfferShare > 0 && accepted > 0 {
		if got := float64(r.Within) / float64(accepted); got < c.FirstOfferShare {
			out = append(out, fmt.Sprintf("%.2f%% of accepted orders got a first offer within %s, want at least %.0f%%",
				got*100, c.FirstOfferWithin.Std(), c.FirstOfferShare*100))
		}
	}
	return out
}

// Lines is the report as text, ending with one line of JSON that scripts read: "SUMMARY {...}".
func (r Report) Lines(c domain.Checks) []string {
	rd := func(d time.Duration) time.Duration { return d.Round(time.Millisecond) }
	out := []string{
		fmt.Sprintf("run %s of %s (seed %d, plan %s)", r.RunID, r.Scenario, r.Seed, r.PlanDigest),
		fmt.Sprintf("orders: %d placed, %d accepted, %d offered, %d picked up, %d delivered, %d not delivered",
			r.Stages["placed"], r.Stages["accepted"], r.Stages["offered"], r.Stages["picked_up"], r.Stages["delivered"], r.Unfinished),
		fmt.Sprintf("couriers' answers: %d accepted, %d rejected, %d left to expire", r.Answers["accept"], r.Answers["reject"], r.Answers["ignore"]),
		fmt.Sprintf("first offer on the bus after the shop's accept: %d within the target, %d later, %d never; p50 %s, p95 %s, p99 %s, max %s",
			r.Within, r.Late, r.Never, rd(r.Percentile(0.5)), rd(r.Percentile(0.95)), rd(r.Percentile(0.99)), rd(r.Percentile(1))),
	}
	if accepted := r.Stages["accepted"]; c.FirstOfferShare > 0 && accepted > 0 {
		out = append(out, fmt.Sprintf("%.2f%% of accepted orders got a first offer within %s (want %.0f%%)",
			float64(r.Within)/float64(accepted)*100, c.FirstOfferWithin.Std(), c.FirstOfferShare*100))
	}
	for _, f := range r.Failures {
		out = append(out, "call failed: "+f)
	}
	b, _ := json.Marshal(map[string]any{
		"run": r.RunID, "scenario": r.Scenario, "seed": r.Seed, "plan_digest": r.PlanDigest,
		"orders": r.Stages, "answers": r.Answers, "first_offer": map[string]int{"within": r.Within, "late": r.Late, "never": r.Never},
		"failures": r.FailureCount,
	})
	return append(out, "SUMMARY "+string(b))
}

type orderState struct {
	plan       domain.PlannedOrder
	id         string
	acceptSent time.Time // just before the accept request left: the clock the 30 seconds run on
	acceptDone time.Time
	offers     int
	first      time.Time
	assigned   chan string // the courier that took it
	delivered  bool
}

type courier struct {
	plan domain.PlannedCourier
	leg  domain.Leg
}

type run struct {
	*Runner
	start    time.Time
	target   time.Duration
	wg       sync.WaitGroup
	mu       sync.Mutex
	closed   bool
	byID     map[string]*orderState // service order id -> state
	couriers map[string]*courier
	rep      Report
}

// Run plays the plan and reports what happened. It returns an error only when the run could
// not be played at all; what the run found wrong is in Report.Verify.
func (r *Runner) Run(ctx context.Context) (Report, error) {
	target := r.Scenario.Checks.FirstOfferWithin.Std()
	if target == 0 {
		target = defaultFirstOfferTarget
	}
	st := &run{
		Runner: r, start: time.Now(), target: target,
		byID: map[string]*orderState{}, couriers: map[string]*courier{},
		rep: Report{
			RunID: r.RunID, Scenario: r.Scenario.Name, Seed: r.Plan.Seed, PlanDigest: r.Plan.Digest(),
			Stages: map[string]int{}, Answers: map[string]int{},
		},
	}
	for _, c := range r.Plan.Couriers {
		st.couriers[c.ID] = &courier{plan: c, leg: domain.Leg{From: c.Start, To: c.Start}}
	}

	feedCtx, stopFeed := context.WithCancel(ctx)
	defer stopFeed()
	if err := r.Feed.Subscribe(feedCtx, st.onOffer); err != nil {
		return Report{}, fmt.Errorf("follow offers on the bus: %w", err)
	}
	// The first report must work: with nobody reachable there is nothing to simulate.
	if err := st.report(ctx); err != nil {
		return Report{}, fmt.Errorf("report couriers' positions: %w", err)
	}
	reportCtx, stopReports := context.WithCancel(ctx)
	st.wg.Go(func() { st.reportLoop(reportCtx) })

	// Orders in flight stop being waited for Drain after the last one is placed.
	runCtx, stopRun := context.WithTimeout(ctx, domain.WallTime(r.Scenario.Duration.Std(), r.Scenario.Speed)+r.Drain)
	defer stopRun()
	var orders sync.WaitGroup
	for _, o := range r.Plan.Orders {
		orders.Go(func() { st.playOrder(runCtx, o) })
	}
	orders.Wait()
	stopReports()
	stopRun()
	st.mu.Lock()
	st.closed = true // no new answers: the run is over
	st.mu.Unlock()
	stopFeed()
	st.wg.Wait()
	st.cancelUnfinished(ctx)

	return st.finish(), nil
}

// cancelUnfinished cancels the orders still in flight when the run stops waiting. An order left
// open would keep being offered to couriers and compete with the orders of the next run.
func (s *run) cancelUnfinished(parent context.Context) {
	s.mu.Lock()
	var ids []string
	for id, o := range s.byID {
		if !o.delivered {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	sort.Strings(ids)
	// Not tied to the run's cancellation: the run is already over.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 30*time.Second)
	defer cancel()
	for _, id := range ids {
		if err := s.Orders.Transition(ctx, id, "cancelled"); err != nil {
			s.Log.Warn("could not cancel an unfinished order", "order_id", id, "error", err)
		}
	}
}

func (s *run) finish() Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.byID {
		if o.acceptDone.IsZero() {
			continue
		}
		if o.offers == 0 {
			s.rep.Never++
			s.Metrics.FirstOffer("never", 0)
		}
	}
	s.rep.Unfinished = s.rep.Stages["accepted"] - s.rep.Stages["delivered"]
	sort.Slice(s.rep.Latencies, func(i, j int) bool { return s.rep.Latencies[i] < s.rep.Latencies[j] })
	return s.rep
}

func (s *run) count(stage string) {
	s.mu.Lock()
	s.rep.Stages[stage]++
	s.mu.Unlock()
	s.Metrics.Order(stage)
}

func (s *run) fail(what string, err error) {
	s.Metrics.Failure(what)
	s.Log.Warn("call failed", "what", what, "error", err)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rep.FailureCount++
	if len(s.rep.Failures) < 10 {
		s.rep.Failures = append(s.rep.Failures, fmt.Sprintf("%s: %v", what, err))
	}
}

func (s *run) wall(sim time.Duration) time.Duration { return domain.WallTime(sim, s.Scenario.Speed) }

// playOrder takes one order through its life: placed, accepted by the shop, offered (see onOffer),
// taken by a courier, picked up, delivered.
func (s *run) playOrder(ctx context.Context, p domain.PlannedOrder) {
	if !sleepUntil(ctx, s.start.Add(s.wall(p.At))) {
		return
	}
	id, err := s.Orders.Place(ctx, p, s.RunID+"-"+p.Ref)
	if err != nil {
		if ctx.Err() == nil {
			s.fail("place order", err)
		}
		return
	}
	s.count("placed")
	o := &orderState{plan: p, id: id, assigned: make(chan string, 1)}
	s.mu.Lock()
	s.byID[id] = o
	s.mu.Unlock()

	if !sleep(ctx, s.wall(p.AcceptAfter)) {
		return
	}
	// The clock for the first offer starts as the request leaves, so it is never later than the
	// accept, and the offer cannot seem to come before it.
	s.mu.Lock()
	o.acceptSent = time.Now()
	s.mu.Unlock()
	if err := s.Orders.Transition(ctx, id, "accepted"); err != nil {
		if ctx.Err() == nil {
			s.fail("accept order", err)
		}
		return
	}
	s.mu.Lock()
	o.acceptDone = time.Now()
	s.mu.Unlock()
	s.count("accepted")

	var courierID string
	select {
	case courierID = <-o.assigned:
	case <-ctx.Done():
		return
	}
	s.deliver(ctx, o, s.couriers[courierID])
}

// deliver is a courier taking an order from the shop to the customer.
func (s *run) deliver(ctx context.Context, o *orderState, c *courier) {
	step := func(to string) bool {
		if err := s.Orders.Transition(ctx, o.id, to); err != nil {
			if ctx.Err() == nil {
				s.fail("order "+to, err)
			}
			return false
		}
		return true
	}
	if !step("preparing") {
		return
	}
	if !sleep(ctx, s.ride(c, o.plan.Pickup)) {
		return
	}
	// The courier waits for the kitchen if it got there first.
	if !sleepUntil(ctx, o.acceptDone.Add(s.wall(o.plan.Prep))) || !step("picked_up") {
		return
	}
	s.count("picked_up")
	if !sleep(ctx, s.ride(c, o.plan.Dropoff)) || !step("delivered") {
		return
	}
	s.mu.Lock()
	o.delivered = true
	s.mu.Unlock()
	s.count("delivered")
}

// ride starts a courier riding to a place and returns how long it takes.
func (s *run) ride(c *courier, to domain.Point) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	from := c.leg.At(now)
	c.leg = domain.Leg{From: from, To: to, Start: now, Duration: domain.RideTime(from, to, c.plan.SpeedMS, s.Scenario.Speed)}
	return c.leg.Duration
}

// onOffer is dispatch announcing an offer on the bus. The first one for an order is what the
// first-offer target is judged on; every one is answered by a courier as the plan says.
func (s *run) onOffer(of ports.Offer) {
	s.mu.Lock()
	o := s.byID[of.OrderID]
	if s.closed || o == nil || o.acceptSent.IsZero() {
		s.mu.Unlock()
		return // an order of another run, or of nobody we play
	}
	n := o.offers
	o.offers++
	var after time.Duration
	if n == 0 {
		o.first = of.SeenAt
		after = max(0, of.SeenAt.Sub(o.acceptSent))
		s.rep.Latencies = append(s.rep.Latencies, after)
		if after <= s.target {
			s.rep.Within++
		} else {
			s.rep.Late++
		}
	}
	s.mu.Unlock()
	if n == 0 {
		s.count("offered")
		result := "within"
		if after > s.target {
			result = "late"
		}
		s.Metrics.FirstOffer(result, after)
	}
	s.wg.Go(func() { s.answer(of, o, n) })
}

// answer is a courier's reaction to the n-th offer an order got, as the plan says.
func (s *run) answer(of ports.Offer, o *orderState, n int) {
	a := o.plan.Answers[n%len(o.plan.Answers)]
	// The reaction takes real time: offers expire in real time.
	time.Sleep(a.After)
	verdict := a.Verdict
	if s.couriers[of.CourierID] == nil {
		s.fail("offer", fmt.Errorf("order %s was offered to courier %s, who is not in this run", of.OrderID, of.CourierID))
		verdict = domain.Ignore
	}
	s.mu.Lock()
	s.rep.Answers[string(verdict)]++
	s.mu.Unlock()
	s.Metrics.Answer(verdict)
	if verdict == domain.Ignore {
		return
	}
	// Not tied to the run: an answer on its way is let finish, and the clients have their own timeouts.
	cctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := s.Dispatch.Respond(cctx, of.ID, of.CourierID, verdict == domain.Accept)
	if err != nil {
		s.fail("answer offer", err)
		return
	}
	if verdict == domain.Accept && out == ports.Taken {
		select {
		case o.assigned <- of.CourierID:
		default:
		}
	}
}

// report sends every courier's position, now.
func (s *run) report(ctx context.Context) error {
	now := time.Now()
	s.mu.Lock()
	ps := make([]ports.Position, 0, len(s.couriers))
	for _, c := range s.couriers {
		ps = append(ps, ports.Position{CourierID: c.plan.ID, At: c.leg.At(now), RecordedAt: now.UTC()})
	}
	s.mu.Unlock()
	sort.Slice(ps, func(i, j int) bool { return ps[i].CourierID < ps[j].CourierID })
	return s.Fleet.Report(ctx, ps)
}

func (s *run) reportLoop(ctx context.Context) {
	t := time.NewTicker(s.ReportEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.report(ctx); err != nil && ctx.Err() == nil {
				s.fail("report positions", err)
			}
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func sleepUntil(ctx context.Context, at time.Time) bool { return sleep(ctx, time.Until(at)) }
