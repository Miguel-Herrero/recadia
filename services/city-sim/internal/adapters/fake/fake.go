// Package fake is a small city in memory: an orders service, a fleet, a dispatch that offers each
// accepted order to couriers one at a time, and the bus. It implements every port of city-sim, so
// the runner is tested without a network, a clock it cannot speed up, or Docker.
package fake

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

// City is the fake world. Its fields may be set before the run starts.
type City struct {
	// OfferDelay is how long dispatch takes to announce an offer after the shop's accept.
	OfferDelay time.Duration
	// FailPlace makes placing the n-th order (from 1) fail.
	FailPlace int
	// Couriers are the ids dispatch offers to, round-robin.
	Couriers []string

	mu        sync.Mutex
	feed      func(ports.Offer)
	orders    map[string]*order
	answers   map[string]chan bool
	placed    int
	next      int
	Reports   [][]ports.Position
	Counts    map[string]int // stage -> orders
	Answered  map[domain.Verdict]int
	FirstOffs map[string]int
	Failures  int
	keys      map[string]string
	wg        sync.WaitGroup
}

type order struct {
	id    string
	state string
}

// New returns an empty city whose dispatch offers to the given couriers.
func New(couriers []string) *City {
	return &City{
		Couriers: couriers, orders: map[string]*order{}, answers: map[string]chan bool{}, keys: map[string]string{},
		Counts: map[string]int{}, Answered: map[domain.Verdict]int{}, FirstOffs: map[string]int{},
	}
}

// Wait blocks until dispatch has nothing left to do.
func (c *City) Wait() { c.wg.Wait() }

// States is the state of every order, by id.
func (c *City) States() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]string{}
	for id, o := range c.orders {
		out[id] = o.state
	}
	return out
}

// Place implements ports.Orders. The same key returns the same order.
func (c *City) Place(_ context.Context, p domain.PlannedOrder, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id, ok := c.keys[key]; ok {
		return id, nil
	}
	c.placed++
	if c.placed == c.FailPlace {
		return "", errors.New("orders is down")
	}
	id := fmt.Sprintf("order-%03d", c.placed)
	c.orders[id] = &order{id: id, state: "placed"}
	c.keys[key] = id
	return id, nil
}

var next = map[string]string{"placed": "accepted", "accepted": "preparing", "preparing": "picked_up", "picked_up": "delivered"}

// Transition implements ports.Orders: states only move forward, one at a time. Accepting an
// order is what makes dispatch start offering it.
func (c *City) Transition(_ context.Context, id, to string) error {
	c.mu.Lock()
	o := c.orders[id]
	cancel := to == "cancelled" && o != nil && o.state != "delivered" && o.state != "cancelled"
	if o == nil || (next[o.state] != to && !cancel) {
		c.mu.Unlock()
		return fmt.Errorf("order %s cannot move to %s", id, to)
	}
	o.state = to
	c.mu.Unlock()
	if to == "accepted" {
		c.wg.Go(func() { c.offerLoop(id) })
	}
	return nil
}

// offerLoop offers an order to one courier after another until one takes it.
func (c *City) offerLoop(id string) {
	time.Sleep(c.OfferDelay)
	for n := 0; ; n++ {
		c.mu.Lock()
		if c.orders[id].state == "cancelled" {
			c.mu.Unlock()
			return
		}
		feed := c.feed
		courier := c.Couriers[c.next%len(c.Couriers)]
		c.next++
		offerID := fmt.Sprintf("offer-%s-%d", id, n)
		ch := make(chan bool, 1)
		c.answers[offerID] = ch
		c.mu.Unlock()
		if feed == nil {
			return
		}
		feed(ports.Offer{ID: offerID, OrderID: id, CourierID: courier, SeenAt: time.Now()})
		select {
		case accepted := <-ch:
			if accepted {
				return
			}
		case <-time.After(2 * time.Second): // the offer expires
		}
		c.locked(func() { delete(c.answers, offerID) }) // an answer from now on is too late
		if n > 200 {
			return
		}
	}
}

// Report implements ports.Fleet.
func (c *City) Report(_ context.Context, ps []ports.Position) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Reports = append(c.Reports, ps)
	return nil
}

// Respond implements ports.Dispatch.
func (c *City) Respond(_ context.Context, offerID, _ string, accept bool) (ports.Outcome, error) {
	c.mu.Lock()
	ch := c.answers[offerID]
	c.mu.Unlock()
	if ch == nil {
		return ports.Gone, nil
	}
	select {
	case ch <- accept:
		return ports.Taken, nil
	default:
		return ports.Gone, nil
	}
}

// Subscribe implements ports.OfferFeed.
func (c *City) Subscribe(_ context.Context, fn func(ports.Offer)) error {
	c.mu.Lock()
	c.feed = fn
	c.mu.Unlock()
	return nil
}

// Order implements ports.Metrics.
func (c *City) Order(stage string) { c.locked(func() { c.Counts[stage]++ }) }

// Answer implements ports.Metrics.
func (c *City) Answer(v domain.Verdict) { c.locked(func() { c.Answered[v]++ }) }

// FirstOffer implements ports.Metrics.
func (c *City) FirstOffer(result string, _ time.Duration) { c.locked(func() { c.FirstOffs[result]++ }) }

// Failure implements ports.Metrics.
func (c *City) Failure(string) { c.locked(func() { c.Failures++ }) }

func (c *City) locked(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
}
