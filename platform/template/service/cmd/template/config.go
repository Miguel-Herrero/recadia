package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"
)

// serviceName is replaced by `make new-service`.
const serviceName = "template"

// config comes only from the environment. Defaults match the lite profile.
type config struct {
	HTTPAddr        string
	GRPCAddr        string
	MySQLDSN        string
	RedisQueueAddr  string
	NATSURL         string
	ProviderURL     string // empty: use the fake provider
	ProviderTimeout time.Duration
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
		MySQLDSN:        getenv("MYSQL_DSN"),
		RedisQueueAddr:  str("REDIS_QUEUE_ADDR", "127.0.0.1:6380"),
		NATSURL:         str("NATS_URL", "nats://127.0.0.1:4222"),
		ProviderURL:     getenv("PROVIDER_URL"),
		ProviderTimeout: dur("PROVIDER_TIMEOUT", 2*time.Second),
		ShutdownTimeout: dur("SHUTDOWN_TIMEOUT", 25*time.Second),
		DrainDelay:      dur("DRAIN_DELAY", 5*time.Second),
		OTLPExport:      boolean("OTEL_EXPORT") || getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "",
		Version:         str("VERSION", "dev"),
	}
	if err := c.LogLevel.UnmarshalText([]byte(str("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	if c.MySQLDSN == "" {
		errs = append(errs, errors.New("MYSQL_DSN is required"))
	}
	if c.DrainDelay >= c.ShutdownTimeout {
		errs = append(errs, errors.New("DRAIN_DELAY must be shorter than SHUTDOWN_TIMEOUT"))
	}
	return c, errors.Join(errs...)
}
