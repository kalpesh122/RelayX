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
	
	// Test connection
	if err := s.db.PingContext(ctx); err != nil {
		check.Status = "error"
		check.Error = err.Error()
		return check
	}
	
	check.Status = "healthy"
	
	// Get version
	var version string
	err := s.db.QueryRowContext(ctx, "SELECT version()").Scan(&version)
	if err == nil {
		check.Version = version[:50] + "..." // Truncate for readability
	}
	
	// Get connection count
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
	
	// Test connection
	if err := s.redis.Ping(ctx).Err(); err != nil {
		check.Status = "error"
		check.Error = err.Error()
		return check
	}
	
	check.Status = "healthy"
	
	// Get version
	info, err := s.redis.Info(ctx, "server").Result()
	if err == nil {
		// Parse version from info string
		if len(info) > 0 {
			check.Version = "Redis (info available)"
		}
	}
	
	// Get memory info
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
		Service:   "test-server",
		Timestamp: time.Now().Unix(),
	}
	
	c.JSON(http.StatusOK, response)
}

func (s *TestServer) readyHandler(c *gin.Context) {
	checks := make(map[string]interface{})
	
	// Check database
	dbCheck := s.checkDatabase()
	checks["database"] = dbCheck
	
	// Check Redis
	redisCheck := s.checkRedis()
	checks["redis"] = redisCheck
	
	// Determine overall status
	overallStatus := "ready"
	statusCode := http.StatusOK
	
	if dbCheck.Status != "healthy" || redisCheck.Status != "healthy" {
		overallStatus = "not_ready"
		statusCode = http.StatusServiceUnavailable
	}
	
	response := HealthResponse{
		Status:    overallStatus,
		Service:   "test-server",
		Timestamp: time.Now().Unix(),
		Checks:    checks,
	}
	
	c.JSON(statusCode, response)
}

func (s *TestServer) databaseTestHandler(c *gin.Context) {
	ctx := c.Request.Context()
	
	// Test database operations
	tests := make(map[string]interface{})
	
	// Test 1: Simple query
	var result int
	err := s.db.QueryRowContext(ctx, "SELECT 1").Scan(&result)
	tests["simple_query"] = map[string]interface{}{
		"success": err == nil,
		"result":  result,
		"error":   func() string { if err != nil { return err.Error() }; return "" }(),
	}
	
	// Test 2: Table exists
	var tableCount int
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'").Scan(&tableCount)
	tests["table_count"] = map[string]interface{}{
		"success": err == nil,
		"count":   tableCount,
		"error":   func() string { if err != nil { return err.Error() }; return "" }(),
	}
	
	// Test 3: Tenants table
	var tenantCount int
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM tenants").Scan(&tenantCount)
	tests["tenants_table"] = map[string]interface{}{
		"success": err == nil,
		"count":   tenantCount,
		"error":   func() string { if err != nil { return err.Error() }; return "" }(),
	}
	
	c.JSON(http.StatusOK, gin.H{
		"service": "database-test",
		"tests":   tests,
		"timestamp": time.Now().Unix(),
	})
}

func (s *TestServer) redisTestHandler(c *gin.Context) {
	ctx := c.Request.Context()
	
	// Test Redis operations
	tests := make(map[string]interface{})
	
	// Test 1: Ping
	err := s.redis.Ping(ctx).Err()
	tests["ping"] = map[string]interface{}{
		"success": err == nil,
		"error":   func() string { if err != nil { return err.Error() }; return "" }(),
	}
	
	// Test 2: Set/Get/Delete
	testKey := "test_key_" + fmt.Sprintf("%d", time.Now().UnixNano())
	testValue := "test_value"
	
	// Set
	err = s.redis.Set(ctx, testKey, testValue, time.Minute).Err()
	setSuccess := err == nil
	
	// Get
	retrievedValue, err := s.redis.Get(ctx, testKey).Result()
	getSuccess := err == nil && retrievedValue == testValue
	
	// Delete
	err = s.redis.Del(ctx, testKey).Err()
	delSuccess := err == nil
	
	tests["set_get_delete"] = map[string]interface{}{
		"set_success":    setSuccess,
		"get_success":    getSuccess,
		"delete_success": delSuccess,
		"value_match":    retrievedValue == testValue,
	}
	
	// Test 3: Info
	info, err := s.redis.Info(ctx).Result()
	tests["info"] = map[string]interface{}{
		"success":   err == nil,
		"info_size": len(info),
		"error":     func() string { if err != nil { return err.Error() }; return "" }(),
	}
	
	c.JSON(http.StatusOK, gin.H{
		"service": "redis-test",
		"tests":   tests,
		"timestamp": time.Now().Unix(),
	})
}

func (s *TestServer) configHandler(c *gin.Context) {
	// Check admin authentication
	adminToken := c.GetHeader("X-Admin-Token")
	expectedToken := os.Getenv("ADMIN_API_TOKEN")
	
	if adminToken == "" || expectedToken == "" || adminToken != expectedToken {
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Admin authentication required",
			"message": "This endpoint requires admin access",
		})
		return
	}
	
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
		"environment": map[string]string{
			"PG_DSN":                 func() string { if s := os.Getenv("PG_DSN"); s != "" { return "***set***" }; return "not_set" }(),
			"API_AUTH_HMAC_SECRET":   func() string { if s := os.Getenv("API_AUTH_HMAC_SECRET"); s != "" { return "***set***" }; return "not_set" }(),
			"AUDITOR_TOKEN_SECRET":   func() string { if s := os.Getenv("AUDITOR_TOKEN_SECRET"); s != "" { return "***set***" }; return "not_set" }(),
			"ADMIN_API_TOKEN":        func() string { if s := os.Getenv("ADMIN_API_TOKEN"); s != "" { return "***set***" }; return "not_set" }(),
		},
	}
	
	c.JSON(http.StatusOK, config)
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
		// Prevent MIME type sniffing
		c.Header("X-Content-Type-Options", "nosniff")
		
		// Prevent clickjacking attacks
		c.Header("X-Frame-Options", "DENY")
		
		// Enable XSS protection
		c.Header("X-XSS-Protection", "1; mode=block")
		
		// Force HTTPS in production
		c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		
		// Content Security Policy
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		
		// Referrer policy
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		
		// Remove server information
		c.Header("Server", "RelayX")
		
		c.Next()
	})
}

func rateLimiter() gin.HandlerFunc {
	// Create rate limiter: 100 requests per minute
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
		// Check for API key in header
		apiKey := c.GetHeader("X-API-Key")
		if apiKey == "" {
			apiKey = c.GetHeader("Authorization")
			// Remove "Bearer " prefix if present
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
		
		// Basic validation - accept dev token or keys longer than 16 chars
		devToken := os.Getenv("ADMIN_API_TOKEN")
		if apiKey != devToken && len(apiKey) < 16 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid authentication",
				"message": "Invalid API key provided.",
			})
			c.Abort()
			return
		}
		
		// Set user context for downstream handlers
		c.Set("api_key", apiKey)
		c.Set("authenticated", true)
		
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
	
	// Public health endpoints (no auth required)
	router.GET("/health", server.healthHandler)
	router.GET("/ready", server.readyHandler)
	
	// Test endpoints (no auth for testing)
	router.GET("/test/database", server.databaseTestHandler)
	router.GET("/test/redis", server.redisTestHandler)
	
	// Protected admin endpoint
	router.GET("/config", server.configHandler)
	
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
	
	log.Printf("Secure test server starting on port %s", port)
	log.Printf("Public endpoints:")
	log.Printf("  GET  /health - Basic health check")
	log.Printf("  GET  /ready - Readiness check with dependencies")
	log.Printf("  GET  /test/database - Database functionality test")
	log.Printf("  GET  /test/redis - Redis functionality test")
	log.Printf("Protected endpoints (require authentication):")
	log.Printf("  GET  /v1/compliance/frameworks - Sample API endpoint")
	log.Printf("  POST /v1/runtime/meter - Sample API endpoint")
	log.Printf("  GET  /v1/compliance/controls - Sample API endpoint")
	log.Printf("  GET  /v1/admin/invoices - Sample API endpoint")
	log.Printf("Admin endpoints (require admin token):")
	log.Printf("  GET  /config - Configuration status")
	log.Printf("")
	log.Printf("Security features enabled:")
	log.Printf("  ✅ Security headers")
	log.Printf("  ✅ Rate limiting (100 req/min)")
	log.Printf("  ✅ Authentication middleware")
	log.Printf("  ✅ Admin access control")
	
	if err := router.Run(":" + port); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}