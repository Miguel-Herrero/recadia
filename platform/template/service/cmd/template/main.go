// Command template is the service entry point: configuration, wiring and lifecycle only.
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
	"github.com/hibiken/asynq"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/asynqtask"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/grpcapi"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/natsbus"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/provider"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/app"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/ports"
)

const (
	streamName    = "ITEMS"
	subjectPrefix = "items"
	taskQueue     = serviceName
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
	redisOpt := asynq.RedisClientOpt{Addr: cfg.RedisQueueAddr, DialTimeout: 5 * time.Second}
	redisPing := redis.NewClient(&redis.Options{Addr: cfg.RedisQueueAddr, DialTimeout: 2 * time.Second})
	defer func() { _ = redisPing.Close() }()
	nc, err := nats.Connect(cfg.NATSURL, nats.Name(serviceName), nats.Timeout(5*time.Second), nats.MaxReconnects(-1))
	if err != nil {
		return fmt.Errorf("connect NATS: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("JetStream: %w", err)
	}
	stream, err := natsbus.EnsureStream(ctx, js, streamName, subjectPrefix)
	if err != nil {
		return err
	}

	// Adapters and use cases.
	store := mysql.NewStore(db)
	queue := asynqtask.NewQueue(redisOpt, taskQueue)
	defer func() { _ = queue.Close() }()
	var categorizer ports.Categorizer = provider.Fake{}
	if cfg.ProviderURL != "" {
		categorizer, err = provider.New(provider.Config{
			BaseURL: cfg.ProviderURL, Timeout: cfg.ProviderTimeout, MaxAttempts: 3,
			BaseBackoff: 100 * time.Millisecond, MaxBackoff: 2 * time.Second, RetryRatio: 0.1,
		}, nil)
		if err != nil {
			return err
		}
	}
	svc, err := app.New(app.Deps{Items: store, Projections: store, Tasks: queue, Categorizer: categorizer, IDs: uuidGen{}, Log: log})
	if err != nil {
		return err
	}

	// Inbound: HTTP, gRPC, task worker, event consumer, outbox relay.
	health := httpapi.NewHealth(2*time.Second,
		httpapi.Check{Name: "mysql", Fn: db.PingContext},
		httpapi.Check{Name: "redis", Fn: func(ctx context.Context) error { return redisPing.Ping(ctx).Err() }},
		httpapi.Check{Name: "nats", Fn: func(context.Context) error {
			if !nc.IsConnected() {
				return errors.New("not connected")
			}
			return nil
		}},
	)
	httpSrv := httpapi.NewServer(cfg.HTTPAddr, httpapi.NewHandler(svc, health, log))
	grpcSrv, grpcHealth := grpcapi.NewServer()
	worker, mux, err := asynqtask.NewWorker(redisOpt, taskQueue, 10, svc, log)
	if err != nil {
		return err
	}
	consumer, err := natsbus.Consume(ctx, nc, stream, natsbus.ConsumerConfig{
		Durable: serviceName + "-" + app.ProjectionConsumer, Subject: natsbus.Subject(subjectPrefix, domain.ItemCreatedType),
		MaxDeliver: 10, AckWait: 30 * time.Second, Backoff: 5 * time.Second,
	}, svc.HandleItemCreated, log)
	if err != nil {
		return err
	}
	grpcLis, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen gRPC: %w", err)
	}
	serveErr := make(chan error, 3)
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
	if err := worker.Start(mux); err != nil {
		return fmt.Errorf("task worker: %w", err)
	}
	if err := telemetry.RegisterOutboxAge(otel.Meter(serviceName), serviceName, log, store.OldestPendingAge); err != nil {
		return err
	}
	relay := &app.Relay{Outbox: store, Publisher: natsbus.NewPublisher(js, subjectPrefix), BatchSize: 100, Interval: time.Second, Log: log}
	relayCtx, stopRelay := context.WithCancel(context.WithoutCancel(ctx))
	relayDone := make(chan struct{})
	go func() { defer close(relayDone); relay.Run(relayCtx) }()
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
	worker.Shutdown()
	stopRelay()
	<-relayDone
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("telemetry shutdown: %w", err))
	}
	log.Info("stopped")
	return runErr
}
