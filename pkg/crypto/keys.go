package crypto

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	// API key format: prefix.secret_part
	// Example: rk_live_randomhex.64charshexsecret...
	APIKeyPrefixLength = 8  // Length of the prefix part
	APIKeySecretLength = 32 // Length of the secret part in bytes
)

// APIKey represents a generated API key
type APIKey struct {
	Prefix string // Public part (e.g., "rk_live_")
	Secret string // Full secret including prefix
	Hash   string // Hash to store in database
}

// GenerateAPIKey generates a new API key with prefix and secret
func GenerateAPIKey(env string) (*APIKey, error) {
	// Generate prefix: rk_{env}_{random}
	prefixRandom := make([]byte, 4)
	if _, err := rand.Read(prefixRandom); err != nil {
		return nil, fmt.Errorf("failed to generate prefix random: %w", err)
	}

	prefix := fmt.Sprintf("rk_%s_%x", env, prefixRandom)

	// Generate secret part
	secretBytes := make([]byte, APIKeySecretLength)
	if _, err := rand.Read(secretBytes); err != nil {
		return nil, fmt.Errorf("failed to generate secret: %w", err)
	}

	secretPart := hex.EncodeToString(secretBytes)

	// Combine prefix and secret
	fullSecret := prefix + "." + secretPart

	// Generate hash for storage
	hash, err := HashAPIKey(fullSecret)
	if err != nil {
		return nil, fmt.Errorf("failed to hash API key: %w", err)
	}

	return &APIKey{
		Prefix: prefix,
		Secret: fullSecret,
		Hash:   hash,
	}, nil
}

// HashAPIKey creates a hash of the API key using Argon2id
func HashAPIKey(secret string) (string, error) {
	// Generate salt
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("failed to generate salt: %w", err)
	}

	// Hash using Argon2id
	hash := argon2.IDKey([]byte(secret), salt, 1, 64*1024, 4, 32)

	// Encode as hex with salt prepended
	encoded := hex.EncodeToString(salt) + ":" + hex.EncodeToString(hash)
	return encoded, nil
}

// VerifyAPIKey verifies an API key against its stored hash
func VerifyAPIKey(secret, storedHash string) (bool, error) {
	// Parse stored hash
	parts := strings.Split(storedHash, ":")
	if len(parts) != 2 {
		return false, fmt.Errorf("invalid hash format")
	}

	salt, err := hex.DecodeString(parts[0])
	if err != nil {
		return false, fmt.Errorf("failed to decode salt: %w", err)
	}

	storedHashBytes, err := hex.DecodeString(parts[1])
	if err != nil {
		return false, fmt.Errorf("failed to decode hash: %w", err)
	}

	// Hash the provided secret
	hash := argon2.IDKey([]byte(secret), salt, 1, 64*1024, 4, 32)

	// Compare hashes
	return hmac.Equal(hash, storedHashBytes), nil
}

// ExtractPrefixFromAPIKey extracts the prefix from a full API key
func ExtractPrefixFromAPIKey(secret string) string {
	parts := strings.Split(secret, ".")
	if len(parts) != 2 {
		return ""
	}
	return parts[0]
}

// ValidateAPIKeyFormat validates the format of an API key
func ValidateAPIKeyFormat(secret string) error {
	if secret == "" {
		return fmt.Errorf("API key is empty")
	}

	parts := strings.Split(secret, ".")
	if len(parts) != 2 {
		return fmt.Errorf("API key must have format: prefix.secret")
	}

	prefix := parts[0]
	secretPart := parts[1]

	// Validate prefix format: rk_{env}_{random}
	if !strings.HasPrefix(prefix, "rk_") {
		return fmt.Errorf("API key prefix must start with 'rk_'")
	}

	prefixParts := strings.Split(prefix, "_")
	if len(prefixParts) != 3 {
		return fmt.Errorf("API key prefix must have format: rk_{env}_{random}")
	}

	// Validate secret part length
	if len(secretPart) != APIKeySecretLength*2 { // hex encoded
		return fmt.Errorf("API key secret part must be %d hex characters", APIKeySecretLength*2)
	}

	// Validate secret part is hex
	if _, err := hex.DecodeString(secretPart); err != nil {
		return fmt.Errorf("API key secret part must be valid hex")
	}

	return nil
}

// HMAC signing for webhooks

// SignPayload creates an HMAC-SHA256 signature for webhook payload
func SignPayload(payload []byte, secret []byte, timestamp int64) (string, error) {
	// Create message: timestamp.payload
	message := fmt.Sprintf("%d.%s", timestamp, payload)

	// Create HMAC
	h := hmac.New(sha256.New, secret)
	if _, err := h.Write([]byte(message)); err != nil {
		return "", fmt.Errorf("failed to write to HMAC: %w", err)
	}

	// Return hex-encoded signature
	signature := hex.EncodeToString(h.Sum(nil))
	return signature, nil
}

// VerifyWebhookSignature verifies a webhook signature
func VerifyWebhookSignature(payload []byte, secret []byte, timestamp int64, signature string) (bool, error) {
	// Generate expected signature
	expected, err := SignPayload(payload, secret, timestamp)
	if err != nil {
		return false, fmt.Errorf("failed to generate expected signature: %w", err)
	}

	// Compare signatures using constant-time comparison
	return hmac.Equal([]byte(expected), []byte(signature)), nil
}

// ParseWebhookSignature parses the X-RelayX-Signature header
func ParseWebhookSignature(header string) (version string, timestamp int64, signature string, err error) {
	// Format: v1,t=1692782885,sig=abc123...
	parts := strings.Split(header, ",")
	if len(parts) < 3 {
		return "", 0, "", fmt.Errorf("invalid signature header format")
	}

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "v") {
			version = part
		} else if strings.HasPrefix(part, "t=") {
			if _, err := fmt.Sscanf(part, "t=%d", &timestamp); err != nil {
				return "", 0, "", fmt.Errorf("failed to parse timestamp: %w", err)
			}
		} else if strings.HasPrefix(part, "sig=") {
			signature = strings.TrimPrefix(part, "sig=")
		}
	}

	if version == "" || timestamp == 0 || signature == "" {
		return "", 0, "", fmt.Errorf("missing required signature components")
	}

	return version, timestamp, signature, nil
}

// BuildWebhookSignature builds the X-RelayX-Signature header value
func BuildWebhookSignature(version string, timestamp int64, signature string) string {
	return fmt.Sprintf("%s,t=%d,sig=%s", version, timestamp, signature)
}

// IsSignatureExpired checks if a signature timestamp is within acceptable range
func IsSignatureExpired(timestamp int64, toleranceSeconds int64) bool {
	now := time.Now().Unix()
	diff := now - timestamp

	// Allow both past and future timestamps within tolerance
	return diff > toleranceSeconds || diff < -toleranceSeconds
}

// Webhook secret management

// WebhookSecret represents a versioned webhook signing secret
type WebhookSecret struct {
	Version int    `json:"version"`
	Secret  []byte `json:"-"` // Never serialize
	Hash    string `json:"hash"`
}

// GenerateWebhookSecret generates a new webhook signing secret
func GenerateWebhookSecret(version int) (*WebhookSecret, error) {
	// Generate 32-byte secret
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("failed to generate webhook secret: %w", err)
	}

	// Hash the secret for storage
	hash, err := HashWebhookSecret(secret)
	if err != nil {
		return nil, fmt.Errorf("failed to hash webhook secret: %w", err)
	}

	return &WebhookSecret{
		Version: version,
		Secret:  secret,
		Hash:    hash,
	}, nil
}

// HashWebhookSecret creates a hash of the webhook secret
func HashWebhookSecret(secret []byte) (string, error) {
	// Use SHA256 for webhook secrets (they're already random)
	hash := sha256.Sum256(secret)
	return hex.EncodeToString(hash[:]), nil
}

// Security utilities

// GenerateRandomBytes generates cryptographically secure random bytes
func GenerateRandomBytes(n int) ([]byte, error) {
	bytes := make([]byte, n)
	if _, err := rand.Read(bytes); err != nil {
		return nil, fmt.Errorf("failed to generate random bytes: %w", err)
	}
	return bytes, nil
}

// GenerateRandomString generates a random hex string of specified length
func GenerateRandomString(length int) (string, error) {
	bytes, err := GenerateRandomBytes(length / 2)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// ConstantTimeStringCompare performs constant-time string comparison
func ConstantTimeStringCompare(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}
