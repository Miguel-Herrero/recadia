package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/fake"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

type scenarios map[string]string

func (s scenarios) Load(name string, seed int64, speed float64) (domain.Scenario, error) {
	text, ok := s[name]
	if !ok {
		return domain.Scenario{}, ports.ErrUnknownScenario
	}
	sc, err := domain.ParseScenario([]byte(text))
	if err != nil {
		return domain.Scenario{}, err
	}
	if seed != 0 {
		sc.Seed = seed
	}
	if speed != 0 {
		sc.Speed = speed
	}
	return sc, sc.Validate()
}

const quiet = `{"name":"quiet","description":"d","city":"madrid","seed":5,"duration":"10m","scale":0.05,"speed":10,
  "demand":[{"at":"0s","level":0.5},{"at":"10m","level":0.5}]}`

func server(t *testing.T) (*httptest.Server, *httpapi.API) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	build := func(s domain.Scenario, p domain.Plan, id string) (*app.Runner, error) {
		var ids []string
		for _, c := range p.Couriers {
			ids = append(ids, c.ID)
		}
		city := fake.New(ids)
		return &app.Runner{
			Services: app.Services{Orders: city, Fleet: city, Dispatch: city, Feed: city, Metrics: city, Log: slog.New(slog.NewTextHandler(io.Discard, nil))},
			Scenario: s, Plan: p, RunID: id, ReportEvery: time.Second, Drain: time.Second,
		}, nil
	}
	mgr := app.NewManager(ctx, app.ManagerDeps{
		Scenarios: scenarios{"quiet": quiet, "broken": `{"name":"broken"}`}, Build: build,
		NewID: func() (string, error) { return "r1", nil },
	})
	api := httpapi.New(mgr)
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(func() { cancel(); mgr.Wait(); srv.Close() })
	return srv, api
}

func post(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body)) //nolint:noctx,gosec // a test, against its own server
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestRefusedRequests(t *testing.T) {
	srv, _ := server(t)
	for name, c := range map[string]struct {
		body string
		want int
	}{
		"not json":       {`nope`, http.StatusBadRequest},
		"no scenario":    {`{}`, http.StatusBadRequest},
		"a path":         {`{"scenario":"../etc/passwd"}`, http.StatusBadRequest},
		"unknown field":  {`{"scenario":"quiet","sped":1}`, http.StatusBadRequest},
		"unknown name":   {`{"scenario":"nothing"}`, http.StatusNotFound},
		"invalid":        {`{"scenario":"broken"}`, http.StatusUnprocessableEntity},
		"invalid change": {`{"scenario":"quiet","speed":100000}`, http.StatusUnprocessableEntity},
	} {
		if got, _ := post(t, srv.URL+"/v1/runs", c.body); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

func TestStartingAndWatchingARun(t *testing.T) {
	srv, _ := server(t)
	code, body := post(t, srv.URL+"/v1/runs", `{"scenario":"quiet","seed":9}`)
	if code != http.StatusAccepted || body["id"] != "r1" || body["state"] != "running" || body["seed"] != float64(9) {
		t.Fatalf("%d %v", code, body)
	}
	if code, body := post(t, srv.URL+"/v1/runs", `{"scenario":"quiet"}`); code != http.StatusConflict {
		t.Errorf("a second run: %d %v", code, body)
	}
	resp, err := http.Get(srv.URL + "/v1/runs/r1") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET run: %d", resp.StatusCode)
	}
	resp, err = http.Get(srv.URL + "/v1/runs/nope") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET unknown run: %d", resp.StatusCode)
	}
}

func TestReadinessFailsWhileDraining(t *testing.T) {
	srv, api := server(t)
	get := func() int {
		resp, err := http.Get(srv.URL + "/readyz") //nolint:noctx // a test
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := get(); got != http.StatusOK {
		t.Errorf("ready: %d", got)
	}
	api.Drain()
	if got := get(); got != http.StatusServiceUnavailable {
		t.Errorf("draining: %d", got)
	}
}
