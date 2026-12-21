package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/scenariofiles"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

const serviceName = "city-sim"

// config is where the simulator plays: the lite profile's host ports unless the environment says otherwise.
type config struct {
	OrdersURL       string
	LocationURL     string
	DispatchURL     string
	NATSURL         string
	ScenariosDir    string
	HTTPAddr        string
	OTLPExport      bool
	ReportEvery     time.Duration
	ShutdownTimeout time.Duration
	DrainDelay      time.Duration
	LogLevel        slog.Level
	Version         string
}

func loadConfig(getenv func(string) string) (config, error) {
	str := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	var errs []error
	dur := func(key string, def, limit time.Duration) time.Duration {
		v := getenv(key)
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || (limit > 0 && d > limit) {
			bound := ""
			if limit > 0 {
				bound = " up to " + limit.String()
			}
			errs = append(errs, fmt.Errorf("%s must be a positive duration%s", key, bound))
			return def
		}
		return d
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(str("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	c := config{
		// ORDERS_HTTP_PORT and the like are the names of the lite profile's .env.
		OrdersURL:    str("ORDERS_URL", "http://127.0.0.1:"+str("ORDERS_HTTP_PORT", "8080")),
		LocationURL:  str("COURIER_LOCATION_URL", "http://127.0.0.1:"+str("COURIER_LOCATION_HTTP_PORT", "8081")),
		DispatchURL:  str("DISPATCH_URL", "http://127.0.0.1:"+str("DISPATCH_HTTP_PORT", "8082")),
		NATSURL:      str("NATS_URL", "nats://127.0.0.1:"+str("NATS_PORT", "4222")),
		ScenariosDir: str("SCENARIOS_DIR", "scenarios"),
		HTTPAddr:     str("HTTP_ADDR", ":8080"),
		OTLPExport:   getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" || getenv("OTEL_EXPORT") == "true",
		// courier-location forgets a position after 30 seconds.
		ReportEvery:     dur("REPORT_EVERY", 4*time.Second, 20*time.Second),
		ShutdownTimeout: dur("SHUTDOWN_TIMEOUT", 25*time.Second, 0),
		DrainDelay:      dur("DRAIN_DELAY", 5*time.Second, 0),
		LogLevel:        level,
		Version:         str("VERSION", "dev"),
	}
	return c, errors.Join(errs...)
}

// scenarioFlags are the flags of the commands that take one scenario: which, and the two
// settings an evidence script changes to show what depends on them.
type scenarioFlags struct {
	scenario string
	seed     int64
	speed    float64
}

func (f *scenarioFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.scenario, "scenario", "", "scenario name or file (required)")
	fs.Int64Var(&f.seed, "seed", 0, "replace the scenario's seed")
	fs.Float64Var(&f.speed, "speed", 0, "replace the scenario's speed")
}

// load reads the scenario: a name in the scenarios directory, or a file.
func (f scenarioFlags) load(c config) (domain.Scenario, error) {
	if f.scenario == "" {
		return domain.Scenario{}, errors.New("-scenario is required (a name in " + c.ScenariosDir + " or a file)")
	}
	if strings.ContainsAny(f.scenario, `/\`) || strings.HasSuffix(f.scenario, ".json") {
		s, err := scenariofiles.Read(f.scenario)
		if err != nil {
			return domain.Scenario{}, err
		}
		return scenariofiles.Override(s, f.seed, f.speed)
	}
	s, err := scenariofiles.Dir(c.ScenariosDir).Load(f.scenario, f.seed, f.speed)
	if errors.Is(err, ports.ErrUnknownScenario) {
		return domain.Scenario{}, fmt.Errorf("no scenario %q in %s", f.scenario, c.ScenariosDir)
	}
	return s, err
}
