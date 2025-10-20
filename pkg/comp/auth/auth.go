package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/RelayX/Backend/pkg/comp/types"
)

type AuthService struct {
	hmacSecret       []byte
	auditorSecret    []byte
	sessionStore     SessionStore
}

type SessionStore interface {
	GetAuditorSession(ctx context.Context, tokenHash []byte) (*types.AuditorSession, error)
}

type AuditorToken struct {
	SessionID string                 `json:"session_id"`
	TenantID  string                 `json:"tenant_id"`
	Scope     map[string]interface{} `json:"scope"`
	ExpiresAt int64                  `json:"expires_at"`
}

func New(hmacSecret, auditorSecret string, sessionStore SessionStore) *AuthService {
	return &AuthService{
		hmacSecret:    []byte(hmacSecret),
		auditorSecret: []byte(auditorSecret),
		sessionStore:  sessionStore,
	}
}

func (a *AuthService) HMACMiddleware() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authorization header required"})
			c.Abort()
			return
		}

		if !strings.HasPrefix(authHeader, "Bearer ") {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Bearer token required"})
			c.Abort()
			return
		}

		token := strings.TrimPrefix(authHeader, "Bearer ")
		if !a.verifyHMAC(token) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid token"})
			c.Abort()
			return
		}

		c.Set("auth_type", "admin")
		c.Set("token", token)
		c.Next()
	})
}

func (a *AuthService) AuditorMiddleware() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authorization header required"})
			c.Abort()
			return
		}

		if !strings.HasPrefix(authHeader, "Bearer ") {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Bearer token required"})
			c.Abort()
			return
		}

		token := strings.TrimPrefix(authHeader, "Bearer ")
		
		auditorToken, err := a.verifyAuditorToken(c.Request.Context(), token)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid auditor token"})
			c.Abort()
			return
		}

		if time.Now().Unix() > auditorToken.ExpiresAt {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Token expired"})
			c.Abort()
			return
		}

		c.Set("auth_type", "auditor")
		c.Set("session_id", auditorToken.SessionID)
		c.Set("tenant_id", auditorToken.TenantID)
		c.Set("audit_scope", auditorToken.Scope)
		c.Next()
	})
}

func (a *AuthService) OptionalAuth() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.Set("auth_type", "none")
			c.Next()
			return
		}

		if !strings.HasPrefix(authHeader, "Bearer ") {
			c.Set("auth_type", "none")
			c.Next()
			return
		}

		token := strings.TrimPrefix(authHeader, "Bearer ")

		if a.verifyHMAC(token) {
			c.Set("auth_type", "admin")
			c.Set("token", token)
			c.Next()
			return
		}

		if auditorToken, err := a.verifyAuditorToken(c.Request.Context(), token); err == nil {
			if time.Now().Unix() <= auditorToken.ExpiresAt {
				c.Set("auth_type", "auditor")
				c.Set("session_id", auditorToken.SessionID)
				c.Set("tenant_id", auditorToken.TenantID)
				c.Set("audit_scope", auditorToken.Scope)
				c.Next()
				return
			}
		}

		c.Set("auth_type", "none")
		c.Next()
	})
}

func (a *AuthService) RequireAdmin() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		authType, exists := c.Get("auth_type")
		if !exists || authType != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"error": "Admin access required"})
			c.Abort()
			return
		}
		c.Next()
	})
}

func (a *AuthService) RequireAuditor() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		authType, exists := c.Get("auth_type")
		if !exists || authType != "auditor" {
			c.JSON(http.StatusForbidden, gin.H{"error": "Auditor access required"})
			c.Abort()
			return
		}
		c.Next()
	})
}

func (a *AuthService) GenerateAuditorToken(sessionID, tenantID string, scope map[string]interface{}, expiresAt time.Time) (string, error) {
	token := AuditorToken{
		SessionID: sessionID,
		TenantID:  tenantID,
		Scope:     scope,
		ExpiresAt: expiresAt.Unix(),
	}

	jsonData, err := json.Marshal(token)
	if err != nil {
		return "", fmt.Errorf("failed to marshal token: %w", err)
	}

	encodedPayload := base64.RawURLEncoding.EncodeToString(jsonData)
	
	mac := hmac.New(sha256.New, a.auditorSecret)
	mac.Write([]byte(encodedPayload))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return fmt.Sprintf("%s.%s", encodedPayload, signature), nil
}

func (a *AuthService) verifyAuditorToken(ctx context.Context, tokenStr string) (*AuditorToken, error) {
	parts := strings.Split(tokenStr, ".")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid token format")
	}

	payload := parts[0]
	providedSig := parts[1]

	mac := hmac.New(sha256.New, a.auditorSecret)
	mac.Write([]byte(payload))
	expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(providedSig), []byte(expectedSig)) {
		return nil, fmt.Errorf("invalid signature")
	}

	jsonData, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to decode payload: %w", err)
	}

	var token AuditorToken
	if err := json.Unmarshal(jsonData, &token); err != nil {
		return nil, fmt.Errorf("failed to unmarshal token: %w", err)
	}

	tokenHash := sha256.Sum256([]byte(tokenStr))
	session, err := a.sessionStore.GetAuditorSession(ctx, tokenHash[:])
	if err != nil {
		return nil, fmt.Errorf("failed to verify session: %w", err)
	}
	if session == nil {
		return nil, fmt.Errorf("session not found or expired")
	}

	return &token, nil
}

func (a *AuthService) verifyHMAC(token string) bool {
	if len(token) < 16 {
		return false
	}

	mac := hmac.New(sha256.New, a.hmacSecret)
	mac.Write([]byte(token))
	expectedMAC := hex.EncodeToString(mac.Sum(nil))

	providedMAC := token[len(token)-64:]
	
	return hmac.Equal([]byte(expectedMAC[:32]), []byte(providedMAC[:32]))
}

func (a *AuthService) ApplyAuditScope(c *gin.Context, data interface{}) interface{} {
	authType, exists := c.Get("auth_type")
	if !exists || authType != "auditor" {
		return data
	}

	scope, exists := c.Get("audit_scope")
	if !exists {
		return data
	}

	scopeMap, ok := scope.(map[string]interface{})
	if !ok {
		return data
	}

	redactions, ok := scopeMap["redactions"].(bool)
	if !ok || !redactions {
		return data
	}

	return a.redactPII(data)
}

func (a *AuthService) redactPII(data interface{}) interface{} {
	switch v := data.(type) {
	case map[string]interface{}:
		result := make(map[string]interface{})
		for k, val := range v {
			if a.isPIIField(k) {
				result[k] = a.maskString(fmt.Sprintf("%v", val))
			} else {
				result[k] = a.redactPII(val)
			}
		}
		return result
	case []interface{}:
		result := make([]interface{}, len(v))
		for i, val := range v {
			result[i] = a.redactPII(val)
		}
		return result
	default:
		return v
	}
}

func (a *AuthService) isPIIField(fieldName string) bool {
	piiFields := []string{"email", "name", "token", "secret", "password", "api_key"}
	fieldLower := strings.ToLower(fieldName)
	
	for _, pii := range piiFields {
		if strings.Contains(fieldLower, pii) {
			return true
		}
	}
	return false
}

func (a *AuthService) maskString(s string) string {
	if len(s) <= 4 {
		return "****"
	}
	return s[:2] + strings.Repeat("*", len(s)-4) + s[len(s)-2:]
}

func (a *AuthService) GenerateSecureToken() string {
	bytes := make([]byte, 32)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

