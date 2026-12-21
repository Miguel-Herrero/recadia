package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

// ErrBusy is returned when a run is asked for while another is being played: a city has one
// evening at a time, and two at once would show up in each other's numbers.
var ErrBusy = errors.New("a scenario is already being played")

// State of a run.
type State string

// States a run goes through.
const (
	Running State = "running"
	Passed  State = "passed"
	Failed  State = "failed" // played to the end, and what the scenario checks was not met
	Errored State = "error"  // could not be played
)

// RunStatus is what is known about a run, while it is played and after.
type RunStatus struct {
	ID         string     `json:"id"`
	Scenario   string     `json:"scenario"`
	State      State      `json:"state"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Seed       int64      `json:"seed"`
	Orders     int        `json:"orders_planned"`
	Wall       string     `json:"expected_duration"`
	Problems   []string   `json:"problems,omitempty"`
	Error      string     `json:"error,omitempty"`
	// Summary is the report as text, once the run is over.
	Summary []string `json:"summary,omitempty"`
}

// Manager plays one scenario at a time, in the background, and remembers how the last ones went.
type Manager struct {
	ManagerDeps

	ctx    context.Context //nolint:containedctx // the lifetime of the server: runs end with it
	mu     sync.Mutex
	wg     sync.WaitGroup
	active string
	runs   map[string]*RunStatus
	order  []string
}

// ManagerDeps is what a manager needs.
type ManagerDeps struct {
	// Scenarios finds a scenario by name.
	Scenarios ports.Scenarios
	// Build makes the runner of a planned scenario.
	Build func(sc domain.Scenario, plan domain.Plan, runID string) (*Runner, error)
	// NewID returns a run id.
	NewID func() (string, error)
}

const keepRuns = 20

// NewManager returns a manager whose runs end when ctx does.
func NewManager(ctx context.Context, deps ManagerDeps) *Manager {
	return &Manager{ManagerDeps: deps, ctx: ctx, runs: map[string]*RunStatus{}}
}

// StartNamed plays the scenario of that name; a non-zero seed or speed replaces the scenario's own.
// It returns ports.ErrUnknownScenario for a name no scenario has.
func (m *Manager) StartNamed(name string, seed int64, speed float64) (RunStatus, error) {
	sc, err := m.Scenarios.Load(name, seed, speed)
	if err != nil {
		return RunStatus{}, err
	}
	return m.Start(sc)
}

// Start plans the scenario and plays it in the background.
func (m *Manager) Start(sc domain.Scenario) (RunStatus, error) {
	plan, err := domain.NewPlan(sc)
	if err != nil {
		return RunStatus{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != "" {
		return RunStatus{}, fmt.Errorf("%w (run %s)", ErrBusy, m.active)
	}
	id, err := m.NewID()
	if err != nil {
		return RunStatus{}, err
	}
	runner, err := m.Build(sc, plan, id)
	if err != nil {
		return RunStatus{}, err
	}
	st := &RunStatus{
		ID: id, Scenario: sc.Name, State: Running, StartedAt: time.Now().UTC(), Seed: sc.Seed,
		Orders: len(plan.Orders), Wall: sc.WallClock().Round(time.Second).String(),
	}
	m.runs[id] = st
	m.order = append(m.order, id)
	for len(m.order) > keepRuns {
		delete(m.runs, m.order[0])
		m.order = m.order[1:]
	}
	m.active = id
	m.wg.Go(func() { m.play(runner, st) })
	return *st, nil
}

func (m *Manager) play(r *Runner, st *RunStatus) {
	rep, err := r.Run(m.ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	st.FinishedAt = &now
	m.active = ""
	if err != nil {
		st.State, st.Error = Errored, err.Error()
		return
	}
	st.Summary = rep.Lines(r.Scenario.Checks)
	st.Problems = rep.Verify(r.Scenario.Checks)
	st.State = Passed
	if len(st.Problems) > 0 {
		st.State = Failed
	}
}

// Get returns a run by id.
func (m *Manager) Get(id string) (RunStatus, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.runs[id]
	if !ok {
		return RunStatus{}, false
	}
	return *st, true
}

// Active is how many runs are being played: 0 or 1.
func (m *Manager) Active() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == "" {
		return 0
	}
	return 1
}

// Wait blocks until the run being played, if any, is over.
func (m *Manager) Wait() { m.wg.Wait() }
