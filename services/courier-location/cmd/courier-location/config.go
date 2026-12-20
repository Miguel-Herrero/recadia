package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/app"
)

// serviceName is replaced by `make new-service`.
const serviceName = "courier-location"

// config comes only from the environment. Defaults match the lite profile.
type config struct {
	HTTPAddr        string
	RedisCacheAddr  string
	NATSURL         string
	Freshness       time.Duration
	Retention       time.Duration
	JanitorInterval time.Duration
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
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s: %q is not a positive duration", key, v))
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
		RedisCacheAddr:  str("REDIS_CACHE_ADDR", "127.0.0.1:6379"),
		NATSURL:         str("NATS_URL", "nats://127.0.0.1:4222"),
		Freshness:       dur("FRESHNESS", app.DefaultFreshness),
		Retention:       dur("RETENTION", app.DefaultRetention),
		JanitorInterval: dur("JANITOR_INTERVAL", time.Minute),
		ShutdownTimeout: dur("SHUTDOWN_TIMEOUT", 25*time.Second),
		DrainDelay:      dur("DRAIN_DELAY", 5*time.Second),
		OTLPExport:      boolean("OTEL_EXPORT") || getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "",
		Version:         str("VERSION", "dev"),
	}
	if err := c.LogLevel.UnmarshalText([]byte(str("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	if c.DrainDelay >= c.ShutdownTimeout {
		errs = append(errs, errors.New("DRAIN_DELAY must be shorter than SHUTDOWN_TIMEOUT"))
	}
	if c.JanitorInterval >= c.Retention {
		errs = append(errs, errors.New("JANITOR_INTERVAL must be shorter than RETENTION"))
	}
	if c.Freshness > c.Retention {
		errs = append(errs, errors.New("FRESHNESS must not be longer than RETENTION"))
	}
	return c, errors.Join(errs...)
}
