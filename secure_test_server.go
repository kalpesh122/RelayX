package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	_ "github.com/lib/pq"
	"golang.org/x/time/rate"
)

type HealthResponse struct {
	Status    string                 `json:"status"`
	Service   string                 `json:"service"`
	Timestamp int64                  `json:"timestamp"`
	Checks    map[string]interface{} `json:"checks,omitempty"`
}

type DatabaseCheck struct {
	Status      string `json:"status"`
	Version     string `json:"version,omitempty"`
	Connections int    `json:"connections,omitempty"`
	Error       string `json:"error,omitempty"`
}

type RedisCheck struct {
	Status  string `json:"status"`
	Version string `json:"version,omitempty"`
	Memory  string `json:"memory,omitempty"`
	Error   string `json:"error,omitempty"`
}

type TestServer struct {
	db    *sql.DB
	redis *redis.Client
}

func NewTestServer() (*TestServer, error) {
	// Database connection
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://mr.backend.engineer@localhost:5432/relayx?sslmode=disable"
	}
	
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}
	
	// Redis connection
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://localhost:6379/0"
	}
	
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Redis URL: %w", err)
	}
	
	redisClient := redis.NewClient(opts)
	
	return &TestServer{
		db:    db,
		redis: redisClient,
	}, nil
}

func (s *TestServer) checkDatabase() DatabaseCheck {
	check := DatabaseCheck{Status: "unknown"}
	
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	
	if err := s.db.PingContext(ctx); err != nil {
		check.Status = "error"
		check.Error = err.Error()
		return check
	}
	
	check.Status = "healthy"
	
	var version string
	err := s.db.QueryRowContext(ctx, "SELECT version()").Scan(&version)
	if err == nil {
		check.Version = version[:50] + "..."
	}
	
	var connections int
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM pg_stat_activity").Scan(&connections)
	if err == nil {
		check.Connections = connections
	}
	
	return check
}

func (s *TestServer) checkRedis() RedisCheck {
	check := RedisCheck{Status: "unknown"}
	
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	
	if err := s.redis.Ping(ctx).Err(); err != nil {
		check.Status = "error"
		check.Error = err.Error()
		return check
	}
	
	check.Status = "healthy"
	
	info, err := s.redis.Info(ctx, "server").Result()
	if err == nil {
		if len(info) > 0 {
			check.Version = "Redis (info available)"
		}
	}
	
	memInfo, err := s.redis.Info(ctx, "memory").Result()
	if err == nil {
		if len(memInfo) > 0 {
			check.Memory = "Memory info available"
		}
	}
	
	return check
}

func (s *TestServer) healthHandler(c *gin.Context) {
	response := HealthResponse{
		Status:    "ok",
		Service:   "secure-test-server",
		Timestamp: time.Now().Unix(),
	}
	
	c.JSON(http.StatusOK, response)
}

func (s *TestServer) readyHandler(c *gin.Context) {
	checks := make(map[string]interface{})
	
	dbCheck := s.checkDatabase()
	checks["database"] = dbCheck
	
	redisCheck := s.checkRedis()
	checks["redis"] = redisCheck
	
	overallStatus := "ready"
	statusCode := http.StatusOK
	
	if dbCheck.Status != "healthy" || redisCheck.Status != "healthy" {
		overallStatus = "not_ready"
		statusCode = http.StatusServiceUnavailable
	}
	
	response := HealthResponse{
		Status:    overallStatus,
		Service:   "secure-test-server",
		Timestamp: time.Now().Unix(),
		Checks:    checks,
	}
	
	c.JSON(statusCode, response)
}

func (s *TestServer) Close() {
	if s.db != nil {
		s.db.Close()
	}
	if s.redis != nil {
		s.redis.Close()
	}
}

// Security middleware functions
func securityHeaders() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-XSS-Protection", "1; mode=block")
		c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Server", "RelayX")
		
		c.Next()
	})
}

func rateLimiter() gin.HandlerFunc {
	limiter := rate.NewLimiter(rate.Every(time.Minute/100), 100)
	
	return gin.HandlerFunc(func(c *gin.Context) {
		if !limiter.Allow() {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": "Rate limit exceeded",
				"message": "Too many requests. Please try again later.",
				"retry_after": 60,
			})
			c.Abort()
			return
		}
		c.Next()
	})
}

func authRequired() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		apiKey := c.GetHeader("X-API-Key")
		if apiKey == "" {
			apiKey = c.GetHeader("Authorization")
			if apiKey != "" && len(apiKey) > 7 && apiKey[:7] == "Bearer " {
				apiKey = apiKey[7:]
			}
		}
		
		if apiKey == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Authentication required",
				"message": "Missing API key. Provide X-API-Key header or Authorization header.",
			})
			c.Abort()
			return
		}
		
		devToken := os.Getenv("ADMIN_API_TOKEN")
		if apiKey != devToken && len(apiKey) < 16 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid authentication",
				"message": "Invalid API key provided.",
			})
			c.Abort()
			return
		}
		
		c.Set("api_key", apiKey)
		c.Set("authenticated", true)
		
		c.Next()
	})
}

func adminRequired() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		adminToken := c.GetHeader("X-Admin-Token")
		expectedToken := os.Getenv("ADMIN_API_TOKEN")
		
		if adminToken == "" || expectedToken == "" || adminToken != expectedToken {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Admin authentication required",
				"message": "This endpoint requires admin access",
			})
			c.Abort()
			return
		}
		
		c.Next()
	})
}

func main() {
	gin.SetMode(gin.ReleaseMode)
	
	server, err := NewTestServer()
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}
	defer server.Close()
	
	router := gin.New()
	router.Use(gin.Logger())
	router.Use(gin.Recovery())
	
	// Apply security middleware
	router.Use(securityHeaders())
	router.Use(rateLimiter())
	
	// Public health endpoints
	router.GET("/health", server.healthHandler)
	router.GET("/ready", server.readyHandler)
	
	// Protected admin endpoint
	router.GET("/config", adminRequired(), func(c *gin.Context) {
		config := map[string]interface{}{
			"database_url": func() string { 
				if url := os.Getenv("DATABASE_URL"); url != "" { 
					return "***configured***" 
				}
				return "not_set" 
			}(),
			"redis_url": func() string { 
				if url := os.Getenv("REDIS_URL"); url != "" { 
					return "***configured***" 
				}
				return "not_set" 
			}(),
		}
		c.JSON(http.StatusOK, config)
	})
	
	// Protected API endpoints
	protected := router.Group("/v1")
	protected.Use(authRequired())
	{
		protected.GET("/compliance/frameworks", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"frameworks": []map[string]interface{}{
					{"key": "soc2", "name": "SOC 2 Type II", "coverage_pct": 85.5},
					{"key": "gdpr", "name": "GDPR", "coverage_pct": 92.1},
				},
			})
		})
		
		protected.POST("/runtime/meter", func(c *gin.Context) {
			c.JSON(http.StatusAccepted, gin.H{"status": "accepted"})
		})
		
		protected.GET("/compliance/controls", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"controls": []string{"access_control", "encryption"}})
		})
		
		protected.GET("/admin/invoices", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"invoices": []string{}})
		})
	}
	
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	
	log.Printf("🔒 Secure RelayX Test Server v2.0")
	log.Printf("Starting on port %s", port)
	log.Printf("")
	log.Printf("Security Features Enabled:")
	log.Printf("  ✅ Security headers")
	log.Printf("  ✅ Rate limiting (100 req/min)")
	log.Printf("  ✅ Authentication middleware")
	log.Printf("  ✅ Admin access control")
	log.Printf("")
	log.Printf("Public endpoints:")
	log.Printf("  GET  /health - Basic health check")
	log.Printf("  GET  /ready - Readiness check with dependencies")
	log.Printf("")
	log.Printf("Protected endpoints (require X-API-Key or Authorization header):")
	log.Printf("  GET  /v1/compliance/frameworks")
	log.Printf("  POST /v1/runtime/meter")
	log.Printf("  GET  /v1/compliance/controls")
	log.Printf("  GET  /v1/admin/invoices")
	log.Printf("")
	log.Printf("Admin endpoints (require X-Admin-Token header):")
	log.Printf("  GET  /config - Configuration status")
	
	if err := router.Run(":" + port); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}