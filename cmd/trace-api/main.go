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
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/relayx/backend/pkg/trace/erasure"
	"github.com/relayx/backend/pkg/trace/store"
	"github.com/relayx/backend/pkg/trace/token"
	"github.com/relayx/backend/pkg/trace/vendors"
)

// Server represents the TraceGraph API server
type Server struct {
	db           *pgxpool.Pool
	store        *store.Store
	tokenizer    *token.Tokenizer
	registry     *vendors.Registry
	orchestrator *erasure.Orchestrator
	
	router     *gin.Engine
	httpServer *http.Server
	
	// Metrics
	requestCounter  metric.Int64Counter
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

	log.Println("Shutting down TraceGraph API server...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Printf("Server shutdown error: %v", err)
	}

	log.Println("Server stopped")
}

// NewServer creates a new TraceGraph API server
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
	traceStore, err := store.New(db)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create store")
	}

	tokenSecret := getEnv("TOKEN_HKDF_SECRET", "")
	if tokenSecret == "" {
		return nil, errors.New("TOKEN_HKDF_SECRET environment variable is required")
	}

	tokenizer, err := token.NewFromSecret(tokenSecret)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create tokenizer")
	}

	registry, err := vendors.New(db)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create vendor registry")
	}

	orchestrator, err := erasure.New(db, traceStore)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create erasure orchestrator")
	}

	// Create metrics
	meter := otel.Meter("trace-api")
	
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
		store:           traceStore,
		tokenizer:       tokenizer,
		registry:        registry,
		orchestrator:    orchestrator,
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
	s.router.Use(otelgin.Middleware("trace-api"))
	s.router.Use(s.metricsMiddleware())
	s.router.Use(s.corsMiddleware())
	s.router.Use(s.authMiddleware())

	// Health check
	s.router.GET("/health", s.healthCheck)
	s.router.GET("/metrics", s.metricsHandler)

	// API routes
	v1 := s.router.Group("/v1/trace")
	{
		// Lineage queries
		v1.POST("/lookup", s.lookupIdentity)
		v1.POST("/field-map", s.fieldMap)

		// Erasure campaigns
		campaigns := v1.Group("/erasure-campaigns")
		{
			campaigns.POST("", s.createCampaign)
			campaigns.GET("/:id", s.getCampaign)
			campaigns.POST("/:id/cancel", s.cancelCampaign)
		}

		// Erasure tasks
		v1.POST("/erasure-tasks/:task_id/retry", s.retryTask)

		// Vendor management
		vendors := v1.Group("/vendors")
		{
			vendors.POST("", s.createVendor)
			vendors.PUT("/:vendor_id", s.updateVendor)
			vendors.GET("/:vendor_id", s.getVendor)
			vendors.GET("", s.listVendors)
		}

		// Endpoint mappings
		v1.POST("/endpoint-vendor-map", s.createEndpointMapping)

		// Retention policies
		v1.PUT("/retention", s.updateRetentionPolicy)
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

	log.Printf("Starting TraceGraph API server on %s", addr)

	// Start vendor registry cache refresh worker
	go s.registry.StartCacheRefreshWorker(ctx)

	// Start server in goroutine
	go func() {
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed to start: %v", err)
		}
	}()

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

// Middleware

func (s *Server) metricsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()

		c.Next()

		duration := time.Since(start)
		
		s.requestCounter.Add(c.Request.Context(), 1,
			metric.WithAttributes(
				metric.WithAttribute("method", c.Request.Method),
				metric.WithAttribute("path", c.FullPath()),
				metric.WithAttribute("status", c.Writer.Status()),
			),
		)

		s.requestDuration.Record(c.Request.Context(), duration.Milliseconds(),
			metric.WithAttributes(
				metric.WithAttribute("method", c.Request.Method),
				metric.WithAttribute("path", c.FullPath()),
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

func (s *Server) authMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Simple bearer token auth
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authorization header"})
			c.Abort()
			return
		}

		// In production, would validate HMAC token
		if authHeader != "Bearer "+getEnv("API_AUTH_TOKEN", "test-token") {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
			c.Abort()
			return
		}

		// Extract tenant ID from header or token claims
		tenantID := c.GetHeader("X-Tenant-ID")
		if tenantID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing X-Tenant-ID header"})
			c.Abort()
			return
		}

		c.Set("tenant_id", tenantID)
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

// Metrics handler
func (s *Server) metricsHandler(c *gin.Context) {
	// This would be handled by the prometheus exporter
	c.String(http.StatusOK, "# Metrics endpoint - configure Prometheus scraping")
}

// Utility functions

func setupMetrics() error {
	exporter, err := prometheus.New()
	if err != nil {
		return err
	}

	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter))
	otel.SetMeterProvider(provider)

	return nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}