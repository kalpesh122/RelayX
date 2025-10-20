package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/meter"
	"github.com/RelayX/Backend/pkg/rev/usage"
	"github.com/RelayX/Backend/pkg/rev/price"
	"github.com/RelayX/Backend/pkg/rev/entitlement"
	"github.com/RelayX/Backend/pkg/rev/invoice"
	"github.com/RelayX/Backend/pkg/rev/payments"
)

type Server struct {
	router        *gin.Engine
	db            *pgxpool.Pool
	redis         *redis.Client
	store         *store.Store
	meter         *meter.Meter
	usage         *usage.Service
	pricing       *price.Engine
	entitlements  *entitlement.Service
	invoicing     *invoice.Service
	payments      *payments.Service
}

func main() {
	ctx := context.Background()
	
	server, err := NewServer(ctx)
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}
	defer server.Close()
	
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	
	srv := &http.Server{
		Addr:    ":" + port,
		Handler: server.router,
	}
	
	go func() {
		log.Printf("RevenueGrid API server starting on port %s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed to start: %v", err)
		}
	}()
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	
	log.Println("Shutting down server...")
	
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	
	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}
	
	log.Println("Server exited")
}

func NewServer(ctx context.Context) (*Server, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://localhost:6379"
	}
	
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, err
	}
	
	redisClient := redis.NewClient(opt)
	
	if err := redisClient.Ping(ctx).Err(); err != nil {
		return nil, err
	}
	
	store := store.New(db)
	meter := meter.New(store, redisClient)
	usage := usage.New(store)
	pricing := price.New(store)
	entitlements := entitlement.New(store, redisClient)
	invoicing := invoice.New(store, pricing)
	payments := payments.New(store, nil, nil)
	
	server := &Server{
		db:           db,
		redis:        redisClient,
		store:        store,
		meter:        meter,
		usage:        usage,
		pricing:      pricing,
		entitlements: entitlements,
		invoicing:    invoicing,
		payments:     payments,
	}
	
	server.setupRoutes()
	
	return server, nil
}

func (s *Server) setupRoutes() {
	gin.SetMode(gin.ReleaseMode)
	s.router = gin.New()
	s.router.Use(gin.Logger())
	s.router.Use(gin.Recovery())
	
	s.router.GET("/health", s.healthCheck)
	
	v1 := s.router.Group("/v1")
	v1.Use(s.authMiddleware())
	
	runtime := v1.Group("/runtime")
	{
		runtime.POST("/meter", s.meterEvent)
		runtime.GET("/usage", s.getUsage)
		runtime.POST("/entitlements/check", s.checkEntitlement)
		runtime.POST("/quotes", s.generateQuote)
	}
	
	admin := v1.Group("/admin")
	admin.Use(s.adminAuthMiddleware())
	{
		admin.POST("/invoices", s.createInvoice)
		admin.GET("/invoices/:id", s.getInvoice)
		admin.POST("/invoices/:id/finalize", s.finalizeInvoice)
		admin.POST("/payments", s.createPayment)
		admin.POST("/webhooks/:gateway", s.handleWebhook)
	}
}

func (s *Server) Close() {
	if s.db != nil {
		s.db.Close()
	}
	if s.redis != nil {
		s.redis.Close()
	}
}