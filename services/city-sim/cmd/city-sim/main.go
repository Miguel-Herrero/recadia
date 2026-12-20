// Command city-sim plays a simulated evening in a city against the real services: customers
// ordering, shops accepting, couriers moving and delivering. A scenario file says what the
// evening is; its seed decides everything else, so the same seed always plans the same actions.
//
//	city-sim serve                                    the service: POST /v1/runs {"scenario": "<name>"} plays one
//	city-sim validate [-dir scenarios] [file ...]     check scenario files
//	city-sim plan -scenario <name|file> [-seed n]     print the plan of actions and its digest, call nothing
//	city-sim run  -scenario <name|file> [-seed n] [-speed n]   play one now and exit
//	city-sim healthcheck                              for the container's health check
//
// `make sim SCENARIO=<name>` plays one against the lite profile.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"go.opentelemetry.io/otel"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/httpsvc"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/natsfeed"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/scenariofiles"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
)

// say and sayln write to a stream whose failure there is nothing to do about.
func say(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
func sayln(w io.Writer, a ...any)              { _, _ = fmt.Fprintln(w, a...) }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	code := realMain(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func realMain(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	if len(args) == 0 {
		sayln(errOut, "usage: city-sim serve|validate|plan|run|healthcheck [flags]")
		return 2
	}
	cfg, err := loadConfig(getenv)
	if err != nil {
		sayln(errOut, "config:", err)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "serve":
		err = serve(ctx, cfg, out)
	case "healthcheck":
		err = healthcheck(ctx, cfg)
	case "validate":
		err = validate(cfg, rest, out)
	case "plan":
		err = plan(cfg, rest, out)
	case "run":
		err = play(ctx, cfg, rest, out)
	default:
		say(errOut, "unknown command %q: serve, validate, plan, run or healthcheck\n", cmd)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 2
	default:
		sayln(errOut, "FAIL:", err)
		return 1
	}
}

// validate checks scenario files: the ones named, or every one in the scenarios directory.
func validate(cfg config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	dir := fs.String("dir", cfg.ScenariosDir, "directory of scenarios, when no file is named")
	if err := fs.Parse(args); err != nil {
		return err
	}
	files := fs.Args()
	if len(files) == 0 {
		var err error
		if files, err = filepath.Glob(filepath.Join(*dir, "*.json")); err != nil {
			return err
		}
		sort.Strings(files)
	}
	if len(files) == 0 {
		return fmt.Errorf("no scenario files in %s", *dir)
	}
	var errs []error
	for _, f := range files {
		s, err := scenariofiles.Read(f)
		if err == nil && filepath.Base(f) != s.Name+".json" {
			err = fmt.Errorf("%s: the file must be called %s.json after its name", f, s.Name)
		}
		var p domain.Plan
		if err == nil {
			p, err = domain.NewPlan(s)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		say(out, "ok %s: %s, seed %d, %s simulated at %gx (%s real), scale %g, %d couriers, %d orders planned\n",
			s.Name, s.City, s.Seed, s.Duration.Std(), s.Speed, s.WallClock().Round(time.Second), s.Scale, len(p.Couriers), len(p.Orders))
	}
	return errors.Join(errs...)
}

// plan prints the plan of a scenario. Nothing is called and the clock is not read, so what it
// prints depends on the scenario and its seed alone.
func plan(cfg config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	var sf scenarioFlags
	sf.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, err := sf.load(cfg)
	if err != nil {
		return err
	}
	p, err := domain.NewPlan(s)
	if err != nil {
		return err
	}
	say(out, "plan %s seed %d: %d couriers, %d orders, digest %s\n", p.Scenario, p.Seed, len(p.Couriers), len(p.Orders), p.Digest())
	for _, l := range p.Lines() {
		sayln(out, l)
	}
	return nil
}

// world is what runs need and every run shares: the bus connection and the metrics.
type world struct {
	cfg  config
	feed *natsfeed.Feed
	log  *slog.Logger
}

func newWorld(cfg config, log *slog.Logger) (*world, error) {
	feed, err := natsfeed.Connect(cfg.NATSURL)
	if err != nil {
		return nil, err
	}
	return &world{cfg: cfg, feed: feed, log: log}, nil
}

// build makes the runner of one run, with its own counters.
func (w *world) build(s domain.Scenario, p domain.Plan, runID string) (*app.Runner, error) {
	metrics, err := telemetry.NewMetrics(otel.Meter(serviceName), s.Name, runID)
	if err != nil {
		return nil, err
	}
	return &app.Runner{
		Services: app.Services{
			Orders:   httpsvc.NewOrders(w.cfg.OrdersURL, s.City),
			Fleet:    httpsvc.NewFleet(w.cfg.LocationURL),
			Dispatch: httpsvc.NewDispatch(w.cfg.DispatchURL),
			Feed:     w.feed,
			Metrics:  metrics,
			Log:      w.log,
		},
		Scenario: s, Plan: p, RunID: runID, ReportEvery: w.cfg.ReportEvery, Drain: app.DefaultDrain(s),
	}, nil
}

// startTelemetry sets up traces and metrics. The function it returns flushes them, and must be
// called once the work is over, even when ctx has been cancelled by then.
func startTelemetry(ctx context.Context, cfg config) (func(), error) {
	shutdown, err := telemetry.Setup(ctx, telemetry.Config{ServiceName: serviceName, Version: cfg.Version, Export: cfg.OTLPExport})
	if err != nil {
		return nil, err
	}
	detached := context.WithoutCancel(ctx)
	return func() {
		fctx, cancel := context.WithTimeout(detached, 20*time.Second)
		defer cancel()
		if err := shutdown(fctx); err != nil {
			sayln(os.Stderr, "telemetry: flushing metrics failed:", err)
		}
	}, nil
}

// play runs the scenario now, against the services, and judges it by its checks.
func play(ctx context.Context, cfg config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var sf scenarioFlags
	sf.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, err := sf.load(cfg)
	if err != nil {
		return err
	}
	p, err := domain.NewPlan(s)
	if err != nil {
		return err
	}
	runID, err := newRunID()
	if err != nil {
		return err
	}
	flush, err := startTelemetry(ctx, cfg)
	if err != nil {
		return err
	}
	defer flush()
	w, err := newWorld(cfg, telemetry.NewLogger(os.Stderr, slog.LevelWarn, serviceName))
	if err != nil {
		return err
	}
	defer w.feed.Close()
	r, err := w.build(s, p, runID)
	if err != nil {
		return err
	}
	say(out, "run %s of %s: %s, seed %d, %d couriers, %d orders planned, %s simulated in about %s\n",
		runID, s.Name, s.City, s.Seed, len(p.Couriers), len(p.Orders), s.Duration.Std(), s.WallClock().Round(time.Second))
	rep, err := r.Run(ctx)
	if err != nil {
		return err
	}
	for _, l := range rep.Lines(s.Checks) {
		sayln(out, l)
	}
	if problems := rep.Verify(s.Checks); len(problems) > 0 {
		for _, p := range problems {
			sayln(out, "CHECK FAILED:", p)
		}
		return fmt.Errorf("%d checks failed", len(problems))
	}
	sayln(out, "PASS")
	return nil
}

// serve is the service: it plays a scenario when asked, one at a time, and otherwise waits.
func serve(ctx context.Context, cfg config, out io.Writer) error {
	log := telemetry.NewLogger(out, cfg.LogLevel, serviceName)
	flush, err := startTelemetry(ctx, cfg)
	if err != nil {
		return err
	}
	defer flush()
	w, err := newWorld(cfg, log)
	if err != nil {
		return err
	}
	defer w.feed.Close()

	mgr := app.NewManager(ctx, app.ManagerDeps{Scenarios: scenariofiles.Dir(cfg.ScenariosDir), Build: w.build, NewID: newRunID})
	if err := telemetry.RegisterActiveRuns(otel.Meter(serviceName), mgr.Active); err != nil {
		return err
	}
	api := httpapi.New(mgr)
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", cfg.HTTPAddr, "scenarios", cfg.ScenariosDir)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	api.Drain()
	time.Sleep(cfg.DrainDelay)
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	err = srv.Shutdown(sctx)
	mgr.Wait() // the run in progress was told to stop with ctx
	return err
}

// healthcheck asks the local server if it is ready: a distroless image has no curl.
func healthcheck(ctx context.Context, cfg config) error {
	_, port, err := net.SplitHostPort(cfg.HTTPAddr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/readyz", http.NoBody)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readyz: %s", resp.Status)
	}
	return nil
}

func newRunID() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
