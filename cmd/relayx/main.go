package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/relayx/internal/config"
	"github.com/relayx/internal/observability"
)

// Command line flags
var (
	role = flag.String("role", "api", "Service role: api, scheduler, delivery, admin")
)

func main() {
	// Parse command line arguments
	flag.Parse()

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
		os.Exit(1)
	}

	// Initialize logging
	logger := observability.NewLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	// Initialize observability components
	if err := initializeObservability(cfg, *role); err != nil {
		slog.Error("Failed to initialize observability", "error", err)
		os.Exit(1)
	}

	// Setup graceful shutdown context
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	slog.Info("Starting RelayX", "role", *role, "version", cfg.Version)

	// Create and start service based on role
	service := createService(*role, cfg)
	if err := service.Start(ctx); err != nil {
		slog.Error("Service failed", "error", err)
		os.Exit(1)
	}

	// Wait for shutdown signal
	<-ctx.Done()
	slog.Info("Shutting down", "role", *role)

	// Graceful shutdown
	if err := service.Stop(context.Background()); err != nil {
		slog.Error("Graceful shutdown failed", "error", err)
		os.Exit(1)
	}

	slog.Info("Shutdown complete")
}

// initializeObservability sets up tracing, metrics, and profiling
func initializeObservability(cfg *config.Config, role string) error {
	// Initialize tracing
	tracingConfig := observability.TracingConfig{
		Enabled:      true,
		ExporterType: cfg.OTELExporter,
		OTLPEndpoint: cfg.OTELEndpoint,
		ServiceName:  fmt.Sprintf("relayx-%s", role),
		Environment:  getEnvOrDefault("ENVIRONMENT", "development"),
		SampleRatio:  1.0,
	}

	tp, err := observability.InitTracing(context.Background(), tracingConfig)
	if err != nil {
		return fmt.Errorf("failed to initialize tracing: %w", err)
	}

	// Initialize metrics
	metricsConfig := observability.MetricsConfig{
		Enabled: true,
		Port:    "9090",
		Path:    "/metrics",
	}

	_, err = observability.InitMetrics(context.Background(), metricsConfig)
	if err != nil {
		return fmt.Errorf("failed to initialize metrics: %w", err)
	}

	// Start metrics server in background
	go func() {
		if err := observability.StartMetricsServer(metricsConfig); err != nil && err != http.ErrServerClosed {
			slog.Error("Metrics server failed", "error", err)
		}
	}()

	// Initialize and start pprof server
	pprofConfig := observability.PprofConfig{
		Enabled: cfg.PProfEnabled,
		Port:    "6060",
		Host:    "localhost",
	}

	pprofServer := observability.NewPprofServer(pprofConfig)
	if err := pprofServer.Start(context.Background()); err != nil {
		return fmt.Errorf("failed to start pprof server: %w", err)
	}

	// Ensure proper cleanup on exit
	defer func() {
		if tp != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := tp.Shutdown(shutdownCtx); err != nil {
				slog.Error("Failed to shutdown tracer provider", "error", err)
			}
		}

		if pprofServer != nil {
			if err := pprofServer.Stop(context.Background()); err != nil {
				slog.Error("Failed to shutdown pprof server", "error", err)
			}
		}
	}()

	return nil
}

// createService instantiates the appropriate service based on role
func createService(role string, cfg *config.Config) Service {
	switch role {
	case "api":
		return NewAPIService(cfg)
	case "scheduler":
		return NewSchedulerService(cfg)
	case "delivery":
		return NewDeliveryService(cfg)
	case "admin":
		return NewAdminService(cfg)
	default:
		slog.Error("Unknown role", "role", role)
		os.Exit(1)
		return nil
	}
}

// Service interface defines the contract for all RelayX services
type Service interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// Service factory functions
func NewAPIService(cfg *config.Config) Service {
	return &stubService{name: "api"}
}

func NewSchedulerService(cfg *config.Config) Service {
	return &stubService{name: "scheduler"}
}

func NewDeliveryService(cfg *config.Config) Service {
	return &stubService{name: "delivery"}
}

func NewAdminService(cfg *config.Config) Service {
	return &stubService{name: "admin"}
}

// stubService is a placeholder implementation for development
type stubService struct {
	name string
}

func (s *stubService) Start(ctx context.Context) error {
	slog.Info("Service starting", "name", s.name)
	return nil
}

func (s *stubService) Stop(ctx context.Context) error {
	slog.Info("Service stopping", "name", s.name)
	return nil
}

// getEnvOrDefault retrieves an environment variable or returns a default value
func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
