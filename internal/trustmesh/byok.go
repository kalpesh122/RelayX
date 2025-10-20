package trustmesh

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/errors"
)

// BYOKService manages Bring Your Own Key encryption
type BYOKService struct {
	db       *pgxpool.Pool
	logger   *slog.Logger
	kmsConfig map[string]interface{}
}

// KMSAdapter interface for different KMS providers
type KMSAdapter interface {
	Encrypt(ctx context.Context, keyID string, plaintext []byte) ([]byte, error)
	Decrypt(ctx context.Context, keyID string, ciphertext []byte) ([]byte, error)
	GenerateDataKey(ctx context.Context, keyID string) ([]byte, []byte, error) // plaintext DEK, encrypted DEK
}

// AWSKMSAdapter implements AWS KMS operations
type AWSKMSAdapter struct {
	client *kms.Client
	region string
}

// EnvelopeEncryption represents encrypted data with envelope encryption
type EnvelopeEncryption struct {
	KeyID        string `json:"key_id"`
	EncryptedDEK []byte `json:"encrypted_dek"`
	Nonce        []byte `json:"nonce"`
	Ciphertext   []byte `json:"ciphertext"`
}

// NewBYOKService creates a new BYOK service
func NewBYOKService(kmsConfig map[string]interface{}, logger *slog.Logger) *BYOKService {
	return &BYOKService{
		logger:    logger.With("component", "byok"),
		kmsConfig: kmsConfig,
	}
}

// CreateKey registers a new BYOK key
func (bs *BYOKService) CreateKey(ctx context.Context, key *BYOKKey) error {
	query := `
		INSERT INTO byok_keys (
			key_id, tenant_id, name, description, kms_provider,
			kms_key_id, kms_region, credentials_enc, key_version,
			algorithm, key_size, rotation_days, status
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING created_at, updated_at`

	// Encrypt credentials before storing
	credentialsEnc, err := bs.encryptCredentials(key.Credentials)
	if err != nil {
		return errors.Wrap(err, "failed to encrypt credentials")
	}

	err = bs.db.QueryRow(ctx, query,
		key.KeyID, key.TenantID, key.Name, key.Description,
		key.KMSProvider, key.KMSKeyID, key.KMSRegion,
		credentialsEnc, key.KeyVersion, key.Algorithm,
		key.KeySize, key.RotationDays, key.Status,
	).Scan(&key.CreatedAt, &key.UpdatedAt)

	if err != nil {
		return errors.Wrap(err, "failed to create BYOK key")
	}

	bs.logger.Info("created BYOK key",
		"key_id", key.KeyID,
		"tenant_id", key.TenantID,
		"kms_provider", key.KMSProvider)

	return nil
}

// GetKey retrieves a BYOK key by ID
func (bs *BYOKService) GetKey(ctx context.Context, keyID string) (*BYOKKey, error) {
	query := `
		SELECT key_id, tenant_id, name, description, kms_provider,
		       kms_key_id, kms_region, credentials_enc, key_version,
		       algorithm, key_size, rotation_days, status,
		       expires_at, created_at, updated_at
		FROM byok_keys
		WHERE key_id = $1 AND status = 'active'`

	var key BYOKKey
	var credentialsEnc []byte

	err := bs.db.QueryRow(ctx, query, keyID).Scan(
		&key.KeyID, &key.TenantID, &key.Name, &key.Description,
		&key.KMSProvider, &key.KMSKeyID, &key.KMSRegion,
		&credentialsEnc, &key.KeyVersion, &key.Algorithm,
		&key.KeySize, &key.RotationDays, &key.Status,
		&key.ExpiresAt, &key.CreatedAt, &key.UpdatedAt,
	)

	if err != nil {
		return nil, errors.Wrap(err, "failed to get BYOK key")
	}

	// Decrypt credentials
	credentials, err := bs.decryptCredentials(credentialsEnc)
	if err != nil {
		return nil, errors.Wrap(err, "failed to decrypt credentials")
	}
	key.Credentials = credentials

	return &key, nil
}

// EncryptData encrypts data using envelope encryption with BYOK
func (bs *BYOKService) EncryptData(ctx context.Context, keyID string, plaintext []byte) (*EnvelopeEncryption, error) {
	// Get BYOK key
	key, err := bs.GetKey(ctx, keyID)
	if err != nil {
		return nil, err
	}

	// Get KMS adapter
	adapter, err := bs.getKMSAdapter(key)
	if err != nil {
		return nil, err
	}

	// Generate data encryption key (DEK)
	dek, encryptedDEK, err := adapter.GenerateDataKey(ctx, key.KMSKeyID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to generate data key")
	}
	defer func() {
		// Clear DEK from memory
		for i := range dek {
			dek[i] = 0
		}
	}()

	// Generate nonce
	nonce := make([]byte, 12) // GCM nonce
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.Wrap(err, "failed to generate nonce")
	}

	// Create AES-GCM cipher with DEK
	cipher, err := aes.NewCipher(dek)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cipher")
	}

	gcm, err := cipher.NewGCM()
	if err != nil {
		return nil, errors.Wrap(err, "failed to create GCM")
	}

	// Encrypt plaintext with DEK
	ciphertext := gcm.Seal(nil, nonce, plaintext, nil)

	return &EnvelopeEncryption{
		KeyID:        keyID,
		EncryptedDEK: encryptedDEK,
		Nonce:        nonce,
		Ciphertext:   ciphertext,
	}, nil
}

// DecryptData decrypts envelope-encrypted data
func (bs *BYOKService) DecryptData(ctx context.Context, envelope *EnvelopeEncryption) ([]byte, error) {
	// Get BYOK key
	key, err := bs.GetKey(ctx, envelope.KeyID)
	if err != nil {
		return nil, err
	}

	// Get KMS adapter
	adapter, err := bs.getKMSAdapter(key)
	if err != nil {
		return nil, err
	}

	// Decrypt DEK
	dek, err := adapter.Decrypt(ctx, key.KMSKeyID, envelope.EncryptedDEK)
	if err != nil {
		return nil, errors.Wrap(err, "failed to decrypt data key")
	}
	defer func() {
		// Clear DEK from memory
		for i := range dek {
			dek[i] = 0
		}
	}()

	// Create AES-GCM cipher with DEK
	cipher, err := aes.NewCipher(dek)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cipher")
	}

	gcm, err := cipher.NewGCM()
	if err != nil {
		return nil, errors.Wrap(err, "failed to create GCM")
	}

	// Decrypt ciphertext
	plaintext, err := gcm.Open(nil, envelope.Nonce, envelope.Ciphertext, nil)
	if err != nil {
		return nil, errors.Wrap(err, "failed to decrypt data")
	}

	return plaintext, nil
}

// KMS Adapter implementations

// NewAWSKMSAdapter creates a new AWS KMS adapter
func NewAWSKMSAdapter(region string) (*AWSKMSAdapter, error) {
	cfg, err := config.LoadDefaultConfig(context.TODO(), config.WithRegion(region))
	if err != nil {
		return nil, errors.Wrap(err, "failed to load AWS config")
	}

	return &AWSKMSAdapter{
		client: kms.NewFromConfig(cfg),
		region: region,
	}, nil
}

// GenerateDataKey generates a new data encryption key
func (a *AWSKMSAdapter) GenerateDataKey(ctx context.Context, keyID string) ([]byte, []byte, error) {
	input := &kms.GenerateDataKeyInput{
		KeyId:   &keyID,
		KeySpec: "AES_256",
	}

	result, err := a.client.GenerateDataKey(ctx, input)
	if err != nil {
		return nil, nil, errors.Wrap(err, "AWS KMS GenerateDataKey failed")
	}

	return result.Plaintext, result.CiphertextBlob, nil
}

// Encrypt encrypts data using KMS
func (a *AWSKMSAdapter) Encrypt(ctx context.Context, keyID string, plaintext []byte) ([]byte, error) {
	input := &kms.EncryptInput{
		KeyId:     &keyID,
		Plaintext: plaintext,
	}

	result, err := a.client.Encrypt(ctx, input)
	if err != nil {
		return nil, errors.Wrap(err, "AWS KMS Encrypt failed")
	}

	return result.CiphertextBlob, nil
}

// Decrypt decrypts data using KMS
func (a *AWSKMSAdapter) Decrypt(ctx context.Context, keyID string, ciphertext []byte) ([]byte, error) {
	input := &kms.DecryptInput{
		CiphertextBlob: ciphertext,
	}

	result, err := a.client.Decrypt(ctx, input)
	if err != nil {
		return nil, errors.Wrap(err, "AWS KMS Decrypt failed")
	}

	return result.Plaintext, nil
}

// Helper methods

func (bs *BYOKService) getKMSAdapter(key *BYOKKey) (KMSAdapter, error) {
	switch key.KMSProvider {
	case "aws-kms":
		return NewAWSKMSAdapter(key.KMSRegion)
	default:
		return nil, fmt.Errorf("unsupported KMS provider: %s", key.KMSProvider)
	}
}

func (bs *BYOKService) encryptCredentials(credentials map[string]string) ([]byte, error) {
	// TODO: Implement credentials encryption with a master key
	// For now, just base64 encode (NOT SECURE - placeholder only)
	if len(credentials) == 0 {
		return []byte{}, nil
	}

	data := ""
	for k, v := range credentials {
		data += fmt.Sprintf("%s=%s;", k, v)
	}

	return []byte(base64.StdEncoding.EncodeToString([]byte(data))), nil
}

func (bs *BYOKService) decryptCredentials(encrypted []byte) (map[string]string, error) {
	// TODO: Implement credentials decryption with a master key
	// For now, just base64 decode (NOT SECURE - placeholder only)
	if len(encrypted) == 0 {
		return map[string]string{}, nil
	}

	data, err := base64.StdEncoding.DecodeString(string(encrypted))
	if err != nil {
		return nil, err
	}

	credentials := make(map[string]string)
	// Parse key=value; pairs
	// This is a simplified parser - production would use proper serialization
	return credentials, nil
}