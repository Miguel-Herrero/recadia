package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/app"
)

// serviceName is replaced by `make new-service`.
const serviceName = "dispatch"

// config comes only from the environment. Defaults match the lite profile.
type config struct {
	HTTPAddr        string
	GRPCAddr        string
	MySQLDSN        string
	NATSURL         string
	LocationURL     string
	LocationTimeout time.Duration
	// OrdersConsumer names the durable consumer of order events, and OrdersNewOnly starts a new
	// one at the end of the stream. Two services with the same name share the events between
	// them, so only one of them must use it; both knobs exist for tests that run beside a
	// dispatch that is already running.
	OrdersConsumer  string
	OrdersNewOnly   bool
	Dispatch        app.Config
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
	number := func(key string, def float64) float64 {
		v := getenv(key)
		if v == "" {
			return def
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("%s: %q is not a positive number", key, v))
		}
		return n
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

	d := app.DefaultConfig()
	d.OfferTTL = dur("OFFER_TTL", d.OfferTTL)
	d.RetryInterval = dur("RETRY_INTERVAL", d.RetryInterval)
	d.TickInterval = dur("TICK_INTERVAL", d.TickInterval)
	d.FirstOfferTarget = dur("FIRST_OFFER_TARGET", d.FirstOfferTarget)
	d.SearchRadiusMeters = number("SEARCH_RADIUS_M", d.SearchRadiusMeters)
	c := config{
		HTTPAddr:        str("HTTP_ADDR", ":8080"),
		GRPCAddr:        str("GRPC_ADDR", ":9090"),
		MySQLDSN:        getenv("MYSQL_DSN"),
		NATSURL:         str("NATS_URL", "nats://127.0.0.1:4222"),
		LocationURL:     str("COURIER_LOCATION_URL", "http://127.0.0.1:8081"),
		LocationTimeout: dur("COURIER_LOCATION_TIMEOUT", 2*time.Second),
		OrdersConsumer:  str("ORDERS_CONSUMER", serviceName+"-orders"),
		OrdersNewOnly:   boolean("ORDERS_NEW_ONLY"),
		Dispatch:        d,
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
	if d.OfferTTL <= 0 || d.RetryInterval <= 0 || d.TickInterval <= 0 || d.FirstOfferTarget <= 0 {
		errs = append(errs, errors.New("OFFER_TTL, RETRY_INTERVAL, TICK_INTERVAL and FIRST_OFFER_TARGET must be positive"))
	}
	return c, errors.Join(errs...)
}
