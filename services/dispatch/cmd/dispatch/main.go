// Command dispatch is the service entry point: configuration, wiring and lifecycle only.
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

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/courierlocation"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/grpcapi"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/app"
)

const (
	// ordersStream is owned by the orders service; dispatch only reads it.
	ordersStream = "ORDERS"
	// orderEvents matches orders.order.<state>.v1; states dispatch does not care about are acknowledged and ignored.
	orderEvents = "orders.order.*.v1"
	// dispatchStream holds the events dispatch publishes.
	dispatchStream = "DISPATCH"
	dispatchEvents = "dispatch.>"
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
	db, err := mysql.Open(ctx, cfg.MySQLDSN)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	nc, err := nats.Connect(cfg.NATSURL, nats.Name(serviceName), nats.Timeout(5*time.Second), nats.MaxReconnects(-1))
	if err != nil {
		return fmt.Errorf("connect NATS: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("JetStream: %w", err)
	}
	if _, err := natsbus.EnsureStream(ctx, js, dispatchStream, dispatchEvents); err != nil {
		return err
	}
	orders, err := natsbus.WaitForStream(ctx, js, ordersStream, log)
	if err != nil {
		return err
	}

	// Adapters and use cases.
	store := mysql.NewStore(db)
	couriers, err := courierlocation.New(courierlocation.Config{
		BaseURL: cfg.LocationURL, Timeout: cfg.LocationTimeout, MaxAttempts: 3,
		BaseBackoff: 50 * time.Millisecond, MaxBackoff: 500 * time.Millisecond, RetryRatio: 0.1,
	}, nil)
	if err != nil {
		return err
	}
	meter := otel.Meter(serviceName)
	firstOffers, err := telemetry.NewFirstOffers(meter)
	if err != nil {
		return err
	}
	dispatcher, err := app.New(app.Deps{Store: store, Couriers: couriers, Metrics: firstOffers, IDs: uuidGen{}, Log: log, Config: cfg.Dispatch})
	if err != nil {
		return err
	}

	// Inbound: HTTP, gRPC, order events, the dispatch loop, the outbox relay.
	health := httpapi.NewHealth(2*time.Second,
		httpapi.Check{Name: "mysql", Fn: db.PingContext},
		httpapi.Check{Name: "nats", Fn: func(context.Context) error {
			if !nc.IsConnected() {
				return errors.New("not connected")
			}
			return nil
		}},
	)
	httpSrv := httpapi.NewServer(cfg.HTTPAddr, httpapi.NewHandler(dispatcher, health, log))
	grpcSrv, grpcHealth := grpcapi.NewServer()
	consumer, err := natsbus.Consume(ctx, nc, orders, natsbus.ConsumerConfig{
		Durable: cfg.OrdersConsumer, Subject: orderEvents, MaxDeliver: 10, AckWait: 30 * time.Second, Backoff: 5 * time.Second,
		NewOnly: cfg.OrdersNewOnly,
	}, dispatcher.HandleOrderEvent, log)
	if err != nil {
		return err
	}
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
	if err := telemetry.RegisterOutboxAge(meter, serviceName, log, store.OldestPendingAge); err != nil {
		return err
	}
	if err := telemetry.RegisterUnassignedAge(meter, log, time.Now, store.OldestUnassigned); err != nil {
		return err
	}
	// The loop and the relay outlive the servers: they finish their round, then stop.
	workCtx, stopWork := context.WithCancel(context.WithoutCancel(ctx))
	relay := &app.Relay{Outbox: store, Publisher: natsbus.NewPublisher(js), BatchSize: 100, Interval: 200 * time.Millisecond, Log: log}
	loopDone, relayDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(loopDone); dispatcher.Run(workCtx) }()
	go func() { defer close(relayDone); relay.Run(workCtx) }()
	grpcHealth.SetServing()
	log.InfoContext(ctx, "started", "http", cfg.HTTPAddr, "grpc", cfg.GRPCAddr, "version", cfg.Version)

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutdown requested")
	case runErr = <-serveErr:
		log.Error("server failed, shutting down", "error", runErr)
	}

	// Graceful shutdown: stop being ready, let load balancers notice, then
	// stop taking work and finish what is in flight, outside in.
	health.Drain()
	grpcHealth.Drain()
	time.Sleep(cfg.DrainDelay)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout-cfg.DrainDelay)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("HTTP shutdown: %w", err))
	}
	grpcSrv.GracefulStop()
	consumer.Drain()
	<-consumer.Closed()
	stopWork()
	<-loopDone
	<-relayDone
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("telemetry shutdown: %w", err))
	}
	log.Info("stopped")
	return runErr
}
