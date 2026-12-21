// Package app is the live view: it keeps the picture of the city in memory, folds events into it
// and tells every connected browser what changed.
package app

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/ports"
)

// Settings of the view.
type Settings struct {
	// Throttle is the shortest time between two position updates of one courier sent to browsers.
	Throttle time.Duration
	// StaleAfter is how long a courier who reports nothing stays on the map.
	StaleAfter time.Duration
	// Remember is how long the view remembers that an order ended (so that a late event about an
	// earlier state does not bring it back) and an assignment it could not place yet.
	Remember time.Duration
	// MaxClients is how many browsers are served at once.
	MaxClients int
	// Buffer is how many changes may wait for one browser before it is cut off.
	Buffer int
}

// DefaultSettings are the settings of the lite profile.
func DefaultSettings() Settings {
	return Settings{Throttle: time.Second, StaleAfter: 2 * time.Minute, Remember: time.Hour, MaxClients: 50, Buffer: 512}
}

type courier struct {
	view     domain.CourierView
	seen     time.Time // when the view last heard of the courier, on its own clock
	lastSent time.Time
	pending  bool // a position newer than the one last sent is waiting for the throttle
}

type assignment struct {
	courier string
	at      time.Time
}

// View implements ports.Sink and ports.Live. It never reads a database: what it knows is what
// arrived on the bus since it started, replayed from the bus's own history.
type View struct {
	set     Settings
	now     func() time.Time
	metrics ports.Metrics

	mu       sync.Mutex
	couriers map[string]*courier
	orders   map[string]*domain.OrderView
	ended    map[string]time.Time
	waiting  map[string]assignment // assignments of orders not seen yet
	subs     map[*subscription]struct{}
	closed   bool
}

var (
	_ ports.Sink = (*View)(nil)
	_ ports.Live = (*View)(nil)
)

// New returns an empty view. now is the clock.
func New(set Settings, now func() time.Time, m ports.Metrics) *View {
	return &View{
		set: set, now: now, metrics: m,
		couriers: map[string]*courier{}, orders: map[string]*domain.OrderView{},
		ended: map[string]time.Time{}, waiting: map[string]assignment{}, subs: map[*subscription]struct{}{},
	}
}

// Apply folds one event into the view.
func (v *View) Apply(f domain.Fact) error {
	in, err := domain.Read(f)
	switch {
	case errors.Is(err, domain.ErrIgnored):
		return nil
	case err != nil:
		v.metrics.Malformed()
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	switch {
	case in.Position != nil:
		v.metrics.Received("position")
		v.position(*in.Position, now)
	case in.Order != nil:
		v.metrics.Received("order")
		v.order(*in.Order, now)
	case in.Assigned != nil:
		v.metrics.Received("assignment")
		v.assign(*in.Assigned, now)
	}
	return nil
}

func (v *View) position(p domain.Position, now time.Time) {
	if now.Sub(p.RecordedAt) > v.set.StaleAfter {
		return // a replay of history: that courier is no longer there to be seen
	}
	c := v.couriers[p.CourierID]
	if c != nil && !p.RecordedAt.After(c.view.At) {
		return // the same position again, or an older one arriving late
	}
	if c == nil {
		c = &courier{}
		v.couriers[p.CourierID] = c
	}
	c.view = domain.CourierView{ID: p.CourierID, Lat: p.Point.Lat, Lng: p.Point.Lng, At: p.RecordedAt}
	c.seen = now
	c.pending = true
	v.sendPosition(c, now)
}

// sendPosition tells browsers about the courier's latest position when the throttle allows it,
// and otherwise leaves it for the next flush: the browser gets the last one, never a queue.
func (v *View) sendPosition(c *courier, now time.Time) {
	if !c.pending || now.Sub(c.lastSent) < v.set.Throttle {
		return
	}
	c.pending, c.lastSent = false, now
	cv := c.view
	v.broadcast(domain.Change{Kind: domain.ChangePosition, Courier: &cv})
}

func (v *View) order(s domain.OrderState, now time.Time) {
	if _, over := v.ended[s.OrderID]; over {
		return
	}
	o := v.orders[s.OrderID]
	if o == nil {
		if domain.Closed(s.State) {
			v.ended[s.OrderID] = now // never seen open: nothing to remove, but remember it
			return
		}
		o = &domain.OrderView{ID: s.OrderID, ShopID: s.ShopID, State: s.State, Pickup: s.Pickup}
		v.setDropoff(o, s)
		if a, ok := v.waiting[s.OrderID]; ok {
			o.Courier = a.courier
			delete(v.waiting, s.OrderID)
		}
		v.orders[s.OrderID] = o
		v.broadcast(domain.Change{Kind: domain.ChangeOrderOpened, Order: copyOrder(o)})
		return
	}
	if !domain.Advances(o.State, s.State) {
		return
	}
	if domain.Closed(s.State) {
		delete(v.orders, s.OrderID)
		v.ended[s.OrderID] = now
		v.broadcast(domain.Change{Kind: domain.ChangeOrderClosed, ID: s.OrderID, State: s.State})
		return
	}
	o.State = s.State
	v.setDropoff(o, s)
	v.broadcast(domain.Change{Kind: domain.ChangeOrderUpdated, Order: copyOrder(o)})
}

func (v *View) setDropoff(o *domain.OrderView, s domain.OrderState) {
	if domain.ShowsDropoff(o.State) {
		d := s.Dropoff
		o.Dropoff = &d
	}
}

func (v *View) assign(a domain.Assignment, now time.Time) {
	if _, over := v.ended[a.OrderID]; over {
		return
	}
	o := v.orders[a.OrderID]
	if o == nil {
		v.waiting[a.OrderID] = assignment{courier: a.CourierID, at: now}
		return
	}
	if o.Courier == a.CourierID {
		return
	}
	o.Courier = a.CourierID
	v.broadcast(domain.Change{Kind: domain.ChangeAssigned, Order: copyOrder(o)})
}

func copyOrder(o *domain.OrderView) *domain.OrderView {
	c := *o
	if o.Dropoff != nil {
		d := *o.Dropoff
		c.Dropoff = &d
	}
	return &c
}

// Flush sends the positions the throttle held back and forgets what is stale. Run calls it on a
// ticker; tests call it with the time they choose.
func (v *View) Flush(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ids := make([]string, 0, len(v.couriers))
	for id := range v.couriers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c := v.couriers[id]
		if now.Sub(c.seen) > v.set.StaleAfter {
			delete(v.couriers, id)
			v.broadcast(domain.Change{Kind: domain.ChangeCourierGone, ID: id})
			continue
		}
		v.sendPosition(c, now)
	}
	for id, at := range v.ended {
		if now.Sub(at) > v.set.Remember {
			delete(v.ended, id)
		}
	}
	for id, a := range v.waiting {
		if now.Sub(a.at) > v.set.Remember {
			delete(v.waiting, id)
		}
	}
}

// Run flushes every tick until ctx ends.
func (v *View) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			v.Flush(v.now())
		}
	}
}

// Clients is the number of browsers connected.
func (v *View) Clients() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.subs)
}

// Open is the number of orders the view holds open.
func (v *View) Open() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.orders)
}

// Subscribe returns the picture of the city now and, from that very moment, every change.
func (v *View) Subscribe() (domain.Snapshot, ports.Subscription, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case v.closed:
		return domain.Snapshot{}, nil, ports.ErrClosed
	case len(v.subs) >= v.set.MaxClients:
		return domain.Snapshot{}, nil, ports.ErrTooManyClients
	}
	snap := domain.Snapshot{Couriers: make([]domain.CourierView, 0, len(v.couriers)), Orders: make([]domain.OrderView, 0, len(v.orders))}
	for _, c := range v.couriers {
		snap.Couriers = append(snap.Couriers, c.view)
	}
	for _, o := range v.orders {
		snap.Orders = append(snap.Orders, *copyOrder(o))
	}
	sort.Slice(snap.Couriers, func(i, j int) bool { return snap.Couriers[i].ID < snap.Couriers[j].ID })
	sort.Slice(snap.Orders, func(i, j int) bool { return snap.Orders[i].ID < snap.Orders[j].ID })
	s := &subscription{v: v, ch: make(chan domain.Change, v.set.Buffer)}
	v.subs[s] = struct{}{}
	return snap, s, nil
}

// CloseAll ends every subscription and refuses new ones: the service is stopping.
func (v *View) CloseAll() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
	for s := range v.subs {
		s.end()
	}
}

// broadcast hands a change to every browser; the lock is held. A browser whose buffer is full is
// cut off instead of slowing the others: it reconnects and is given the state again.
func (v *View) broadcast(c domain.Change) {
	v.metrics.Changed(c.Kind)
	for s := range v.subs {
		select {
		case s.ch <- c:
		default:
			s.end()
			v.metrics.Dropped()
		}
	}
}

type subscription struct {
	v    *View
	ch   chan domain.Change
	done bool // the lock of v is needed to read or write it
}

func (s *subscription) Changes() <-chan domain.Change { return s.ch }

func (s *subscription) Close() {
	s.v.mu.Lock()
	defer s.v.mu.Unlock()
	s.end()
}

// end removes the subscription and closes its channel, once. The lock of v is held.
func (s *subscription) end() {
	if s.done {
		return
	}
	s.done = true
	delete(s.v.subs, s)
	close(s.ch)
}
