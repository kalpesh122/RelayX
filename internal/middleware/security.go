package middleware

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// SecurityHeaders adds essential security headers to all responses
func SecurityHeaders() gin.HandlerFunc {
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

// CORS configures Cross-Origin Resource Sharing
func CORS() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		
		// List of allowed origins (configure per environment)
		allowedOrigins := []string{
			"http://localhost:3000",
			"http://localhost:3001", 
			"https://app.relayx.com",
		}
		
		// Check if origin is allowed
		originAllowed := false
		for _, allowedOrigin := range allowedOrigins {
			if origin == allowedOrigin {
				originAllowed = true
				break
			}
		}
		
		if originAllowed {
			c.Header("Access-Control-Allow-Origin", origin)
		}
		
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, X-Request-ID")
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Max-Age", "86400")
		
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		
		c.Next()
	})
}

// RateLimiter implements rate limiting to prevent abuse
func RateLimiter() gin.HandlerFunc {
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

// IPRateLimiter implements per-IP rate limiting
func IPRateLimiter() gin.HandlerFunc {
	// Map to store rate limiters per IP
	visitors := make(map[string]*rate.Limiter)
	
	return gin.HandlerFunc(func(c *gin.Context) {
		ip := c.ClientIP()
		
		// Get or create limiter for this IP
		limiter, exists := visitors[ip]
		if !exists {
			// 50 requests per minute per IP
			limiter = rate.NewLimiter(rate.Every(time.Minute/50), 50)
			visitors[ip] = limiter
		}
		
		if !limiter.Allow() {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": "Rate limit exceeded",
				"message": "Too many requests from your IP. Please try again later.",
				"retry_after": 60,
			})
			c.Abort()
			return
		}
		
		c.Next()
	})
}

// RequestLogging logs all requests for security monitoring
func RequestLogging() gin.HandlerFunc {
	return gin.LoggerWithFormatter(func(param gin.LogFormatterParams) string {
		return gin.FormatLogger(param)
	})
}