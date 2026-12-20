// Package httpapi is how a scenario is started and watched: POST /v1/runs, GET /v1/runs/{id}.
//
// There is no authentication: city-sim creates orders, so it must stay on the internal network
// of a lite or ephemeral environment and never be exposed where real customers are.
package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sync/atomic"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

// API serves the HTTP interface.
type API struct {
	runs     *app.Manager
	draining atomic.Bool
}

// New returns the API.
func New(runs *app.Manager) *API { return &API{runs: runs} }

// Drain makes readiness fail, so traffic stops arriving before the server does.
func (a *API) Drain() { a.draining.Store(true) }

// Handler returns the routes, instrumented.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if a.draining.Load() {
			write(w, http.StatusServiceUnavailable, map[string]string{"status": "draining"})
			return
		}
		write(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("POST /v1/runs", a.start)
	mux.HandleFunc("GET /v1/runs/{id}", a.get)
	return otelhttp.NewHandler(mux, "city-sim", otelhttp.WithFilter(func(r *http.Request) bool {
		return r.URL.Path != "/healthz" && r.URL.Path != "/readyz"
	}))
}

// scenarioName is all a name may be: it becomes part of a file name.
var scenarioName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,40}$`)

// start takes {"scenario": "<name>", "seed": <n>, "speed": <n>}; seed and speed are optional
// and replace the scenario's own.
func (a *API) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Scenario string  `json:"scenario"`
		Seed     int64   `json:"seed"`
		Speed    float64 `json:"speed"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || !scenarioName.MatchString(in.Scenario) {
		write(w, http.StatusBadRequest, errBody(`the body is {"scenario": "<name>"}, with optional "seed" and "speed"`))
		return
	}
	st, err := a.runs.StartNamed(in.Scenario, in.Seed, in.Speed)
	switch {
	case errors.Is(err, ports.ErrUnknownScenario):
		write(w, http.StatusNotFound, errBody("there is no scenario called "+in.Scenario))
	case errors.Is(err, app.ErrBusy):
		write(w, http.StatusConflict, errBody(err.Error()))
	case errors.Is(err, domain.ErrInvalidScenario):
		write(w, http.StatusUnprocessableEntity, errBody(err.Error()))
	case err != nil:
		write(w, http.StatusInternalServerError, errBody(err.Error()))
	default:
		w.Header().Set("Location", "/v1/runs/"+st.ID)
		write(w, http.StatusAccepted, st)
	}
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	st, ok := a.runs.Get(r.PathValue("id"))
	if !ok {
		write(w, http.StatusNotFound, errBody("no such run"))
		return
	}
	write(w, http.StatusOK, st)
}

func errBody(msg string) map[string]string { return map[string]string{"error": msg} }

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
