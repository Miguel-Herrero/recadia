// Command courier-location is the service entry point: configuration, wiring and lifecycle only.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/valkey"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/app"
)

const (
	streamName    = "LOCATIONS"
	subjectPrefix = "locations"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := probe(context.Background(), os.Getenv); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("exit", "error", err)
		os.Exit(1)
	}
}

type uuidGen struct{}

func (uuidGen) NewID() string { return uuid.NewString() }

func run() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	log := telemetry.NewLogger(os.Stdout, cfg.LogLevel, serviceName)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTelemetry, err := telemetry.Setup(ctx, telemetry.Config{ServiceName: serviceName, Version: cfg.Version, Export: cfg.OTLPExport})
	if err != nil {
		return err
	}

	// Dependencies.
	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.RedisCacheAddr, DialTimeout: 2 * time.Second,
		ReadTimeout: time.Second, WriteTimeout: time.Second,
	})
	defer func() { _ = rdb.Close() }()
	nc, err := nats.Connect(cfg.NATSURL, nats.Name(serviceName), nats.Timeout(5*time.Second), nats.MaxReconnects(-1))
	if err != nil {
		return fmt.Errorf("connect NATS: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("JetStream: %w", err)
	}
	// Positions are personal data: the stream keeps them no longer than storage does.
	if _, err := natsbus.EnsureStream(ctx, js, streamName, subjectPrefix, cfg.Retention); err != nil {
		return err
	}

	// Adapters and use cases.
	positions := valkey.NewPositions(rdb)
	svc, err := app.New(app.Deps{
		Positions: positions, Publisher: natsbus.NewPublisher(js, subjectPrefix),
		IDs: uuidGen{}, Freshness: cfg.Freshness, Log: log,
	})
	if err != nil {
		return err
	}
	janitor := &app.Janitor{Positions: positions, Retention: cfg.Retention, Interval: cfg.JanitorInterval, Now: time.Now, Log: log}

	// Inbound: HTTP; background: the janitor.
	health := httpapi.NewHealth(2*time.Second,
		httpapi.Check{Name: "valkey", Fn: func(ctx context.Context) error { return rdb.Ping(ctx).Err() }},
		httpapi.Check{Name: "nats", Fn: func(context.Context) error {
			if !nc.IsConnected() {
				return errors.New("not connected")
			}
			return nil
		}},
	)
	httpSrv := httpapi.NewServer(cfg.HTTPAddr, httpapi.NewHandler(svc, health, log))
	serveErr := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("HTTP server: %w", err)
		}
	}()
	janitorCtx, stopJanitor := context.WithCancel(context.WithoutCancel(ctx))
	janitorDone := make(chan struct{})
	go func() { defer close(janitorDone); janitor.Run(janitorCtx) }()
	log.InfoContext(ctx, "started", "http", cfg.HTTPAddr, "freshness", cfg.Freshness.String(),
		"retention", cfg.Retention.String(), "version", cfg.Version)

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutdown requested")
	case runErr = <-serveErr:
		log.Error("server failed, shutting down", "error", runErr)
	}

	// Graceful shutdown: stop being ready, let load balancers notice, then
	// stop taking work and finish what is in flight.
	health.Drain()
	time.Sleep(cfg.DrainDelay)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout-cfg.DrainDelay)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("HTTP shutdown: %w", err))
	}
	stopJanitor()
	<-janitorDone
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("telemetry shutdown: %w", err))
	}
	log.Info("stopped")
	return runErr
}
