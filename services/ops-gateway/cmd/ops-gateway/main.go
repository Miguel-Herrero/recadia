// Command ops-gateway lets agents look at what the services know about orders and dispatch through
// a short catalog of named, read-only operations: personal data is masked, every call needs a
// caller and the issue or alert it acts for, and every call is audited. The catalog is served as
// HTTP and as MCP from the same code.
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

	"go.opentelemetry.io/otel"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/telemetry"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/app"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/ports"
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

	catalog := domain.DefaultCatalog().Capped(cfg.MaxRows, cfg.TimeLimit)
	ordersDB, err := mysql.Open(cfg.ReadDSN, cfg.OrdersDB, catalog.LongestTimeLimit())
	if err != nil {
		return fmt.Errorf("orders database: %w", err)
	}
	defer func() { _ = ordersDB.Close() }()
	dispatchDB, err := mysql.Open(cfg.ReadDSN, cfg.DispatchDB, catalog.LongestTimeLimit())
	if err != nil {
		return fmt.Errorf("dispatch database: %w", err)
	}
	defer func() { _ = dispatchDB.Close() }()
	auditDB, err := mysql.Open(cfg.AuditDSN, "", 0)
	if err != nil {
		return fmt.Errorf("audit database: %w", err)
	}
	defer func() { _ = auditDB.Close() }()
	masker, err := domain.NewMasker([]byte(cfg.MaskKey))
	if err != nil {
		return err
	}
	otelMetrics, err := telemetry.NewMetrics(otel.Meter(serviceName), catalog.Names(), domain.Outcomes)
	if err != nil {
		return err
	}
	// What the use case knows them as.
	var (
		reader  ports.Reader  = mysql.NewReader(ordersDB, dispatchDB)
		auditor ports.Auditor = mysql.NewAudit(auditDB)
		metrics ports.Metrics = otelMetrics
	)
	gateway, err := app.New(catalog, reader, auditor, masker, metrics, time.Now, log)
	if err != nil {
		return err
	}

	health := httpapi.NewHealth(2*time.Second,
		httpapi.Check{Name: "orders database", Fn: ordersDB.PingContext},
		httpapi.Check{Name: "dispatch database", Fn: dispatchDB.PingContext},
		httpapi.Check{Name: "audit database", Fn: auditDB.PingContext},
	)
	srv := httpapi.NewServer(cfg.HTTPAddr, httpapi.NewHandler(gateway, health, cfg.Version, log))

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("HTTP server: %w", err)
		}
	}()
	log.InfoContext(ctx, "started", "http", cfg.HTTPAddr, "version", cfg.Version, "operations", catalog.Names())

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutdown requested")
	case runErr = <-serveErr:
		log.Error("failed, shutting down", "error", runErr)
	}

	// Graceful shutdown: stop being ready, let load balancers notice, then stop the server.
	health.Drain()
	time.Sleep(cfg.DrainDelay)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout-cfg.DrainDelay)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("HTTP shutdown: %w", err))
	}
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("telemetry shutdown: %w", err))
	}
	log.Info("stopped")
	return runErr
}
