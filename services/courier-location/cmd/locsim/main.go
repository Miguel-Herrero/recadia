// Command locsim is the load scenario behind `make evidence AC=m1-location-latency`:
// it plays couriers' phones against a running courier-location, and checks that
// positions can be queried soon after they were received and that none is lost.
//
// Every courier sends one position every interval, evenly spread over it. Right after
// each position is sent, locsim asks for couriers within a few meters of it and waits
// until that courier shows up with that position or newer. The time from sending to
// seeing it is the latency. A position never seen within the poll deadline is lost.
// The scenario is deterministic: the same flags give the same couriers and routes.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type options struct {
	url          string
	natsURL      string
	stream       string
	couriers     int
	interval     time.Duration
	duration     time.Duration
	budget       time.Duration
	pollDeadline time.Duration
	maxLoss      float64
	prefix       string
}

type result struct {
	latency time.Duration
	seen    bool
	posted  bool
}

func main() {
	var o options
	flag.StringVar(&o.url, "url", "http://127.0.0.1:8081", "courier-location base URL")
	flag.StringVar(&o.natsURL, "nats", "", "NATS URL; when set, also checks that every position was published as an event")
	flag.StringVar(&o.stream, "stream", "COURIER_LOCATION", "JetStream stream holding the events")
	flag.IntVar(&o.couriers, "couriers", 450, "simulated couriers")
	flag.DurationVar(&o.interval, "interval", 4*time.Second, "time between positions of one courier")
	flag.DurationVar(&o.duration, "duration", 5*time.Minute, "how long couriers keep reporting")
	flag.DurationVar(&o.budget, "budget", 2*time.Second, "a position must be queryable within this time")
	flag.DurationVar(&o.pollDeadline, "poll-deadline", 5*time.Second, "after this a position that cannot be queried counts as lost")
	flag.Float64Var(&o.maxLoss, "max-loss", 0.001, "largest accepted fraction of lost positions")
	flag.StringVar(&o.prefix, "prefix", fmt.Sprintf("sim-%d", time.Now().Unix()), "courier id prefix, so runs do not meet")
	flag.Parse()

	os.Exit(execute(o))
}

func execute(o options) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, o, os.Stdout); err != nil {
		_, _ = fmt.Fprintln(os.Stdout, "FAIL:", err)
		return 1
	}
	return 0
}

// toUint converts a count, which is never negative, to the type JetStream uses.
func toUint(n int) uint64 {
	return uint64(max(n, 0)) //nolint:gosec // clamped to non-negative above
}

func run(ctx context.Context, o options, out io.Writer) error {
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 256}}
	var eventsBefore uint64
	var stream jetstream.Stream
	if o.natsURL != "" {
		nc, err := nats.Connect(o.natsURL, nats.Timeout(5*time.Second))
		if err != nil {
			return fmt.Errorf("connect NATS: %w", err)
		}
		defer nc.Close()
		js, err := jetstream.New(nc)
		if err != nil {
			return err
		}
		if stream, err = js.Stream(ctx, o.stream); err != nil {
			return fmt.Errorf("stream %s: %w", o.stream, err)
		}
		info, err := stream.Info(ctx)
		if err != nil {
			return err
		}
		eventsBefore = info.State.Msgs
	}

	_, _ = fmt.Fprintf(out, "%d couriers, one position every %s, for %s (about %.0f positions a second), poll deadline %s\n",
		o.couriers, o.interval, o.duration, float64(o.couriers)/o.interval.Seconds(), o.pollDeadline)

	var mu sync.Mutex
	var results []result
	var wg sync.WaitGroup
	end := time.Now().Add(o.duration)
	for i := range o.couriers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Evenly spread starts: the load is steady, not a burst every interval.
			select {
			case <-time.After(o.interval * time.Duration(i) / time.Duration(o.couriers)):
			case <-ctx.Done():
				return
			}
			tick := time.NewTicker(o.interval)
			defer tick.Stop()
			var inflight sync.WaitGroup
			defer inflight.Wait()
			for n := 0; time.Now().Before(end); n++ {
				inflight.Add(1)
				go func() {
					defer inflight.Done()
					r := one(ctx, client, o, i, n)
					mu.Lock()
					results = append(results, r)
					mu.Unlock()
				}()
				select {
				case <-tick.C:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return report(ctx, o, out, results, stream, eventsBefore)
}

// route is where courier i is at step n: a small circle around a point on a grid
// over the city, so couriers stay far apart from each other.
func route(i, n int) (lat, lng float64) {
	baseLat := 40.30 + float64(i/25)*0.01
	baseLng := -3.80 + float64(i%25)*0.01
	angle := float64(n) * 0.1
	return baseLat + 0.0004*math.Sin(angle), baseLng + 0.0004*math.Cos(angle)
}

type position struct {
	CourierID  string    `json:"courier_id"`
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	RecordedAt time.Time `json:"recorded_at"`
}

// one sends one position and measures how long until it can be queried.
func one(ctx context.Context, c *http.Client, o options, i, n int) result {
	lat, lng := route(i, n)
	p := position{CourierID: fmt.Sprintf("%s-%03d", o.prefix, i), Lat: lat, Lng: lng, RecordedAt: time.Now().UTC().Truncate(time.Millisecond)}
	start := time.Now()
	body, _ := json.Marshal(map[string]any{"positions": []position{p}})
	if err := post(ctx, c, o.url+"/v1/positions", body, nil); err != nil {
		return result{}
	}
	query, _ := json.Marshal(map[string]any{"lat": lat, "lng": lng, "radius_m": 30, "limit": 100})
	for time.Since(start) < o.pollDeadline {
		var resp struct {
			Couriers []position `json:"couriers"`
		}
		if err := post(ctx, c, o.url+"/v1/couriers/nearby", query, &resp); err == nil {
			for _, f := range resp.Couriers {
				if f.CourierID == p.CourierID && !f.RecordedAt.Before(p.RecordedAt) {
					return result{posted: true, seen: true, latency: time.Since(start)}
				}
			}
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			return result{posted: true}
		}
	}
	return result{posted: true}
}

func post(ctx context.Context, c *http.Client, url string, body []byte, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	if into == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

func report(ctx context.Context, o options, out io.Writer, results []result, stream jetstream.Stream, eventsBefore uint64) error {
	var lat []time.Duration
	var notPosted, notSeen, over int
	for _, r := range results {
		switch {
		case !r.posted:
			notPosted++
		case !r.seen:
			notSeen++
		default:
			lat = append(lat, r.latency)
			if r.latency > o.budget {
				over++
			}
		}
	}
	slices.Sort(lat)
	total := len(results)
	lost := notPosted + notSeen
	pct := func(p float64) time.Duration {
		if len(lat) == 0 {
			return 0
		}
		return lat[min(len(lat)-1, int(math.Ceil(p*float64(len(lat))))-1)]
	}
	_, _ = fmt.Fprintf(out, "sent %d positions; queryable %d; lost %d (%d not accepted, %d never queryable)\n", total, len(lat), lost, notPosted, notSeen)
	_, _ = fmt.Fprintf(out, "time until queryable: p50 %s, p99 %s, max %s; %d over %s\n",
		pct(0.50).Round(time.Millisecond), pct(0.99).Round(time.Millisecond), pct(1).Round(time.Millisecond), over, o.budget)

	if total == 0 {
		return fmt.Errorf("no positions were sent")
	}
	var problems []string
	if frac := float64(lost) / float64(total); frac >= o.maxLoss {
		problems = append(problems, fmt.Sprintf("%.3f%% of positions lost, the limit is %.1f%%", frac*100, o.maxLoss*100))
	}
	if within := float64(len(lat)-over) / float64(total); within < 0.99 {
		problems = append(problems, fmt.Sprintf("only %.2f%% of positions queryable within %s, need 99%%", within*100, o.budget))
	}

	if stream != nil {
		// Events are published by workers after the response: give them a moment to catch up.
		want := eventsBefore + toUint(total-notPosted)
		var got uint64
		for deadline := time.Now().Add(10 * time.Second); ; {
			info, err := stream.Info(ctx)
			if err != nil {
				return err
			}
			got = info.State.Msgs
			if got >= want || time.Now().After(deadline) {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		published := got - eventsBefore
		accepted := toUint(total - notPosted)
		var missing uint64
		if published < accepted {
			missing = accepted - published
		}
		_, _ = fmt.Fprintf(out, "events on the bus: %d of %d accepted positions (%d missing)\n", published, accepted, missing)
		if float64(missing)/float64(total) >= o.maxLoss {
			problems = append(problems, fmt.Sprintf("%d events missing from the bus", missing))
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("%v", problems)
	}
	_, _ = fmt.Fprintln(out, "within budget")
	return nil
}
