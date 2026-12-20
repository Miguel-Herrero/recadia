// Command dispsim plays the city around dispatch for the acceptance evidence: a fleet of
// couriers that report their positions, shops that accept orders, and couriers that answer
// the offers. It judges dispatch from the outside, by what is announced on the event bus
// and what the orders service accepts, never from dispatch's own database or metrics.
//
//	dispsim -scenario load        -couriers 40 -duration 10m   99% of first offers within 30 s
//	dispsim -scenario retry                                    reject and expiry go to the next nearest
//	dispsim -scenario exclusive                                many orders, few couriers
//	dispsim -scenario idempotent                               the same event delivered again
//	dispsim -scenario nocouriers                               orders nobody can take
//
// Every scenario exits non-zero when what it checks fails.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

var (
	ordersURL   = flag.String("orders", "http://127.0.0.1:18081", "orders service")
	locationURL = flag.String("location", "http://127.0.0.1:18082", "courier-location service")
	dispatchURL = flag.String("dispatch", "http://127.0.0.1:18083", "dispatch service(s), comma separated; answers go to them in turn")
	natsURL     = flag.String("nats", "nats://127.0.0.1:4222", "NATS")
	scenario    = flag.String("scenario", "load", "load, retry, exclusive, idempotent or nocouriers")
	city        = flag.String("city", "madrid", "city of the orders")
	couriers    = flag.Int("couriers", 40, "load: couriers in the fleet")
	duration    = flag.Duration("duration", 10*time.Minute, "load: how long orders keep being accepted; nocouriers: how long to wait")
	orderEvery  = flag.Duration("order-every", 5*time.Second, "load: time between accepted orders")
	target      = flag.Duration("target", 30*time.Second, "load: first-offer target")
	share       = flag.Float64("share", 0.99, "load: share of orders that must be offered within the target")
	orders      = flag.Int("order-count", 60, "exclusive: orders accepted at the same moment")
	fleet       = flag.Int("fleet", 5, "exclusive: couriers")
	consumer    = flag.String("consumer", "", "cleanup: durable consumer of the ORDERS stream to delete")
)

// deleteConsumer removes the durable consumer an evidence run created, so runs leave nothing behind.
func deleteConsumer(ctx context.Context, nc *nats.Conn, name string) error {
	if name == "" {
		return errors.New("cleanup needs -consumer")
	}
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	if err := js.DeleteConsumer(ctx, "ORDERS", name); err != nil && !errors.Is(err, jetstream.ErrConsumerNotFound) {
		return fmt.Errorf("delete consumer %s: %w", name, err)
	}
	fmt.Println("deleted consumer", name)
	return nil
}

// madrid is where every pickup is, and where couriers are placed around.
var madrid = point{40.4168, -3.7038}

type point struct{ Lat, Lng float64 }

// north is metres north of madrid: 0.000009 degrees of latitude is about one metre.
func north(m float64) point { return point{madrid.Lat + m*0.000009, madrid.Lng} }

func main() { os.Exit(realMain()) }

func realMain() int {
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Println("FAIL:", err)
		return 1
	}
	return 0
}

func run(ctx context.Context) error {
	nc, err := nats.Connect(*natsURL, nats.Timeout(5*time.Second))
	if err != nil {
		return fmt.Errorf("connect NATS: %w", err)
	}
	defer nc.Close()
	if *scenario == "cleanup" {
		return deleteConsumer(ctx, nc, *consumer)
	}
	w := newWorld(ctx, nc)
	if err := w.listen(); err != nil {
		return err
	}
	switch *scenario {
	case "load":
		return w.load(ctx)
	case "retry":
		return w.retry(ctx)
	case "exclusive":
		return w.exclusive(ctx)
	case "idempotent":
		return w.idempotent(ctx)
	case "nocouriers":
		return w.noCouriers(ctx)
	default:
		return fmt.Errorf("unknown scenario %q", *scenario)
	}
}

// ---- the world: what the sim knows, from the bus and from its own calls ----

type offer struct {
	ID, Order, Courier string
	CreatedAt, Expires time.Time
	SeenAt             time.Time
}

// hold is what a courier is busy with, as the bus and the sim's answers show it.
type hold struct {
	offerID  string
	expires  time.Time
	assigned bool      // accepted: busy until delivered
	released time.Time // when the courier answered no, or the order was delivered
}

type world struct {
	ctx context.Context //nolint:containedctx // a simulation: one run, one context
	nc  *nats.Conn
	mu  sync.Mutex

	holds      map[string]*hold           // courier id -> what it holds
	offers     map[string][]offer         // order id -> offers, in order
	asked      map[string]map[string]bool // order id -> couriers asked
	assigned   map[string]string          // order id -> courier id, from dispatch.order.assigned.v1
	acceptedAt map[string]time.Time       // order id -> when the shop's accept returned
	positions  map[string]point           // courier id -> where
	violations []string
	onOffer    func(o offer)
	dispatches []string
	next       int
	client     *http.Client
}

func newWorld(ctx context.Context, nc *nats.Conn) *world {
	return &world{
		ctx: ctx, nc: nc, holds: map[string]*hold{}, offers: map[string][]offer{}, asked: map[string]map[string]bool{},
		assigned: map[string]string{}, acceptedAt: map[string]time.Time{}, positions: map[string]point{},
		dispatches: strings.Split(*dispatchURL, ","), client: &http.Client{Timeout: 10 * time.Second},
	}
}

type envelope struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Payload    json.RawMessage `json:"payload"`
}

type payload struct {
	OrderID   string    `json:"order_id"`
	CourierID string    `json:"courier_id"`
	OfferID   string    `json:"offer_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

// listen follows everything dispatch announces.
func (w *world) listen() error {
	seen := map[string]bool{}
	_, err := w.nc.Subscribe("dispatch.>", func(m *nats.Msg) {
		var e envelope
		var p payload
		if json.Unmarshal(m.Data, &e) != nil || json.Unmarshal(e.Payload, &p) != nil {
			return
		}
		w.mu.Lock()
		if seen[e.ID] {
			w.mu.Unlock()
			return
		}
		seen[e.ID] = true
		switch e.Type {
		case "dispatch.offer.created.v1":
			o := offer{ID: p.OfferID, Order: p.OrderID, Courier: p.CourierID, CreatedAt: e.OccurredAt, Expires: p.ExpiresAt, SeenAt: time.Now()}
			w.checkOffer(o)
			w.offers[o.Order] = append(w.offers[o.Order], o)
			cb := w.onOffer
			w.mu.Unlock()
			if cb != nil {
				cb(o)
			}
			return
		case "dispatch.order.assigned.v1":
			w.assigned[p.OrderID] = p.CourierID
		}
		w.mu.Unlock()
	})
	if err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}
	return w.nc.Flush()
}

// checkOffer records a violation when the offer breaks one of the rules. The caller holds w.mu.
func (w *world) checkOffer(o offer) {
	if w.asked[o.Order] == nil {
		w.asked[o.Order] = map[string]bool{}
	}
	if w.asked[o.Order][o.Courier] {
		w.violations = append(w.violations, fmt.Sprintf("courier %s was offered order %s twice", o.Courier, o.Order))
	}
	w.asked[o.Order][o.Courier] = true
	if h := w.holds[o.Courier]; h != nil {
		end := h.expires
		if h.assigned {
			end = h.released // zero (not delivered yet) means "never": every offer breaks the rule
			if end.IsZero() {
				end = time.Unix(1<<40, 0)
			}
		} else if !h.released.IsZero() && h.released.Before(end) {
			end = h.released
		}
		if o.CreatedAt.Before(end) {
			w.violations = append(w.violations, fmt.Sprintf("courier %s was offered order %s (offer %s at %s) while still holding offer %s until %s",
				o.Courier, o.Order, o.ID, o.CreatedAt.Format(time.RFC3339Nano), h.offerID, end.Format(time.RFC3339Nano)))
		}
	}
	w.holds[o.Courier] = &hold{offerID: o.ID, expires: o.Expires}
}

// answered notes that a courier answered an offer. sentAt is when the request left, before dispatch
// could have acted on it, so a new offer created before it is a real violation and never noise.
func (w *world) answered(courier, offerID string, accept bool, sentAt time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if h := w.holds[courier]; h != nil && h.offerID == offerID {
		if accept {
			h.assigned = true
		} else {
			h.released = sentAt
		}
	}
}

func (w *world) delivered(courier string, sentAt time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if h := w.holds[courier]; h != nil && h.assigned {
		h.released = sentAt
	}
}

func (w *world) firstOffers() map[string]offer {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := map[string]offer{}
	for id, os := range w.offers {
		out[id] = os[0]
	}
	return out
}

func (w *world) offersFor(order string) []offer {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]offer(nil), w.offers[order]...)
}

func (w *world) violationsNow() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.violations...)
}

// ---- calls ----

// failure describes a call that did not do what was wanted.
func failure(what string, status int, body []byte, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return fmt.Errorf("%s: %d %s", what, status, body)
}

// do POSTs a JSON body and returns the status and the response body.
func (w *world) do(url string, headers map[string]string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(w.ctx, http.MethodPost, url, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, nil
}

// placeAndAccept places an order and has the shop accept it. It records when the accept returned.
func (w *world) placeAndAccept() (string, error) {
	status, b, err := w.do(*ordersURL+"/v1/orders", map[string]string{"Idempotency-Key": uuid.NewString()}, map[string]any{
		"shop_id": "shop-1", "customer_id": "customer-1", "city": *city, "pickup": madrid, "dropoff": north(1500),
	})
	if err != nil || status != http.StatusCreated {
		return "", failure("place order", status, b, err)
	}
	var o struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &o); err != nil || o.ID == "" {
		return "", fmt.Errorf("place order: unexpected body %s", b)
	}
	if err := w.transition(o.ID, "accepted"); err != nil {
		return "", err
	}
	w.mu.Lock()
	w.acceptedAt[o.ID] = time.Now()
	w.mu.Unlock()
	return o.ID, nil
}

func (w *world) transition(id, to string) error {
	status, b, err := w.do(*ordersURL+"/v1/orders/"+id+"/transitions", nil, map[string]string{"to": to, "reason": "dispsim"})
	if err != nil || status != http.StatusOK {
		return failure("order "+id+" -> "+to, status, b, err)
	}
	return nil
}

// respond answers an offer on one of the dispatch services, in turn. It returns the HTTP status.
func (w *world) respond(o offer, accept bool) (int, error) {
	w.mu.Lock()
	url := w.dispatches[w.next%len(w.dispatches)]
	w.next++
	w.mu.Unlock()
	answer := "reject"
	if accept {
		answer = "accept"
	}
	sent := time.Now()
	status, b, err := w.do(url+"/v1/offers/"+o.ID+"/response", nil, map[string]string{"courier_id": o.Courier, "response": answer})
	if err != nil {
		return 0, err
	}
	if status == http.StatusOK {
		w.answered(o.Courier, o.ID, accept, sent)
	} else if status != http.StatusConflict {
		return status, fmt.Errorf("answer offer %s: %d %s", o.ID, status, b)
	}
	return status, nil
}

// deliver moves an assigned order through to delivered, which frees the courier.
func (w *world) deliver(order, courier string) error {
	for _, s := range []string{"preparing", "picked_up"} {
		if err := w.transition(order, s); err != nil {
			return err
		}
	}
	sent := time.Now()
	if err := w.transition(order, "delivered"); err != nil {
		return err
	}
	w.delivered(courier, sent)
	return nil
}

// reportPositions posts every courier's position, now, so it stays visible (a position counts for 30 s).
func (w *world) reportPositions() error {
	w.mu.Lock()
	var ps []map[string]any
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	for id, p := range w.positions {
		ps = append(ps, map[string]any{"courier_id": id, "lat": p.Lat, "lng": p.Lng, "recorded_at": now})
	}
	w.mu.Unlock()
	if len(ps) == 0 {
		return nil
	}
	status, b, err := w.do(*locationURL+"/v1/positions", nil, map[string]any{"positions": ps})
	if err != nil || status != http.StatusOK {
		return failure("report positions", status, b, err)
	}
	return nil
}

// keepReporting reports positions every 4 seconds until ctx ends. The first report is made before it returns.
func (w *world) keepReporting(ctx context.Context) error {
	if err := w.reportPositions(); err != nil {
		return err
	}
	go func() {
		t := time.NewTicker(4 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := w.reportPositions(); err != nil && ctx.Err() == nil {
					fmt.Println("warning:", err)
				}
			}
		}
	}()
	return nil
}

func (w *world) place(id string, p point) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.positions[id] = p
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func jitter(lo, hi time.Duration) time.Duration { return lo + rand.N(hi-lo) } //nolint:gosec // a simulation

func (w *world) finish(what string) error {
	if v := w.violationsNow(); len(v) > 0 {
		for _, s := range v {
			fmt.Println("VIOLATION:", s)
		}
		return fmt.Errorf("%s: %d rule violations", what, len(v))
	}
	fmt.Printf("no rule violated: nobody was asked twice about an order, nobody held two offers or assignments\n")
	fmt.Println("PASS")
	return nil
}

// ---- scenario: load ----

// load runs a city: a fleet that answers offers (most accept, some reject, some let them expire)
// and delivers, and shops that accept an order every -order-every for -duration. It then judges
// the time from the shop's accept to the first offer on the bus.
func (w *world) load(ctx context.Context) error {
	for i := range *couriers {
		// Scattered within about 1.5 km of the pickups.
		r, a := 1500*math.Sqrt(rand.Float64()), 2*math.Pi*rand.Float64() //nolint:gosec // a simulation
		w.place(fmt.Sprintf("load-%03d", i), point{madrid.Lat + r*math.Cos(a)*0.000009, madrid.Lng + r*math.Sin(a)*0.000012})
	}
	repCtx, stopRep := context.WithCancel(ctx)
	defer stopRep()
	if err := w.keepReporting(repCtx); err != nil {
		return err
	}
	var wg sync.WaitGroup
	var respMu sync.Mutex
	var failures []string
	fail := func(err error) { respMu.Lock(); failures = append(failures, err.Error()); respMu.Unlock() }
	w.onOffer = func(o offer) {
		wg.Go(func() {
			if !sleep(ctx, jitter(300*time.Millisecond, 1500*time.Millisecond)) {
				return
			}
			switch p := rand.Float64(); { //nolint:gosec // a simulation
			case p < 0.15: // lets it expire
			case p < 0.30:
				if _, err := w.respond(o, false); err != nil {
					fail(err)
				}
			default:
				status, err := w.respond(o, true)
				if err != nil {
					fail(err)
					return
				}
				if status != http.StatusOK || !sleep(ctx, jitter(5*time.Second, 15*time.Second)) {
					return
				}
				if err := w.deliver(o.Order, o.Courier); err != nil {
					fail(err)
				}
			}
		})
	}

	fmt.Printf("%d couriers; an order every %s for %s; target: %.0f%% of first offers within %s\n", *couriers, *orderEvery, *duration, *share*100, *target)
	var placed []string
	deadline := time.Now().Add(*duration)
	t := time.NewTicker(*orderEvery)
	defer t.Stop()
loop:
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			break loop
		case <-t.C:
			id, err := w.placeAndAccept()
			if err != nil {
				return err
			}
			placed = append(placed, id)
		}
	}
	// Let the last orders get their first offer.
	for range 60 {
		if len(w.firstOffers()) >= len(placed) {
			break
		}
		sleep(ctx, time.Second)
	}
	stopRep()
	wg.Wait()

	first := w.firstOffers()
	var within, late, never int
	var lat []time.Duration
	w.mu.Lock()
	for _, id := range placed {
		o, ok := first[id]
		if !ok {
			never++
			continue
		}
		d := o.SeenAt.Sub(w.acceptedAt[id])
		lat = append(lat, d)
		if d <= *target {
			within++
		} else {
			late++
		}
	}
	w.mu.Unlock()
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	q := func(p float64) time.Duration {
		if len(lat) == 0 {
			return 0
		}
		return lat[min(len(lat)-1, int(p*float64(len(lat))))].Round(time.Millisecond)
	}
	fmt.Printf("orders accepted: %d; first offer within %s: %d; later: %d; never: %d\n", len(placed), *target, within, late, never)
	fmt.Printf("time from the shop's accept to the first offer on the bus: p50 %s, p95 %s, p99 %s, max %s\n", q(0.5), q(0.95), q(0.99), q(1))
	respMu.Lock()
	for _, f := range failures {
		fmt.Println("call failed:", f)
	}
	respMu.Unlock()
	if len(failures) > 0 {
		return errors.New("calls to the services failed")
	}
	if len(placed) < 10 {
		return fmt.Errorf("only %d orders were placed", len(placed))
	}
	if got := float64(within) / float64(len(placed)); got < *share {
		return fmt.Errorf("%.2f%% of first offers were within %s, want at least %.0f%%", got*100, *target, *share*100)
	}
	fmt.Printf("%.2f%% within %s (want %.0f%%)\n", float64(within)/float64(len(placed))*100, *target, *share*100)
	return w.finish("load")
}

// ---- scenario: retry ----

// retry has six couriers 100 to 600 m from the pickup. They answer one order in turn: the nearest
// rejects, the second lets the offer expire, and so on, so every offer has to go to the next
// nearest. After the last one nothing more may be offered, and a second order goes to the nearest
// courier again: being asked about one order does not make a courier unavailable for another.
func (w *world) retry(ctx context.Context) error {
	ids := []string{"r1", "r2", "r3", "r4", "r5", "r6"}
	for i, id := range ids {
		w.place(id, north(float64(100+i*100)))
	}
	repCtx, stopRep := context.WithCancel(ctx)
	defer stopRep()
	if err := w.keepReporting(repCtx); err != nil {
		return err
	}
	expire := map[string]bool{"r2": true, "r5": true} // the others reject
	var mu sync.Mutex
	var sent []time.Time
	w.onOffer = func(o offer) {
		go func() {
			if o.Order == "" || expire[o.Courier] {
				return
			}
			mu.Lock()
			second := len(w.offersFor(o.Order)) == 1 && o.Courier == "r1" && len(sent) > 0
			mu.Unlock()
			if second { // the second order's first offer: accept it
				if _, err := w.respond(o, true); err != nil {
					fmt.Println("call failed:", err)
				}
				return
			}
			sleep(ctx, jitter(200*time.Millisecond, 600*time.Millisecond))
			t := time.Now()
			if _, err := w.respond(o, false); err != nil {
				fmt.Println("call failed:", err)
				return
			}
			mu.Lock()
			sent = append(sent, t)
			mu.Unlock()
		}()
	}
	order, err := w.placeAndAccept()
	if err != nil {
		return err
	}
	fmt.Printf("order %s: couriers r1..r6 are 100..600 m away; r1, r3, r4, r6 reject, r2 and r5 let the offer expire\n", order)
	for range 120 {
		if len(w.offersFor(order)) >= 6 {
			break
		}
		sleep(ctx, time.Second)
	}
	sleep(ctx, 20*time.Second) // nothing more may come: every courier nearby was asked
	got := w.offersFor(order)
	var seq []string
	for i, o := range got {
		gap := time.Duration(0)
		if i > 0 {
			gap = o.SeenAt.Sub(got[i-1].SeenAt).Round(100 * time.Millisecond)
		}
		fmt.Printf("  offer %d to %s, %s after the previous one\n", i+1, o.Courier, gap)
		seq = append(seq, o.Courier)
	}
	if strings.Join(seq, ",") != strings.Join(ids, ",") {
		return fmt.Errorf("the order was offered to %v, want %v: nearest first, one by one, nobody twice, nobody after the last", seq, ids)
	}
	fmt.Println("the six couriers were asked once each, nearest first; nothing was offered after the last rejection")

	second, err := w.placeAndAccept()
	if err != nil {
		return err
	}
	for range 20 {
		if len(w.offersFor(second)) > 0 {
			break
		}
		sleep(ctx, time.Second)
	}
	if s := w.offersFor(second); len(s) == 0 || s[0].Courier != "r1" {
		return fmt.Errorf("a second order was offered to %v, want r1, the nearest courier, free again", s)
	}
	fmt.Printf("a second order went to r1: being asked about one order does not exclude a courier from another\n")
	return w.finish("retry")
}

// ---- scenario: exclusive ----

// exclusive accepts many orders at once while few couriers exist, and every courier accepts
// at once. Exactly one order per courier may be assigned, nobody may hold two, and when one
// delivers, the freed courier gets exactly one new offer.
func (w *world) exclusive(ctx context.Context) error {
	for i := range *fleet {
		w.place(fmt.Sprintf("x%d", i+1), north(float64(100+i*40)))
	}
	repCtx, stopRep := context.WithCancel(ctx)
	defer stopRep()
	if err := w.keepReporting(repCtx); err != nil {
		return err
	}
	var mu sync.Mutex
	assignedTo := map[string]string{} // courier -> order
	w.onOffer = func(o offer) {
		go func() {
			status, err := w.respond(o, true)
			if err != nil {
				fmt.Println("call failed:", err)
				return
			}
			if status == http.StatusOK {
				mu.Lock()
				if prev, dup := assignedTo[o.Courier]; dup {
					w.mu.Lock()
					w.violations = append(w.violations, fmt.Sprintf("courier %s accepted order %s while assigned order %s", o.Courier, o.Order, prev))
					w.mu.Unlock()
				}
				assignedTo[o.Courier] = o.Order
				mu.Unlock()
			}
		}()
	}
	fmt.Printf("%d orders accepted at once, %d couriers, every offer accepted\n", *orders, *fleet)
	var wg sync.WaitGroup
	var ordersMu sync.Mutex
	var placed []string
	for range *orders {
		wg.Go(func() {
			id, err := w.placeAndAccept()
			if err != nil {
				fmt.Println("call failed:", err)
				return
			}
			ordersMu.Lock()
			placed = append(placed, id)
			ordersMu.Unlock()
		})
	}
	wg.Wait()
	if len(placed) != *orders {
		return fmt.Errorf("only %d of %d orders were placed", len(placed), *orders)
	}
	sleep(ctx, 15*time.Second)
	mu.Lock()
	n := len(assignedTo)
	mu.Unlock()
	w.mu.Lock()
	byCourier := map[string]int{}
	for _, c := range w.assigned {
		byCourier[c]++
	}
	total := len(w.assigned)
	w.mu.Unlock()
	fmt.Printf("orders assigned (announced by dispatch): %d; couriers that accepted: %d; per courier: %v\n", total, n, byCourier)
	if total != *fleet || len(byCourier) != *fleet {
		return fmt.Errorf("%d orders assigned to %d couriers, want %d orders, one per courier", total, len(byCourier), *fleet)
	}
	for c, k := range byCourier {
		if k != 1 {
			return fmt.Errorf("courier %s was assigned %d orders", c, k)
		}
	}
	offersMade := 0
	for _, id := range placed {
		offersMade += len(w.offersFor(id))
	}
	if offersMade != *fleet {
		return fmt.Errorf("%d offers were made while only %d couriers exist and each accepted at once", offersMade, *fleet)
	}

	// One courier delivers: it is free and gets exactly one new offer.
	w.mu.Lock()
	var freeOrder, freeCourier string
	for o, c := range w.assigned {
		freeOrder, freeCourier = o, c
		break
	}
	w.mu.Unlock()
	mu.Lock()
	delete(assignedTo, freeCourier) // it is about to be free: accepting again is not a violation
	mu.Unlock()
	if err := w.deliver(freeOrder, freeCourier); err != nil {
		return err
	}
	sleep(ctx, 8*time.Second)
	offersAfter := 0
	var to []string
	for _, id := range placed {
		offersAfter += len(w.offersFor(id))
		for _, o := range w.offersFor(id) {
			if o.Courier == freeCourier && id != freeOrder {
				to = append(to, id)
			}
		}
	}
	if offersAfter != *fleet+1 || len(to) != 1 {
		return fmt.Errorf("after %s delivered %s, %d new offers were made (to it for orders %v), want exactly one to it", freeCourier, freeOrder, offersAfter-*fleet, to)
	}
	fmt.Printf("%s delivered %s and got exactly one new offer (order %s)\n", freeCourier, freeOrder, to[0])
	return w.finish("exclusive")
}

// ---- scenario: idempotent ----

// idempotent puts the same "order accepted" event on the bus three times, without a message id so
// the bus cannot drop the repeats, and once more under another event id. One courier is nearby.
func (w *world) idempotent(ctx context.Context) error {
	w.place("i1", north(100))
	repCtx, stopRep := context.WithCancel(ctx)
	defer stopRep()
	if err := w.keepReporting(repCtx); err != nil {
		return err
	}
	order := "idem-" + uuid.NewString()[:8]
	publish := func(eventID string) error {
		pl, _ := json.Marshal(map[string]any{"order_id": order, "shop_id": "s", "customer_id": "c", "city": *city, "pickup": madrid, "dropoff": north(1000), "state": "accepted"})
		data, _ := json.Marshal(envelope{ID: eventID, Type: "orders.order.accepted.v1", OccurredAt: time.Now().UTC(), Payload: pl})
		js, err := w.nc.JetStream()
		if err != nil {
			return err
		}
		_, err = js.PublishMsg(&nats.Msg{Subject: "orders.order.accepted.v1", Data: data}) // no Nats-Msg-Id: the bus keeps every copy
		return err
	}
	first := uuid.NewString()
	for _, id := range []string{first, first, first, uuid.NewString()} {
		if err := publish(id); err != nil {
			return fmt.Errorf("publish: %w", err)
		}
	}
	fmt.Printf("order %s: the same accepted event published 3 times, and once more under another event id\n", order)
	sleep(ctx, 12*time.Second)
	got := w.offersFor(order)
	fmt.Printf("offers announced for the order: %d\n", len(got))
	if len(got) != 1 {
		return fmt.Errorf("%d offers for one order, want 1: the event started more than one round", len(got))
	}
	// The same event once more, after the offer is assigned: still nothing new.
	if _, err := w.respond(got[0], true); err != nil {
		return err
	}
	if err := publish(first); err != nil {
		return err
	}
	sleep(ctx, 6*time.Second)
	if n := len(w.offersFor(order)); n != 1 {
		return fmt.Errorf("a redelivery after the assignment produced %d offers in total, want 1", n)
	}
	fmt.Println("a redelivery after the assignment changed nothing")
	return w.finish("idempotent")
}

// ---- scenario: nocouriers ----

// noCouriers accepts three orders with no courier anywhere, waits -duration and checks that
// nothing was offered. The evidence script then reads what dispatch reports about the wait.
func (w *world) noCouriers(ctx context.Context) error {
	var placed []string
	for range 3 {
		id, err := w.placeAndAccept()
		if err != nil {
			return err
		}
		placed = append(placed, id)
	}
	fmt.Printf("%d orders accepted in %q with no courier anywhere; waiting %s\n", len(placed), *city, *duration)
	sleep(ctx, *duration)
	for _, id := range placed {
		if n := len(w.offersFor(id)); n != 0 {
			return fmt.Errorf("order %s was offered %d times with no courier around", id, n)
		}
	}
	fmt.Println("nothing was offered, as expected")
	fmt.Println("PASS")
	return nil
}
