package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
)

type counter struct {
	mu       sync.Mutex
	streamed map[string]int
}

func (c *counter) Received(string) {}
func (c *counter) Malformed()      {}
func (c *counter) Changed(string)  {}
func (c *counter) Dropped()        {}
func (c *counter) Streamed(k string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.streamed == nil {
		c.streamed = map[string]int{}
	}
	c.streamed[k]++
}

func (c *counter) streamedCount(k string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streamed[k]
}

var theMap = httpapi.Map{
	TileURL:     "https://tile.example.test/{z}/{x}/{y}.png",
	Attribution: "© Example mappers",
	MaxZoom:     19, Center: [2]float64{40.4, -3.7}, Zoom: 12,
}

func start(t *testing.T, set app.Settings) (*app.View, *httptest.Server, *counter) {
	t.Helper()
	m := &counter{}
	view := app.New(set, time.Now, m)
	ctx, cancel := context.WithCancel(context.Background())
	go view.Run(ctx, 50*time.Millisecond)
	h, err := httpapi.NewHandler(view, m, httpapi.NewHealth(time.Second), httpapi.Options{Map: theMap, Keepalive: time.Hour}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); cancel() })
	return view, srv, m
}

type sse struct {
	Name string
	Data json.RawMessage
	At   time.Time
}

// watch connects like a browser does and returns what it receives, until the stream ends.
func watch(t *testing.T, ctx context.Context, url string) (<-chan sse, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/events", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // closed by the reader goroutine below
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan sse, 4096)
	go func() {
		defer close(out)
		defer func() { _ = resp.Body.Close() }()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 1<<16), 1<<22)
		var cur sse
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				cur.Name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.Data = json.RawMessage(strings.TrimPrefix(line, "data: "))
			case line == "" && cur.Name != "":
				cur.At = time.Now()
				out <- cur
				cur = sse{}
			}
		}
	}()
	return out, resp.Header.Get("Content-Type")
}

// request is a plain request of a given method; the caller closes the body.
func request(t *testing.T, method, url string, body io.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func next(t *testing.T, ch <-chan sse, within time.Duration) sse {
	t.Helper()
	select {
	case e, ok := <-ch:
		if !ok {
			t.Fatal("the stream ended")
		}
		return e
	case <-time.After(within):
		t.Fatalf("nothing within %s", within)
	}
	return sse{}
}

func fact(t *testing.T, typ string, payload any) domain.Fact {
	t.Helper()
	b, _ := json.Marshal(payload)
	return domain.Fact{ID: typ, Type: typ, OccurredAt: time.Now(), Payload: b}
}

func position(t *testing.T, id string, lat float64) domain.Fact {
	return fact(t, domain.PositionRecordedType, map[string]any{"courier_id": id, "lat": lat, "lng": -3.7, "recorded_at": time.Now()})
}

func order(t *testing.T, id, state string) domain.Fact {
	return fact(t, "orders.order."+state+".v1", map[string]any{
		"order_id": id, "shop_id": "s", "pickup": map[string]float64{"lat": 40.4, "lng": -3.7}, "dropoff": map[string]float64{"lat": 40.5, "lng": -3.6},
	})
}

func apply(t *testing.T, v *app.View, fs ...domain.Fact) {
	t.Helper()
	for _, f := range fs {
		if err := v.Apply(f); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAConnectingBrowserGetsTheMapSettingsAndTheCityWithinTwoSeconds(t *testing.T) {
	view, srv, m := start(t, app.DefaultSettings())
	apply(t, view, order(t, "o1", "placed"), order(t, "o2", "placed"), position(t, "c1", 40.41), position(t, "c2", 40.42))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	began := time.Now()
	ch, ct := watch(t, ctx, srv.URL)
	if ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}
	cfg := next(t, ch, 2*time.Second)
	snap := next(t, ch, 2*time.Second)
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the state took %s", took)
	}
	if cfg.Name != "config" || !strings.Contains(string(cfg.Data), "© Example mappers") || !strings.Contains(string(cfg.Data), "tile.example.test") {
		t.Errorf("first event = %s %s", cfg.Name, cfg.Data)
	}
	var s domain.Snapshot
	if snap.Name != "snapshot" || json.Unmarshal(snap.Data, &s) != nil || len(s.Couriers) != 2 || len(s.Orders) != 2 {
		t.Fatalf("second event = %s %s", snap.Name, snap.Data)
	}
	if strings.Contains(string(snap.Data), "customer") {
		t.Error("the snapshot names a customer")
	}
	for _, o := range s.Orders {
		if o.Dropoff != nil {
			t.Errorf("order %s shows a customer's door before a courier has it", o.ID)
		}
	}
	// The metric is counted as the event is written, and the browser has read it by now.
	if n := m.streamedCount("snapshot"); n != 1 {
		t.Errorf("snapshots streamed = %d", n)
	}
}

func TestAReconnectingBrowserSeesWhatHappenedWhileItWasAway(t *testing.T) {
	view, srv, _ := start(t, app.DefaultSettings())
	apply(t, view, order(t, "o1", "placed"), position(t, "c1", 40.41))
	ctx, cancel := context.WithCancel(context.Background())
	ch, _ := watch(t, ctx, srv.URL)
	next(t, ch, time.Second)
	next(t, ch, time.Second)
	cancel() // the network drops

	apply(t, view, order(t, "o1", "delivered"), order(t, "o2", "placed"), order(t, "o3", "placed"), position(t, "c1", 40.45))
	began := time.Now()
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	ch2, _ := watch(t, ctx2, srv.URL)
	next(t, ch2, 2*time.Second)
	snap := next(t, ch2, 2*time.Second)
	if time.Since(began) > 2*time.Second {
		t.Fatal("too slow")
	}
	var s domain.Snapshot
	if err := json.Unmarshal(snap.Data, &s); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, o := range s.Orders {
		ids = append(ids, o.ID)
	}
	if strings.Join(ids, ",") != "o2,o3" || len(s.Couriers) != 1 || s.Couriers[0].Lat != 40.45 {
		t.Fatalf("after reconnecting: orders %v couriers %+v", ids, s.Couriers)
	}
}

// The browser must not be sent more than a position a second for a courier, however often phones report.
func TestPositionsReachTheBrowserAtMostOncePerCourierPerSecond(t *testing.T) {
	if testing.Short() {
		t.Skip("plays about four seconds of real time")
	}
	view, srv, _ := start(t, app.DefaultSettings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, _ := watch(t, ctx, srv.URL)
	next(t, ch, time.Second)
	next(t, ch, time.Second)

	const couriers, run = 5, 3200 * time.Millisecond
	reports := 0
	endAt := time.Now().Add(run)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for i := 0; time.Now().Before(endAt); i++ {
		<-tick.C
		for c := 0; c < couriers; c++ {
			apply(t, view, position(t, "c"+string(rune('a'+c)), 40+float64(i)/1000))
			reports++
		}
	}
	time.Sleep(200 * time.Millisecond)
	cancel()

	last := map[string]time.Time{}
	per := map[string]int{}
	for e := range ch {
		if e.Name != "position" {
			continue
		}
		var d struct {
			Courier domain.CourierView `json:"courier"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			t.Fatal(err)
		}
		id := d.Courier.ID
		if prev, ok := last[id]; ok && e.At.Sub(prev) < 900*time.Millisecond {
			t.Errorf("courier %s: two updates %s apart", id, e.At.Sub(prev))
		}
		last[id] = e.At
		per[id]++
	}
	total := 0
	for id, n := range per {
		total += n
		if n > 5 || n < 2 {
			t.Errorf("courier %s: %d updates in %s", id, n, run)
		}
	}
	if len(per) != couriers {
		t.Errorf("only %d couriers were seen", len(per))
	}
	t.Logf("%d reports became %d updates", reports, total)
	if total*5 > reports {
		t.Errorf("%d reports became %d updates: not coalesced", reports, total)
	}
}

func TestTheStreamEndsWhenTheServiceStops(t *testing.T) {
	view, srv, _ := start(t, app.DefaultSettings())
	ch, _ := watch(t, context.Background(), srv.URL)
	next(t, ch, time.Second)
	next(t, ch, time.Second)
	view.CloseAll()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("an event after the end")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the stream is still open")
	}
	resp := request(t, http.MethodGet, srv.URL+"/events", http.NoBody)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Errorf("after stopping: %s, Retry-After %q", resp.Status, resp.Header.Get("Retry-After"))
	}
}

func TestTooManyBrowsersAreTurnedAwayPolitely(t *testing.T) {
	set := app.DefaultSettings()
	set.MaxClients = 1
	_, srv, _ := start(t, set)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, _ := watch(t, ctx, srv.URL)
	next(t, ch, time.Second)
	resp := request(t, http.MethodGet, srv.URL+"/events", http.NoBody)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Errorf("got %s, Retry-After %q", resp.Status, resp.Header.Get("Retry-After"))
	}
}

// reply is what a test needs of a response whose body has been read and closed.
type reply struct {
	StatusCode int
	Status     string
	Header     http.Header
}

func get(t *testing.T, url string) (reply, string) {
	t.Helper()
	resp := request(t, http.MethodGet, url, http.NoBody)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return reply{StatusCode: resp.StatusCode, Status: resp.Status, Header: resp.Header}, string(b)
}

func TestThePageLoadsTheMapAndReadsOnlyTheStream(t *testing.T) {
	_, srv, _ := start(t, app.DefaultSettings())
	resp, index := get(t, srv.URL+"/")
	if resp.StatusCode != http.StatusOK || !strings.Contains(index, "maplibre-gl") || !strings.Contains(index, `src="app.js"`) {
		t.Fatalf("index: %s", resp.Status)
	}
	if got := resp.Header.Get("Referrer-Policy"); got == "no-referrer" || got == "" {
		t.Errorf("Referrer-Policy = %q: the tile provider's policy wants the page's origin", got)
	}
	_, js := get(t, srv.URL+"/app.js")
	if !strings.Contains(js, "new EventSource(") {
		t.Error("the page does not use Server-Sent Events")
	}
	for _, other := range []string{"fetch(", "XMLHttpRequest", "WebSocket", "sendBeacon", "localStorage", "indexedDB"} {
		if strings.Contains(js, other) {
			t.Errorf("the page uses %s: data must reach it by the event stream alone", other)
		}
	}
	if resp, _ := get(t, srv.URL+"/config.json"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("/config.json: %s", resp.Status)
	}
}

func TestOnlyReadsAreAccepted(t *testing.T) {
	_, srv, _ := start(t, app.DefaultSettings())
	for _, path := range []string{"/", "/events", "/healthz"} {
		resp := request(t, http.MethodPost, srv.URL+path, strings.NewReader("{}"))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %s", path, resp.Status)
		}
	}
}

func TestReadinessFollowsItsChecksAndDraining(t *testing.T) {
	var ready atomic.Bool
	health := httpapi.NewHealth(time.Second, httpapi.Check{Name: "history", Fn: func(context.Context) error {
		if !ready.Load() {
			return io.ErrUnexpectedEOF
		}
		return nil
	}})
	view := app.New(app.DefaultSettings(), time.Now, &counter{})
	h, err := httpapi.NewHandler(view, &counter{}, health, httpapi.Options{Map: theMap}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	if resp, _ := get(t, srv.URL+"/readyz"); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("before the history is read: %s", resp.Status)
	}
	if resp, _ := get(t, srv.URL+"/healthz"); resp.StatusCode != http.StatusOK {
		t.Errorf("liveness: %s", resp.Status)
	}
	ready.Store(true)
	if resp, _ := get(t, srv.URL+"/readyz"); resp.StatusCode != http.StatusOK {
		t.Errorf("ready: %s", resp.Status)
	}
	health.Drain()
	if resp, _ := get(t, srv.URL+"/readyz"); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("draining: %s", resp.Status)
	}
}
