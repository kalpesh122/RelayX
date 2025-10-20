package http

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/relayx/internal/api/auth"
	"github.com/relayx/internal/config"
	"github.com/relayx/internal/ingest"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/internal/storage/redis"
)

// Server represents the HTTP API server
type Server struct {
	config      *config.Config
	db          *pg.DB
	redis       *redis.Client
	authService *auth.Service
	ingest      *ingest.Service
	middleware  *auth.Middleware
	engine      *gin.Engine
	server      *http.Server
}

// NewServer creates a new HTTP server
func NewServer(cfg *config.Config, db *pg.DB, redisClient *redis.Client) *Server {
	// Initialize services
	authService := auth.NewService(db)
	ingestService := ingest.NewService(db, redisClient)

	// Initialize middleware
	rateLimiter := redis.NewRateLimiter(redisClient)
	middleware := auth.NewMiddleware(authService, rateLimiter)

	// Configure Gin
	if cfg.LogLevel == "debug" {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	engine := gin.New()

	s := &Server{
		config:      cfg,
		db:          db,
		redis:       redisClient,
		authService: authService,
		ingest:      ingestService,
		middleware:  middleware,
		engine:      engine,
	}

	s.setupRoutes()
	s.setupHTTPServer()

	return s
}

func (s *Server) setupRoutes() {
	// Global middleware
	s.engine.Use(gin.Recovery())
	s.engine.Use(s.middleware.RequestID())
	s.engine.Use(s.middleware.Security())
	s.engine.Use(s.middleware.CORS())
	s.engine.Use(s.middleware.IPRateLimit())

	// Health check (no auth required)
	s.engine.GET("/health", s.handleHealth)
	s.engine.GET("/ready", s.handleReady)

	// API v1 routes
	v1 := s.engine.Group("/v1")
	{
		// Public routes (require auth but no specific scope)
		authenticated := v1.Group("/")
		authenticated.Use(s.middleware.RequireAuth())
		authenticated.Use(s.middleware.RateLimit())
		{
			// Event ingestion
			events := authenticated.Group("/events")
			events.Use(s.middleware.RequireScope(auth.ScopeEventsWrite))
			{
				events.POST("", s.handleIngestEvent)
			}

			// Event reading
			eventsRead := authenticated.Group("/events")
			eventsRead.Use(s.middleware.RequireScope(auth.ScopeEventsRead))
			{
				eventsRead.GET("/:id", s.handleGetEvent)
				eventsRead.GET("", s.handleListEvents)
			}

			// API key management
			apiKeys := authenticated.Group("/apikeys")
			apiKeys.Use(s.middleware.RequireScope(auth.ScopeAPIKeysManage))
			{
				apiKeys.POST("", s.handleCreateAPIKey)
				apiKeys.GET("", s.handleListAPIKeys)
				apiKeys.DELETE("/:id", s.handleRevokeAPIKey)
			}
		}
	}
}

func (s *Server) setupHTTPServer() {
	s.server = &http.Server{
		Addr:         s.config.HTTPAddr,
		Handler:      s.engine,
		ReadTimeout:  s.config.ReadTimeout,
		WriteTimeout: s.config.WriteTimeout,
		IdleTimeout:  90 * time.Second,
	}
}

// Start starts the HTTP server
func (s *Server) Start(ctx context.Context) error {
	slog.Info("Starting HTTP server", "addr", s.config.HTTPAddr)

	go func() {
		if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP server failed", "error", err)
		}
	}()

	return nil
}

// Stop gracefully stops the HTTP server
func (s *Server) Stop(ctx context.Context) error {
	slog.Info("Stopping HTTP server")

	shutdownCtx, cancel := context.WithTimeout(ctx, s.config.ShutdownTimeout)
	defer cancel()

	if err := s.server.Shutdown(shutdownCtx); err != nil {
		slog.Error("HTTP server shutdown failed", "error", err)
		return err
	}

	slog.Info("HTTP server stopped")
	return nil
}

// Health check handlers

func (s *Server) handleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status":  "healthy",
		"version": s.config.Version,
		"time":    time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleReady(c *gin.Context) {
	// Check dependencies
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	checks := map[string]bool{
		"database": true,
		"redis":    true,
	}

	// Check database
	if err := s.db.Health(ctx); err != nil {
		checks["database"] = false
		slog.Error("Database health check failed", "error", err)
	}

	// Check Redis
	if err := s.redis.Health(ctx); err != nil {
		checks["redis"] = false
		slog.Error("Redis health check failed", "error", err)
	}

	// Overall status
	ready := true
	for _, check := range checks {
		if !check {
			ready = false
			break
		}
	}

	status := http.StatusOK
	if !ready {
		status = http.StatusServiceUnavailable
	}

	c.JSON(status, gin.H{
		"ready":  ready,
		"checks": checks,
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}
