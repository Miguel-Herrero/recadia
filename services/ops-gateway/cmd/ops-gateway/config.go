package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"
)

// serviceName is replaced by `make new-service`.
const serviceName = "ops-gateway"

// config comes only from the environment. Defaults match the lite profile.
type config struct {
	HTTPAddr string
	// ReadDSN is the account that reads the databases of orders and dispatch: it can select the
	// columns the operations need and nothing else. AuditDSN is the one that adds to the audit log.
	ReadDSN    string
	AuditDSN   string
	OrdersDB   string
	DispatchDB string
	// MaskKey keys the pseudonyms of customers and couriers.
	MaskKey string
	// MaxRows and TimeLimit lower every operation's own limits; zero leaves them as they are.
	MaxRows         int
	TimeLimit       time.Duration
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
	required := func(key string) string {
		v := getenv(key)
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", key))
		}
		return v
	}
	dur := func(key string, def time.Duration) time.Duration {
		v := getenv(key)
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s: %q is not a positive duration", key, v))
			return def
		}
		return d
	}
	integer := func(key string) int {
		v := getenv(key)
		if v == "" {
			return 0
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("%s: %q is not a positive whole number", key, v))
			return 0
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

	c := config{
		HTTPAddr:        str("HTTP_ADDR", ":8080"),
		ReadDSN:         required("OPS_READ_DSN"),
		AuditDSN:        required("OPS_AUDIT_DSN"),
		OrdersDB:        str("OPS_ORDERS_DB", "recadia"),
		DispatchDB:      str("OPS_DISPATCH_DB", "recadia_dispatch"),
		MaskKey:         required("OPS_MASK_KEY"),
		MaxRows:         integer("OPS_MAX_ROWS"),
		ShutdownTimeout: dur("SHUTDOWN_TIMEOUT", 25*time.Second),
		DrainDelay:      dur("DRAIN_DELAY", 5*time.Second),
		OTLPExport:      boolean("OTEL_EXPORT") || getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "",
		Version:         str("VERSION", "dev"),
	}
	if getenv("OPS_TIME_LIMIT") != "" {
		c.TimeLimit = dur("OPS_TIME_LIMIT", 0)
	}
	if err := c.LogLevel.UnmarshalText([]byte(str("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	if c.MaskKey != "" && len(c.MaskKey) < 16 {
		errs = append(errs, errors.New("OPS_MASK_KEY must be at least 16 characters"))
	}
	if c.DrainDelay >= c.ShutdownTimeout {
		errs = append(errs, errors.New("DRAIN_DELAY must be shorter than SHUTDOWN_TIMEOUT"))
	}
	return c, errors.Join(errs...)
}
