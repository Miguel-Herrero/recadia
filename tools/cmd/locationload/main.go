// Command locationload plays couriers' phones against courier-location: each
// courier sends its position every interval, and right after each one the
// tool asks for couriers near that point until the position shows up. It
// prints one JSON line: positions sent, lost, and how long each took to be
// queryable, measured from the moment it was sent.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"time"
)

type position struct {
	CourierID string    `json:"courier_id"`
	Lat       float64   `json:"lat"`
	Lng       float64   `json:"lng"`
	At        time.Time `json:"at"`
}

type result struct {
	Sent        int     `json:"sent"`
	Lost        int     `json:"lost"`
	PerSecond   float64 `json:"per_second"`
	P50Ms       float64 `json:"p50_ms"`
	P99Ms       float64 `json:"p99_ms"`
	MaxMs       float64 `json:"max_ms"`
	WithinLimit float64 `json:"within_limit_ratio"`
}

func main() {
	base := flag.String("url", "http://127.0.0.1:18082", "courier-location base URL")
	couriers := flag.Int("couriers", 450, "couriers")
	interval := flag.Duration("interval", 4*time.Second, "time between a courier's positions")
	duration := flag.Duration("duration", 5*time.Minute, "how long to send")
	limit := flag.Duration("limit", 2*time.Second, "a position not queryable within this counts against within_limit_ratio")
	giveUp := flag.Duration("give-up", 10*time.Second, "a position not queryable within this is lost")
	flag.Parse()

	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: *couriers * 2}}
	var (
		mu        sync.Mutex
		latencies []time.Duration
		sent      int
		lost      int
	)
	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	start := time.Now()
	var wg sync.WaitGroup
	for i := range *couriers {
		wg.Go(func() {
			id := fmt.Sprintf("load-%04d", i)
			lat, lng := 40.38+rand.Float64()*0.10, -3.75+rand.Float64()*0.10
			time.Sleep(time.Duration(rand.Int64N(int64(*interval))))
			tick := time.NewTicker(*interval)
			defer tick.Stop()
			for {
				lat += (rand.Float64() - 0.5) * 0.0004
				lng += (rand.Float64() - 0.5) * 0.0004
				p := position{CourierID: id, Lat: lat, Lng: lng, At: time.Now().UTC().Truncate(time.Microsecond)}
				took, ok := sendAndFind(client, *base, p, *giveUp)
				mu.Lock()
				sent++
				if ok {
					latencies = append(latencies, took)
				} else {
					lost++
				}
				mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)

	slices.Sort(latencies)
	pct := func(q float64) float64 {
		if len(latencies) == 0 {
			return 0
		}
		return float64(latencies[int(q*float64(len(latencies)-1))].Microseconds()) / 1000
	}
	within := 0
	for _, l := range latencies {
		if l <= *limit {
			within++
		}
	}
	r := result{Sent: sent, Lost: lost, PerSecond: float64(sent) / elapsed.Seconds(),
		P50Ms: pct(0.50), P99Ms: pct(0.99), MaxMs: pct(1)}
	if sent > 0 {
		r.WithinLimit = float64(within) / float64(sent)
	}
	_ = json.NewEncoder(os.Stdout).Encode(r)
}

// sendAndFind reports p and polls until a nearby query returns it. The time
// is measured from just before sending.
func sendAndFind(client *http.Client, base string, p position, giveUp time.Duration) (time.Duration, bool) {
	t0 := time.Now()
	body, _ := json.Marshal(map[string][]position{"positions": {p}})
	resp, err := client.Post(base+"/v1/positions", "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, false
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	q := url.Values{"lat": {fmt.Sprint(p.Lat)}, "lng": {fmt.Sprint(p.Lng)}, "radius_m": {"25"}, "limit": {"200"}}
	for time.Since(t0) < giveUp {
		if found(client, base+"/v1/couriers/nearby?"+q.Encode(), p) {
			return time.Since(t0), true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0, false
}

func found(client *http.Client, u string, p position) bool {
	resp, err := client.Get(u)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Couriers []position `json:"couriers"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		return false
	}
	for _, c := range out.Couriers {
		if c.CourierID == p.CourierID && c.At.Equal(p.At) {
			return true
		}
	}
	return false
}
