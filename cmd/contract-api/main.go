package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/errors"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/metric"

	"github.com/relayx/backend/pkg/contract/canary"
	"github.com/relayx/backend/pkg/contract/schema"
	"github.com/relayx/backend/pkg/contract/sim"
	"github.com/relayx/backend/pkg/contract/store"
	"github.com/relayx/backend/pkg/contract/validate"
)

// Server represents the ContractGuard API server
type Server struct {
	db         *pgxpool.Pool
	store      *store.Store
	validator  *validate.Validator
	compiler   *schema.Compiler
	canary     *canary.Controller
	simulator  *sim.Engine
	
	router     *gin.Engine
	httpServer *http.Server
	
	// Metrics
	requestCounter metric.Int64Counter
	requestDuration metric.Int64Histogram
}

func main() {
	ctx := context.Background()

	// Setup OpenTelemetry metrics
	if err := setupMetrics(); err != nil {
		log.Fatalf("Failed to setup metrics: %v", err)
	}

	// Create server
	server, err := NewServer(ctx)
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}

	// Start server
	if err := server.Start(ctx); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down server...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Printf("Server shutdown error: %v", err)
	}

	log.Println("Server stopped")
}

// NewServer creates a new ContractGuard API server
func NewServer(ctx context.Context) (*Server, error) {
	// Database connection
	databaseURL := getEnv("DATABASE_URL", "postgres://localhost/relayx?sslmode=disable")
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, errors.Wrap(err, "failed to connect to database")
	}

	// Test database connection
	if err := db.Ping(ctx); err != nil {
		return nil, errors.Wrap(err, "failed to ping database")
	}

	// Initialize components
	contractStore := store.New(db)
	
	validator, err := validate.New(contractStore)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create validator")
	}

	compiler, err := schema.New(contractStore, schema.DefaultOptions())
	if err != nil {
		return nil, errors.Wrap(err, "failed to create compiler")
	}

	canaryController, err := canary.New(contractStore)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create canary controller")
	}

	simulator, err := sim.New(contractStore, validator)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create simulator")
	}

	// Create metrics
	meter := otel.Meter("contract-api")
	
	requestCounter, err := meter.Int64Counter(
		"http_requests_total",
		metric.WithDescription("Total number of HTTP requests"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create request counter")
	}

	requestDuration, err := meter.Int64Histogram(
		"http_request_duration_ms",
		metric.WithDescription("HTTP request duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create request duration histogram")
	}

	server := &Server{
		db:              db,
		store:           contractStore,
		validator:       validator,
		compiler:        compiler,
		canary:          canaryController,
		simulator:       simulator,
		requestCounter:  requestCounter,
		requestDuration: requestDuration,
	}

	// Setup router
	server.setupRouter()

	return server, nil
}

// setupRouter configures the HTTP router
func (s *Server) setupRouter() {
	// Set Gin mode based on environment
	if getEnv("ENV", "development") == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	s.router = gin.New()

	// Middleware
	s.router.Use(gin.Recovery())
	s.router.Use(otelgin.Middleware("contract-api"))
	s.router.Use(s.metricsMiddleware())
	s.router.Use(s.corsMiddleware())

	// Health check
	s.router.GET("/health", s.healthCheck)
	s.router.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// API routes
	v1 := s.router.Group("/v1")
	{
		// Schema management
		schemas := v1.Group("/schemas")
		{
			schemas.POST("", s.createSchema)
			schemas.GET("/:schema_id", s.getSchema)
			schemas.POST("/:schema_id/versions", s.createSchemaVersion)
			schemas.GET("/:schema_id/versions", s.listSchemaVersions)
			schemas.GET("/:schema_id/versions/:version", s.getSchemaVersion)
		}

		// Version mapping
		maps := v1.Group("/maps")
		{
			maps.POST("", s.createVersionMap)
			maps.GET("/:map_id", s.getVersionMap)
		}

		// Consumer contracts
		consumers := v1.Group("/consumers")
		{
			consumers.POST("", s.createConsumerContract)
			consumers.GET("/:subscription_id", s.getConsumerContract)
		}

		// Policy management
		policies := v1.Group("/policies")
		{
			policies.PUT("/:subscription_id", s.updateContractPolicy)
			policies.GET("/:subscription_id", s.getContractPolicy)
		}

		// Validation
		validate := v1.Group("/validate")
		{
			validate.POST("/:subscription_id", s.validatePayload)
		}

		// Canary rollouts
		canaries := v1.Group("/canaries")
		{
			canaries.POST("", s.createCanary)
			canaries.GET("/:canary_id", s.getCanary)
			canaries.PUT("/:canary_id/pause", s.pauseCanary)
			canaries.PUT("/:canary_id/resume", s.resumeCanary)
		}

		// Simulations
		simulations := v1.Group("/simulations")
		{
			simulations.POST("", s.createSimulation)
			simulations.GET("/:job_id", s.getSimulation)
		}

		// Metrics and reporting
		metrics := v1.Group("/metrics")
		{
			metrics.GET("/:subscription_id", s.getMetrics)
		}
	}
}

// Start starts the HTTP server
func (s *Server) Start(ctx context.Context) error {
	port := getEnv("PORT", "8080")
	addr := fmt.Sprintf(":%s", port)

	s.httpServer = &http.Server{
		Addr:         addr,
		Handler:      s.router,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	log.Printf("Starting ContractGuard API server on %s", addr)

	// Start server in goroutine
	go func() {
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed to start: %v", err)
		}
	}()

	// Start background workers
	go s.startCanaryEvaluator(ctx)

	return nil
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	var err error

	// Shutdown HTTP server
	if s.httpServer != nil {
		if shutdownErr := s.httpServer.Shutdown(ctx); shutdownErr != nil {
			err = errors.Wrap(shutdownErr, "failed to shutdown HTTP server")
		}
	}

	// Close database connection
	if s.db != nil {
		s.db.Close()
	}

	return err
}

// startCanaryEvaluator starts the background canary evaluation worker
func (s *Server) startCanaryEvaluator(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute) // Evaluate every minute
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := s.canary.EvaluateCanaries(ctx); err != nil {
				log.Printf("Canary evaluation error: %v", err)
			}
		case <-ctx.Done():
			return
		}
	}
}

// Middleware

func (s *Server) metricsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()

		c.Next()

		duration := time.Since(start)
		
		s.requestCounter.Add(c.Request.Context(), 1,
			metric.WithAttributes(
				attribute.String("method", c.Request.Method),
				attribute.String("path", c.FullPath()),
				attribute.Int("status", c.Writer.Status()),
			),
		)

		s.requestDuration.Record(c.Request.Context(), duration.Milliseconds(),
			metric.WithAttributes(
				attribute.String("method", c.Request.Method),
				attribute.String("path", c.FullPath()),
			),
		)
	}
}

func (s *Server) corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, DELETE")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	}
}

// Health check handler
func (s *Server) healthCheck(c *gin.Context) {
	ctx := c.Request.Context()
	
	// Check database connection
	if err := s.db.Ping(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status": "unhealthy",
			"error":  "database connection failed",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":    "healthy",
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"version":   "1.0.0",
	})
}

// Utility functions

func setupMetrics() error {
	exporter, err := prometheus.New()
	if err != nil {
		return err
	}

	provider := metric.NewMeterProvider(metric.WithReader(exporter))
	otel.SetMeterProvider(provider)

	return nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}