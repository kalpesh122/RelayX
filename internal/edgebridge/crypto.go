package edgebridge

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/nacl/secretbox"
)

// BYOK encryption for EdgeBridge payloads
// Reuses TrustMesh envelope encryption pattern

const (
	NonceSize = 24
	KeySize   = 32
)

// EnvelopePayload represents an encrypted payload with envelope encryption
type EnvelopePayload struct {
	EncryptedDEK []byte `json:"encrypted_dek"` // DEK encrypted with tenant KEK
	Nonce        []byte `json:"nonce"`         // Nonce for payload encryption
	Ciphertext   []byte `json:"ciphertext"`    // Encrypted payload
	KEKId        string `json:"kek_id"`        // Reference to tenant KEK
}

// PayloadEncryptor handles BYOK encryption for EdgeBridge
type PayloadEncryptor struct {
	// In production, this would integrate with TrustMesh key management
	// For now, we'll implement basic envelope encryption
}

// NewPayloadEncryptor creates a new payload encryptor
func NewPayloadEncryptor() *PayloadEncryptor {
	return &PayloadEncryptor{}
}

// EncryptPayload encrypts a payload using envelope encryption
func (e *PayloadEncryptor) EncryptPayload(payload []byte, kekID string) (*EnvelopePayload, error) {
	// Generate a random Data Encryption Key (DEK)
	var dek [KeySize]byte
	if _, err := rand.Read(dek[:]); err != nil {
		return nil, fmt.Errorf("failed to generate DEK: %w", err)
	}

	// Generate random nonce
	var nonce [NonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, fmt.Errorf("failed to generate nonce: %w", err)
	}

	// Encrypt payload with DEK
	ciphertext := secretbox.Seal(nil, payload, &nonce, &dek)

	// Get tenant KEK (in production, this would fetch from TrustMesh)
	kek, err := e.getTenantKEK(kekID)
	if err != nil {
		return nil, fmt.Errorf("failed to get tenant KEK: %w", err)
	}

	// Encrypt DEK with KEK
	var kekNonce [NonceSize]byte
	if _, err := rand.Read(kekNonce[:]); err != nil {
		return nil, fmt.Errorf("failed to generate KEK nonce: %w", err)
	}

	encryptedDEK := secretbox.Seal(nil, dek[:], &kekNonce, kek)

	return &EnvelopePayload{
		EncryptedDEK: append(kekNonce[:], encryptedDEK...),
		Nonce:        nonce[:],
		Ciphertext:   ciphertext,
		KEKId:        kekID,
	}, nil
}

// DecryptPayload decrypts an envelope-encrypted payload
func (e *PayloadEncryptor) DecryptPayload(envelope *EnvelopePayload) ([]byte, error) {
	// Get tenant KEK
	kek, err := e.getTenantKEK(envelope.KEKId)
	if err != nil {
		return nil, fmt.Errorf("failed to get tenant KEK: %w", err)
	}

	// Extract KEK nonce and encrypted DEK
	if len(envelope.EncryptedDEK) < NonceSize {
		return nil, fmt.Errorf("invalid encrypted DEK length")
	}

	var kekNonce [NonceSize]byte
	copy(kekNonce[:], envelope.EncryptedDEK[:NonceSize])
	encryptedDEK := envelope.EncryptedDEK[NonceSize:]

	// Decrypt DEK with KEK
	dekBytes, ok := secretbox.Open(nil, encryptedDEK, &kekNonce, kek)
	if !ok {
		return nil, fmt.Errorf("failed to decrypt DEK")
	}

	if len(dekBytes) != KeySize {
		return nil, fmt.Errorf("invalid DEK size")
	}

	var dek [KeySize]byte
	copy(dek[:], dekBytes)

	// Extract nonce for payload decryption
	if len(envelope.Nonce) != NonceSize {
		return nil, fmt.Errorf("invalid nonce size")
	}

	var nonce [NonceSize]byte
	copy(nonce[:], envelope.Nonce)

	// Decrypt payload with DEK
	payload, ok := secretbox.Open(nil, envelope.Ciphertext, &nonce, &dek)
	if !ok {
		return nil, fmt.Errorf("failed to decrypt payload")
	}

	return payload, nil
}

// SerializeEnvelope serializes an envelope payload for database storage
func (e *PayloadEncryptor) SerializeEnvelope(envelope *EnvelopePayload) ([]byte, error) {
	// Simple serialization: kek_id_len(1) + kek_id + nonce_len(1) + nonce + dek_len(2) + encrypted_dek + ciphertext

	kekIDBytes := []byte(envelope.KEKId)
	if len(kekIDBytes) > 255 {
		return nil, fmt.Errorf("KEK ID too long")
	}

	if len(envelope.Nonce) > 255 {
		return nil, fmt.Errorf("nonce too long")
	}

	if len(envelope.EncryptedDEK) > 65535 {
		return nil, fmt.Errorf("encrypted DEK too long")
	}

	result := make([]byte, 0, 4+len(kekIDBytes)+len(envelope.Nonce)+len(envelope.EncryptedDEK)+len(envelope.Ciphertext))

	// KEK ID
	result = append(result, byte(len(kekIDBytes)))
	result = append(result, kekIDBytes...)

	// Nonce
	result = append(result, byte(len(envelope.Nonce)))
	result = append(result, envelope.Nonce...)

	// Encrypted DEK
	result = append(result, byte(len(envelope.EncryptedDEK)>>8), byte(len(envelope.EncryptedDEK)))
	result = append(result, envelope.EncryptedDEK...)

	// Ciphertext
	result = append(result, envelope.Ciphertext...)

	return result, nil
}

// DeserializeEnvelope deserializes an envelope payload from database storage
func (e *PayloadEncryptor) DeserializeEnvelope(data []byte) (*EnvelopePayload, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("invalid envelope data length")
	}

	pos := 0

	// KEK ID
	kekIDLen := int(data[pos])
	pos++
	if pos+kekIDLen > len(data) {
		return nil, fmt.Errorf("invalid KEK ID length")
	}
	kekID := string(data[pos : pos+kekIDLen])
	pos += kekIDLen

	// Nonce
	if pos >= len(data) {
		return nil, fmt.Errorf("missing nonce length")
	}
	nonceLen := int(data[pos])
	pos++
	if pos+nonceLen > len(data) {
		return nil, fmt.Errorf("invalid nonce length")
	}
	nonce := data[pos : pos+nonceLen]
	pos += nonceLen

	// Encrypted DEK
	if pos+2 > len(data) {
		return nil, fmt.Errorf("missing encrypted DEK length")
	}
	dekLen := int(data[pos])<<8 | int(data[pos+1])
	pos += 2
	if pos+dekLen > len(data) {
		return nil, fmt.Errorf("invalid encrypted DEK length")
	}
	encryptedDEK := data[pos : pos+dekLen]
	pos += dekLen

	// Ciphertext
	ciphertext := data[pos:]

	return &EnvelopePayload{
		EncryptedDEK: encryptedDEK,
		Nonce:        nonce,
		Ciphertext:   ciphertext,
		KEKId:        kekID,
	}, nil
}

// getTenantKEK retrieves the tenant's Key Encryption Key
// In production, this would integrate with TrustMesh key management
func (e *PayloadEncryptor) getTenantKEK(kekID string) (*[KeySize]byte, error) {
	// For now, derive a consistent key from KEK ID
	// In production, this would fetch the actual KEK from secure storage
	hash := sha256.Sum256([]byte("kek:" + kekID))
	var kek [KeySize]byte
	copy(kek[:], hash[:])
	return &kek, nil
}

// hashToken creates a secure hash of an agent token
func hashToken(token string) ([]byte, error) {
	return bcrypt.GenerateFromPassword([]byte(token), bcrypt.DefaultCost)
}

// verifyToken verifies a token against its hash
func verifyToken(token string, hash []byte) bool {
	return bcrypt.CompareHashAndPassword(hash, []byte(token)) == nil
}

// EncryptionConfig represents encryption configuration for an inbox
type EncryptionConfig struct {
	Enabled bool   `json:"enabled"`
	KEKId   string `json:"kek_id,omitempty"`
}

// EncryptForStorage encrypts payload for database storage
func (e *PayloadEncryptor) EncryptForStorage(payload []byte, config EncryptionConfig) ([]byte, error) {
	if !config.Enabled {
		return payload, nil
	}

	envelope, err := e.EncryptPayload(payload, config.KEKId)
	if err != nil {
		return nil, err
	}

	return e.SerializeEnvelope(envelope)
}

// DecryptFromStorage decrypts payload from database storage
func (e *PayloadEncryptor) DecryptFromStorage(data []byte, config EncryptionConfig) ([]byte, error) {
	if !config.Enabled {
		return data, nil
	}

	envelope, err := e.DeserializeEnvelope(data)
	if err != nil {
		return nil, err
	}

	return e.DecryptPayload(envelope)
}

// GenerateAgentToken generates a secure agent token
func GenerateAgentToken() (string, error) {
	// Generate 32 random bytes
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("failed to generate random bytes: %w", err)
	}

	// Base64 encode for token
	token := base64.URLEncoding.EncodeToString(tokenBytes)
	return token, nil
}
