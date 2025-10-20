package auth

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/redis"
	"github.com/relayx/pkg/types"
)

// Middleware provides authentication and authorization middleware for Gin
type Middleware struct {
	service     *Service
	rateLimiter *redis.RateLimiter
}

// NewMiddleware creates a new auth middleware
func NewMiddleware(service *Service, rateLimiter *redis.RateLimiter) *Middleware {
	return &Middleware{
		service:     service,
		rateLimiter: rateLimiter,
	}
}

// RequireAuth validates API key and adds auth context
func (m *Middleware) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Extract API key from request
		apiKey, err := m.extractAPIKey(c)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_UNAUTHORIZED",
					"message": "Invalid or missing authentication",
					"details": map[string]string{"reason": err.Error()},
				},
			})
			c.Abort()
			return
		}

		// Validate API key
		key, err := m.service.ValidateAPIKey(c.Request.Context(), apiKey)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_UNAUTHORIZED",
					"message": "Invalid API key",
				},
			})
			c.Abort()
			return
		}

		// Add auth context
		ctx := WithAPIKey(c.Request.Context(), key)
		ctx = observability.WithTenantID(ctx, key.TenantID)
		c.Request = c.Request.WithContext(ctx)

		// Store for easy access in handlers
		c.Set("api_key", key)
		c.Set("tenant_id", key.TenantID)

		c.Next()
	}
}

// RequireScope validates that the API key has the required scope
func (m *Middleware) RequireScope(requiredScope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get API key from context (set by RequireAuth)
		keyInterface, exists := c.Get("api_key")
		if !exists {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_INTERNAL",
					"message": "Authentication context missing",
				},
			})
			c.Abort()
			return
		}

		key := keyInterface.(*types.APIKey)
		if !m.service.CheckScope(key, requiredScope) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_FORBIDDEN",
					"message": "Insufficient permissions",
					"details": map[string]string{
						"required_scope": requiredScope,
					},
				},
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// RateLimit applies rate limiting per tenant
func (m *Middleware) RateLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Skip if no rate limiter configured
		if m.rateLimiter == nil {
			c.Next()
			return
		}

		// Get tenant ID from context
		tenantIDInterface, exists := c.Get("tenant_id")
		if !exists {
			// Apply global rate limit for unauthenticated requests
			result, err := m.rateLimiter.CheckGlobal(c.Request.Context(), 100, 200)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": map[string]interface{}{
						"code":    "ERR_INTERNAL",
						"message": "Rate limit check failed",
					},
				})
				c.Abort()
				return
			}

			if !result.Allowed {
				c.Header("X-RateLimit-Limit", "100")
				c.Header("X-RateLimit-Remaining", "0")
				c.Header("X-RateLimit-Reset", result.ResetTime.Format("2006-01-02T15:04:05Z"))
				c.Header("Retry-After", result.RetryAfter.String())

				c.JSON(http.StatusTooManyRequests, gin.H{
					"error": map[string]interface{}{
						"code":    "ERR_RATE_LIMIT_EXCEEDED",
						"message": "Rate limit exceeded",
					},
				})
				c.Abort()
				return
			}

			c.Next()
			return
		}

		tenantID := tenantIDInterface.(string)

		// Apply tenant-specific rate limit
		result, err := m.rateLimiter.CheckTenant(c.Request.Context(), tenantID, 1000, 2000)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_INTERNAL",
					"message": "Rate limit check failed",
				},
			})
			c.Abort()
			return
		}

		// Add rate limit headers
		c.Header("X-RateLimit-Limit", "1000")
		c.Header("X-RateLimit-Remaining", fmt.Sprintf("%d", result.Remaining))
		c.Header("X-RateLimit-Reset", result.ResetTime.Format("2006-01-02T15:04:05Z"))

		if !result.Allowed {
			c.Header("Retry-After", result.RetryAfter.String())
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_RATE_LIMIT_EXCEEDED",
					"message": "Rate limit exceeded",
				},
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// IPRateLimit applies rate limiting per IP address
func (m *Middleware) IPRateLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if m.rateLimiter == nil {
			c.Next()
			return
		}

		// Get client IP
		clientIP := c.ClientIP()

		// Apply IP-based rate limit
		result, err := m.rateLimiter.CheckIP(c.Request.Context(), clientIP, 200, 400)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_INTERNAL",
					"message": "Rate limit check failed",
				},
			})
			c.Abort()
			return
		}

		if !result.Allowed {
			c.Header("X-RateLimit-Limit", "200")
			c.Header("X-RateLimit-Remaining", "0")
			c.Header("X-RateLimit-Reset", result.ResetTime.Format("2006-01-02T15:04:05Z"))
			c.Header("Retry-After", result.RetryAfter.String())

			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_IP_RATE_LIMIT_EXCEEDED",
					"message": "IP rate limit exceeded",
				},
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// CORS adds CORS headers
func (m *Middleware) CORS() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With, X-API-Key")
		c.Header("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, PATCH, DELETE")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	})
}

// Security adds security headers
func (m *Middleware) Security() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-XSS-Protection", "1; mode=block")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Content-Security-Policy", "default-src 'none'")
		c.Next()
	})
}

// RequestID adds a request ID to each request
func (m *Middleware) RequestID() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		requestID := c.GetHeader("X-Request-ID")
		if requestID == "" {
			requestID = GenerateRequestID()
		}

		c.Header("X-Request-ID", requestID)

		// Add to context for logging
		ctx := c.Request.Context()
		ctx = observability.WithTraceID(ctx, requestID)
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	})
}

// extractAPIKey extracts API key from various sources
func (m *Middleware) extractAPIKey(c *gin.Context) (string, error) {
	// Try Authorization header first
	authHeader := c.GetHeader("Authorization")
	if authHeader != "" {
		return ExtractAPIKeyFromHeader(authHeader)
	}

	// Try X-API-Key header
	apiKeyHeader := c.GetHeader("X-API-Key")
	if apiKeyHeader != "" {
		return apiKeyHeader, nil
	}

	// Try query parameter (for WebSocket connections)
	apiKeyParam := c.Query("api_key")
	if apiKeyParam != "" {
		return apiKeyParam, nil
	}

	return "", fmt.Errorf("no API key provided")
}

// Helper functions for handlers

// GetTenantID is a helper to get tenant ID from Gin context
func GetTenantID(c *gin.Context) (string, bool) {
	tenantID, exists := c.Get("tenant_id")
	if !exists {
		return "", false
	}
	return tenantID.(string), true
}

// GetAPIKey is a helper to get API key from Gin context
func GetAPIKey(c *gin.Context) (*types.APIKey, bool) {
	key, exists := c.Get("api_key")
	if !exists {
		return nil, false
	}
	return key.(*types.APIKey), true
}

// RequireTenantParam validates that the tenant in the URL matches the authenticated tenant
func (m *Middleware) RequireTenantParam() gin.HandlerFunc {
	return func(c *gin.Context) {
		urlTenantID := c.Param("tenant_id")
		contextTenantID, exists := GetTenantID(c)

		if !exists {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_INTERNAL",
					"message": "Tenant context missing",
				},
			})
			c.Abort()
			return
		}

		if urlTenantID != "" && urlTenantID != contextTenantID {
			c.JSON(http.StatusForbidden, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_FORBIDDEN",
					"message": "Access denied for this tenant",
				},
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// GenerateRequestID generates a unique request ID
func GenerateRequestID() string {
	return types.NewULID().String()[:16] // Shortened for headers
}
