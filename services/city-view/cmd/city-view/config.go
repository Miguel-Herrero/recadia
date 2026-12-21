package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/app"
)

// serviceName is replaced by `make new-service`.
const serviceName = "city-view"

// The default tile provider is OpenStreetMap's own server, whose usage policy
// (https://operations.osmfoundation.org/policies/tiles/) allows light use by a page like this one
// as long as the attribution is shown and the page's origin is sent as the Referer. Anything
// heavier, or a deployment that is not a laptop, needs another provider: see ADR 0017.
const (
	defaultTileURL     = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
	defaultAttribution = `© <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener">OpenStreetMap</a> contributors`
)

// config comes only from the environment. Defaults match the lite profile.
type config struct {
	HTTPAddr        string
	NATSURL         string
	Map             httpapi.Map
	View            app.Settings
	Replay          time.Duration // how far back the view reads to know the city when it starts
	ReadyGrace      time.Duration // how long readiness waits for that history before giving up on it
	FlushEvery      time.Duration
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
			return def
		}
		return d
	}
	integer := func(key string, def, lo, hi int) int {
		v := getenv(key)
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			errs = append(errs, fmt.Errorf("%s: %q is not a whole number from %d to %d", key, v, lo, hi))
			return def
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

	set := app.DefaultSettings()
	set.StaleAfter = dur("STALE_AFTER", set.StaleAfter)
	set.MaxClients = integer("MAX_CLIENTS", set.MaxClients, 1, 1000)
	c := config{
		HTTPAddr: str("HTTP_ADDR", ":8080"),
		NATSURL:  str("NATS_URL", "nats://127.0.0.1:4222"),
		Map: httpapi.Map{
			TileURL:     str("TILE_URL", defaultTileURL),
			Attribution: str("TILE_ATTRIBUTION", defaultAttribution),
			MaxZoom:     integer("TILE_MAX_ZOOM", 19, 1, 22),
			Zoom:        float64(integer("MAP_ZOOM", 12, 1, 19)),
		},
		View:            set,
		Replay:          dur("REPLAY", 6*time.Hour),
		ReadyGrace:      dur("READY_GRACE", 30*time.Second),
		FlushEvery:      250 * time.Millisecond,
		ShutdownTimeout: dur("SHUTDOWN_TIMEOUT", 25*time.Second),
		DrainDelay:      dur("DRAIN_DELAY", 5*time.Second),
		OTLPExport:      boolean("OTEL_EXPORT") || getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "",
		Version:         str("VERSION", "dev"),
	}
	// Madrid, where the simulator plays unless a scenario says otherwise.
	lat, lng, err := parseCenter(str("MAP_CENTER", "40.4168,-3.7038"))
	if err != nil {
		errs = append(errs, err)
	}
	c.Map.Center = [2]float64{lat, lng}
	if err := c.LogLevel.UnmarshalText([]byte(str("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	for _, p := range []string{"{z}", "{x}", "{y}"} {
		if !strings.Contains(c.Map.TileURL, p) {
			errs = append(errs, fmt.Errorf("TILE_URL must contain %s", p))
		}
	}
	if !strings.HasPrefix(c.Map.TileURL, "https://") && !strings.HasPrefix(c.Map.TileURL, "http://") {
		errs = append(errs, errors.New("TILE_URL must be an http or https URL"))
	}
	if strings.TrimSpace(c.Map.Attribution) == "" {
		errs = append(errs, errors.New("TILE_ATTRIBUTION must not be empty: a tile provider's policy asks for it to be shown"))
	}
	if c.DrainDelay >= c.ShutdownTimeout {
		errs = append(errs, errors.New("DRAIN_DELAY must be shorter than SHUTDOWN_TIMEOUT"))
	}
	return c, errors.Join(errs...)
}

func parseCenter(s string) (lat, lng float64, err error) {
	parts := strings.Split(s, ",")
	if len(parts) == 2 {
		lat, err = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		if err == nil {
			lng, err = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		}
	} else {
		err = errors.New("not two numbers")
	}
	if err != nil || lat < -85 || lat > 85 || lng < -180 || lng > 180 {
		return 0, 0, fmt.Errorf("MAP_CENTER: %q is not \"lat,lng\"", s)
	}
	return lat, lng, nil
}
