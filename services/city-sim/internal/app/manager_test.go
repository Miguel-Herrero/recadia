package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
)

func TestOneRunAtATimeAndItsOutcomeIsKept(t *testing.T) {
	r, city := setup(t, "30s")
	n := 0
	m := app.NewManager(context.Background(), app.ManagerDeps{
		Build: func(domain.Scenario, domain.Plan, string) (*app.Runner, error) { return r, nil },
		NewID: func() (string, error) { n++; return fmt.Sprintf("run-%d", n), nil },
	})

	st, err := m.Start(r.Scenario)
	if err != nil || st.State != app.Running || st.Orders != len(r.Plan.Orders) {
		t.Fatalf("start: %+v %v", st, err)
	}
	if _, err := m.Start(r.Scenario); !errors.Is(err, app.ErrBusy) {
		t.Errorf("a second run while one is played: %v", err)
	}
	if m.Active() != 1 {
		t.Error("the run is not active")
	}
	m.Wait()
	city.Wait()
	got, ok := m.Get(st.ID)
	if !ok || got.State != app.Passed || got.FinishedAt == nil || len(got.Problems) != 0 {
		t.Fatalf("after the run: %+v", got)
	}
	if len(got.Summary) == 0 || m.Active() != 0 {
		t.Errorf("summary %v, active %d", got.Summary, m.Active())
	}
	if _, ok := m.Get("nope"); ok {
		t.Error("a run that never was")
	}
}

func TestARunThatCannotBeBuiltIsNotStarted(t *testing.T) {
	r, _ := setup(t, "30s")
	m := app.NewManager(context.Background(), app.ManagerDeps{
		Build: func(domain.Scenario, domain.Plan, string) (*app.Runner, error) { return nil, errors.New("no metrics") },
		NewID: func() (string, error) { return "x", nil },
	})
	if _, err := m.Start(r.Scenario); err == nil {
		t.Fatal("started")
	}
	if m.Active() != 0 {
		t.Error("a run that never started is active")
	}
}
