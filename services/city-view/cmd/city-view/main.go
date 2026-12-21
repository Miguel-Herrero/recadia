// Command city-view shows the city working, live, on a map: it reads the order, courier position
// and dispatch events off the bus and streams them to a web page with Server-Sent Events. It has
// no database: what it knows is what the bus tells it, and it never writes anything.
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

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/adapters/natsfeed"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/app"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-view/internal/ports"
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
	meter := otel.Meter(serviceName)
	otelMetrics, err := telemetry.NewMetrics(meter, []string{"position", "order", "assignment"}, domain.ChangeKinds)
	if err != nil {
		return err
	}
	var metrics ports.Metrics = otelMetrics // what the use case and the HTTP adapter know it as

	nc, err := nats.Connect(cfg.NATSURL, nats.Name(serviceName), nats.Timeout(5*time.Second), nats.MaxReconnects(-1))
	if err != nil {
		return fmt.Errorf("connect NATS: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("JetStream: %w", err)
	}

	view := app.New(cfg.View, time.Now, metrics)
	if err := telemetry.RegisterGauges(meter, view.Clients, view.Open); err != nil {
		return err
	}
	feed := natsfeed.New(js, []natsfeed.Source{
		{Stream: natsfeed.OrdersStream, Subject: natsfeed.OrderSubject, Replay: cfg.Replay},
		{Stream: natsfeed.DispatchStream, Subject: natsfeed.AssignedSubject, Replay: cfg.Replay},
		// Positions older than a courier stays on the map are not worth reading.
		{Stream: natsfeed.PositionsStream, Subject: natsfeed.PositionSubject, Replay: cfg.View.StaleAfter},
	}, view, log)

	started := time.Now()
	health := httpapi.NewHealth(2*time.Second,
		httpapi.Check{Name: "nats", Fn: func(context.Context) error {
			if !nc.IsConnected() {
				return errors.New("not connected")
			}
			return nil
		}},
		// A browser that connects must see the city, not an empty map: ready once the history has
		// been read. A stream that never comes (a service that has not run) must not keep the page
		// from opening forever, so there is a grace period.
		httpapi.Check{Name: "history", Fn: func(context.Context) error {
			if feed.CaughtUp() || time.Since(started) > cfg.ReadyGrace {
				return nil
			}
			return errors.New("reading the history of the city")
		}},
	)
	handler, err := httpapi.NewHandler(view, metrics, health, httpapi.Options{Map: cfg.Map}, log)
	if err != nil {
		return err
	}
	srv := httpapi.NewServer(cfg.HTTPAddr, handler)

	workCtx, stopWork := context.WithCancel(context.WithoutCancel(ctx))
	defer stopWork()
	serveErr := make(chan error, 3)
	go view.Run(workCtx, cfg.FlushEvery)
	go func() {
		if err := feed.Run(workCtx); err != nil {
			serveErr <- fmt.Errorf("reading events: %w", err)
		}
	}()
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("HTTP server: %w", err)
		}
	}()
	log.InfoContext(ctx, "started", "http", cfg.HTTPAddr, "version", cfg.Version)

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutdown requested")
	case runErr = <-serveErr:
		log.Error("failed, shutting down", "error", runErr)
	}

	// Graceful shutdown: stop being ready, let load balancers notice, end the streams (they would
	// hold the server open forever), then stop the server and the reading.
	health.Drain()
	time.Sleep(cfg.DrainDelay)
	view.CloseAll()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout-cfg.DrainDelay)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("HTTP shutdown: %w", err))
	}
	stopWork()
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("telemetry shutdown: %w", err))
	}
	log.Info("stopped")
	return runErr
}
