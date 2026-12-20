// Command courier-location is the service entry point: configuration, wiring and lifecycle only.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/grpcapi"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/redisstore"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/app"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

const (
	streamName    = "COURIER_LOCATION"
	subjectFilter = "courier-location.>"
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
		Addr: cfg.RedisAddr, DialTimeout: 2 * time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, PoolSize: 20,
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
	if _, err := natsbus.EnsureStream(ctx, js, streamName, subjectFilter); err != nil {
		return err
	}

	// Adapters and use cases.
	metrics, err := telemetry.NewMetrics(otel.Meter(serviceName))
	if err != nil {
		return err
	}
	store := redisstore.New(rdb)
	publisher := natsbus.NewPublisher(js, domain.EventType, metrics.EventDropped, log)
	svc, err := app.New(app.Deps{Store: store, Publisher: publisher, Metrics: metrics, Log: log})
	if err != nil {
		return err
	}

	// Inbound: HTTP, gRPC health, the sweeper that deletes expired positions.
	health := httpapi.NewHealth(2*time.Second,
		httpapi.Check{Name: "redis", Fn: func(ctx context.Context) error { return rdb.Ping(ctx).Err() }},
		httpapi.Check{Name: "nats", Fn: func(context.Context) error {
			if !nc.IsConnected() {
				return errors.New("not connected")
			}
			return nil
		}},
	)
	httpSrv := httpapi.NewServer(cfg.HTTPAddr, httpapi.NewHandler(svc, health, log))
	grpcSrv, grpcHealth := grpcapi.NewServer()
	grpcLis, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen gRPC: %w", err)
	}
	serveErr := make(chan error, 2)
	go func() {
		if err := httpSrv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("HTTP server: %w", err)
		}
	}()
	go func() {
		if err := grpcSrv.Serve(grpcLis); err != nil {
			serveErr <- fmt.Errorf("gRPC server: %w", err)
		}
	}()
	sweepCtx, stopSweeper := context.WithCancel(context.WithoutCancel(ctx))
	sweeperDone := make(chan struct{})
	go func() { defer close(sweeperDone); store.RunSweeper(sweepCtx, cfg.Retention, cfg.SweepInterval, log) }()
	grpcHealth.SetServing()
	log.InfoContext(ctx, "started", "http", cfg.HTTPAddr, "grpc", cfg.GRPCAddr, "version", cfg.Version,
		"retention", cfg.Retention.String(), "sweep_interval", cfg.SweepInterval.String())

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutdown requested")
	case runErr = <-serveErr:
		log.Error("server failed, shutting down", "error", runErr)
	}

	// Graceful shutdown: stop being ready, let load balancers notice, then stop
	// taking positions, publish what is queued and stop the sweeper, outside in.
	health.Drain()
	grpcHealth.Drain()
	time.Sleep(cfg.DrainDelay)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout-cfg.DrainDelay)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("HTTP shutdown: %w", err))
	}
	grpcSrv.GracefulStop()
	publisher.Close()
	stopSweeper()
	<-sweeperDone
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("telemetry shutdown: %w", err))
	}
	log.Info("stopped")
	return runErr
}
