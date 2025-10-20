package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/relayx/backend/internal/config"
	"github.com/relayx/backend/internal/database"
	"github.com/relayx/backend/internal/logger"
	"github.com/relayx/backend/internal/trustmesh"
)

func main() {
	var configPath string
	flag.StringVar(&configPath, "config", "config.yaml", "Configuration file path")
	flag.Parse()

	// Load configuration
	cfg, err := config.Load(configPath)
	if err != nil {
		slog.Error("Failed to load config", "error", err)
		os.Exit(1)
	}

	// Initialize logger
	log := logger.New(cfg.LogLevel)
	log.Info("Starting TrustMesh Worker service", "version", "v1.0.0")

	// Initialize database
	db, err := database.New(cfg.Database)
	if err != nil {
		log.Error("Failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	// Initialize worker services
	quarantineWorker := trustmesh.NewQuarantineWorker(db, log)
	retentionWorker := trustmesh.NewRetentionWorker(db, log)
	complianceWorker := trustmesh.NewComplianceWorker(db, log)

	// Start workers
	ctx, cancel := context.WithCancel(context.Background())
	go quarantineWorker.Start(ctx)
	go retentionWorker.Start(ctx)
	go complianceWorker.Start(ctx)

	// Start metrics server
	metricsServer := &http.Server{
		Addr:    cfg.MetricsAddr,
		Handler: trustmesh.NewWorkerMetricsHandler(),
	}
	go func() {
		if err := metricsServer.ListenAndServe(); err != http.ErrServerClosed {
			log.Error("Metrics server failed", "error", err)
		}
	}()

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	log.Info("Shutting down TrustMesh Worker service")
	cancel()

	// Graceful shutdown
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	if err := metricsServer.Shutdown(shutdownCtx); err != nil {
		log.Error("Failed to shutdown metrics server", "error", err)
	}

	log.Info("TrustMesh Worker service stopped")
}