package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

// serviceName is replaced by `make new-service`.
const serviceName = "courier-location"

// maxLifetime is the longest a position may exist in storage after it was recorded.
const maxLifetime = time.Hour

// config comes only from the environment. Defaults match the lite profile.
type config struct {
	HTTPAddr        string
	GRPCAddr        string
	RedisAddr       string // the cache Redis: positions are rebuilt within seconds if it evicts them
	NATSURL         string
	Retention       time.Duration // how long a position is kept after it was recorded
	SweepInterval   time.Duration // how often positions older than Retention are deleted
	ShutdownTimeout time.Duration
	DrainDelay      time.Duration
	OTLPExport      bool
	LogLevel        slog.Level
	Version         string
}

func loadConfig(getenv func(string) string) (config, error) {
	var errs []error
	str := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	dur := func(key string, def time.Duration) time.Duration {
		v := getenv(key)
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			errs = append(errs, fmt.Errorf("%s: %q is not a duration", key, v))
		}
		return d
	}
	boolean := func(key string) bool {
		v := getenv(key)
		if v == "" {
			return false
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not a boolean", key, v))
		}
		return b
	}

	c := config{
		HTTPAddr:        str("HTTP_ADDR", ":8080"),
		GRPCAddr:        str("GRPC_ADDR", ":9090"),
		RedisAddr:       str("REDIS_ADDR", "127.0.0.1:6379"),
		NATSURL:         str("NATS_URL", "nats://127.0.0.1:4222"),
		Retention:       dur("POSITION_RETENTION", 30*time.Minute),
		SweepInterval:   dur("SWEEP_INTERVAL", time.Minute),
		ShutdownTimeout: dur("SHUTDOWN_TIMEOUT", 25*time.Second),
		DrainDelay:      dur("DRAIN_DELAY", 5*time.Second),
		OTLPExport:      boolean("OTEL_EXPORT") || getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "",
		Version:         str("VERSION", "dev"),
	}
	if err := c.LogLevel.UnmarshalText([]byte(str("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	// A position is personal data: it must be gone within an hour of being recorded.
	if c.SweepInterval <= 0 {
		errs = append(errs, errors.New("SWEEP_INTERVAL must be positive"))
	}
	if c.Retention < domain.FreshFor {
		errs = append(errs, fmt.Errorf("POSITION_RETENTION must be at least %s, the age after which a position stops counting", domain.FreshFor))
	}
	if c.Retention+c.SweepInterval > maxLifetime {
		errs = append(errs, fmt.Errorf("POSITION_RETENTION plus SWEEP_INTERVAL must not exceed %s", maxLifetime))
	}
	if c.DrainDelay >= c.ShutdownTimeout {
		errs = append(errs, errors.New("DRAIN_DELAY must be shorter than SHUTDOWN_TIMEOUT"))
	}
	return c, errors.Join(errs...)
}
