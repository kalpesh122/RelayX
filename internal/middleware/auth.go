package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// AuthRequired middleware enforces authentication for protected endpoints
func AuthRequired() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		// Check for API key in header
		apiKey := c.GetHeader("X-API-Key")
		if apiKey == "" {
			apiKey = c.GetHeader("Authorization")
			// Remove "Bearer " prefix if present
			if strings.HasPrefix(apiKey, "Bearer ") {
				apiKey = strings.TrimPrefix(apiKey, "Bearer ")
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
		
		// Validate API key
		if !isValidAPIKey(apiKey) {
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

// HMACAuth validates HMAC-signed requests
func HMACAuth() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		signature := c.GetHeader("X-Signature")
		timestamp := c.GetHeader("X-Timestamp")
		
		if signature == "" || timestamp == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Authentication required",
				"message": "Missing X-Signature or X-Timestamp headers.",
			})
			c.Abort()
			return
		}
		
		// Check timestamp freshness (within 5 minutes)
		if !isTimestampValid(timestamp) {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Request expired",
				"message": "Request timestamp is too old or invalid.",
			})
			c.Abort()
			return
		}
		
		// Read request body for signature validation
		body, err := c.GetRawData()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid request",
				"message": "Could not read request body.",
			})
			c.Abort()
			return
		}
		
		// Validate HMAC signature
		if !isValidHMACSignature(signature, timestamp, string(body)) {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid signature",
				"message": "HMAC signature validation failed.",
			})
			c.Abort()
			return
		}
		
		// Restore body for downstream handlers
		c.Request.Body = gin.CreateTestContext().Request.Body
		
		c.Set("authenticated", true)
		c.Set("auth_method", "hmac")
		
		c.Next()
	})
}

// AdminAuth requires admin-level authentication
func AdminAuth() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		adminToken := c.GetHeader("X-Admin-Token")
		if adminToken == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Admin authentication required",
				"message": "Missing X-Admin-Token header.",
			})
			c.Abort()
			return
		}
		
		expectedToken := os.Getenv("ADMIN_API_TOKEN")
		if expectedToken == "" || adminToken != expectedToken {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Invalid admin credentials",
				"message": "Invalid admin token provided.",
			})
			c.Abort()
			return
		}
		
		c.Set("admin", true)
		c.Set("authenticated", true)
		
		c.Next()
	})
}

// isValidAPIKey validates the provided API key
func isValidAPIKey(apiKey string) bool {
	// For development, accept the dev token
	devToken := os.Getenv("ADMIN_API_TOKEN")
	if devToken != "" && apiKey == devToken {
		return true
	}
	
	// Add your API key validation logic here
	// This could involve:
	// - Database lookup
	// - JWT token validation
	// - External service validation
	
	// For now, reject empty or obviously invalid keys
	if len(apiKey) < 16 {
		return false
	}
	
	// Basic validation - in production, implement proper key validation
	return true
}

// isValidHMACSignature validates HMAC signature
func isValidHMACSignature(signature, timestamp, body string) bool {
	secret := os.Getenv("API_AUTH_HMAC_SECRET")
	if secret == "" {
		return false
	}
	
	// Create message to sign: timestamp + body
	message := timestamp + body
	
	// Generate expected signature
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(message))
	expectedSignature := hex.EncodeToString(h.Sum(nil))
	
	// Compare signatures using constant time comparison
	return hmac.Equal([]byte(signature), []byte(expectedSignature))
}

// isTimestampValid checks if timestamp is within acceptable range
func isTimestampValid(timestampStr string) bool {
	// Parse timestamp
	timestamp, err := time.Parse(time.RFC3339, timestampStr)
	if err != nil {
		return false
	}
	
	// Check if timestamp is within 5 minutes of current time
	now := time.Now()
	diff := now.Sub(timestamp)
	if diff < 0 {
		diff = -diff
	}
	
	return diff <= 5*time.Minute
}