package evidence

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"cloud.google.com/go/storage"
	"github.com/aws/aws-sdk-go-v2/aws"
	aws_config "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	
	"github.com/RelayX/Backend/pkg/comp/types"
)

type Storage interface {
	Put(ctx context.Context, key string, data io.Reader, metadata map[string]string) (string, error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	GetSignedURL(ctx context.Context, key string, expiry time.Duration) (string, error)
}

type Store interface {
	CreateEvidence(ctx context.Context, e *types.Evidence) error
	GetEvidence(ctx context.Context, evidenceID string) (*types.Evidence, error)
}

type Service struct {
	store   Store
	storage Storage
}

func New(store Store, storageBackend string, config map[string]string) (*Service, error) {
	var storage Storage
	var err error

	switch storageBackend {
	case "s3":
		storage, err = NewS3Storage(config)
	case "gcs":
		storage, err = NewGCSStorage(config)
	case "fs":
		storage, err = NewFSStorage(config)
	default:
		return nil, fmt.Errorf("unsupported storage backend: %s", storageBackend)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to initialize storage: %w", err)
	}

	return &Service{
		store:   store,
		storage: storage,
	}, nil
}

func (s *Service) Put(ctx context.Context, tenantID, kind, source string, data io.Reader, meta map[string]interface{}, ttl *time.Duration) (string, []byte, string, error) {
	evidenceID := generateID()
	
	hashReader, hashWriter := io.Pipe()
	teeReader := io.TeeReader(data, hashWriter)
	
	var hash []byte
	var hashErr error
	hashDone := make(chan struct{})
	
	go func() {
		defer hashWriter.Close()
		defer close(hashDone)
		
		hasher := sha256.New()
		if _, err := io.Copy(hasher, hashReader); err == nil {
			hash = hasher.Sum(nil)
		} else {
			hashErr = err
		}
	}()
	
	key := fmt.Sprintf("%s/%s/%s", tenantID, kind, evidenceID)
	
	metadata := map[string]string{
		"tenant_id":    tenantID,
		"kind":         kind,
		"source":       source,
		"evidence_id":  evidenceID,
	}
	for k, v := range meta {
		metadata[fmt.Sprintf("meta_%s", k)] = fmt.Sprintf("%v", v)
	}
	
	url, err := s.storage.Put(ctx, key, teeReader, metadata)
	if err != nil {
		return "", nil, "", fmt.Errorf("failed to store evidence: %w", err)
	}
	
	<-hashDone
	if hashErr != nil {
		return "", nil, "", fmt.Errorf("failed to compute hash: %w", hashErr)
	}
	
	var expiresAt *time.Time
	if ttl != nil {
		expiry := time.Now().Add(*ttl)
		expiresAt = &expiry
	}
	
	evidence := &types.Evidence{
		ID:         evidenceID,
		TenantID:   tenantID,
		Kind:       kind,
		Source:     source,
		CapturedAt: time.Now(),
		HashSHA256: hash,
		Bytes:      0, // TODO: capture actual byte count
		URL:        url,
		Meta:       meta,
		ExpiresAt:  expiresAt,
	}
	
	if err := s.store.CreateEvidence(ctx, evidence); err != nil {
		return "", nil, "", fmt.Errorf("failed to save evidence metadata: %w", err)
	}
	
	return evidenceID, hash, url, nil
}

func (s *Service) GetSignedURL(ctx context.Context, evidenceID string, expiry time.Duration) (string, error) {
	evidence, err := s.store.GetEvidence(ctx, evidenceID)
	if err != nil {
		return "", fmt.Errorf("failed to get evidence: %w", err)
	}
	if evidence == nil {
		return "", fmt.Errorf("evidence not found: %s", evidenceID)
	}
	
	if evidence.ExpiresAt != nil && time.Now().After(*evidence.ExpiresAt) {
		return "", fmt.Errorf("evidence has expired")
	}
	
	key := fmt.Sprintf("%s/%s/%s", evidence.TenantID, evidence.Kind, evidence.ID)
	return s.storage.GetSignedURL(ctx, key, expiry)
}

type S3Storage struct {
	client *s3.Client
	bucket string
}

func NewS3Storage(config map[string]string) (*S3Storage, error) {
	bucket, ok := config["bucket"]
	if !ok {
		return nil, fmt.Errorf("S3 bucket not specified")
	}
	
	region, ok := config["region"]
	if !ok {
		region = "us-east-1"
	}
	
	cfg, err := aws_config.LoadDefaultConfig(context.Background(),
		aws_config.WithRegion(region))
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}
	
	return &S3Storage{
		client: s3.NewFromConfig(cfg),
		bucket: bucket,
	}, nil
}

func (s *S3Storage) Put(ctx context.Context, key string, data io.Reader, metadata map[string]string) (string, error) {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:   aws.String(s.bucket),
		Key:      aws.String(key),
		Body:     data,
		Metadata: metadata,
	})
	if err != nil {
		return "", err
	}
	
	return fmt.Sprintf("s3://%s/%s", s.bucket, key), nil
}

func (s *S3Storage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	result, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, err
	}
	
	return result.Body, nil
}

func (s *S3Storage) GetSignedURL(ctx context.Context, key string, expiry time.Duration) (string, error) {
	presignClient := s3.NewPresignClient(s.client)
	result, err := presignClient.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}, func(opts *s3.PresignOptions) {
		opts.Expires = expiry
	})
	if err != nil {
		return "", err
	}
	
	return result.URL, nil
}

type GCSStorage struct {
	client *storage.Client
	bucket string
}

func NewGCSStorage(config map[string]string) (*GCSStorage, error) {
	bucket, ok := config["bucket"]
	if !ok {
		return nil, fmt.Errorf("GCS bucket not specified")
	}
	
	client, err := storage.NewClient(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to create GCS client: %w", err)
	}
	
	return &GCSStorage{
		client: client,
		bucket: bucket,
	}, nil
}

func (g *GCSStorage) Put(ctx context.Context, key string, data io.Reader, metadata map[string]string) (string, error) {
	obj := g.client.Bucket(g.bucket).Object(key)
	writer := obj.NewWriter(ctx)
	
	if metadata != nil {
		writer.Metadata = metadata
	}
	
	if _, err := io.Copy(writer, data); err != nil {
		writer.Close()
		return "", err
	}
	
	if err := writer.Close(); err != nil {
		return "", err
	}
	
	return fmt.Sprintf("gs://%s/%s", g.bucket, key), nil
}

func (g *GCSStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	obj := g.client.Bucket(g.bucket).Object(key)
	return obj.NewReader(ctx)
}

func (g *GCSStorage) GetSignedURL(ctx context.Context, key string, expiry time.Duration) (string, error) {
	obj := g.client.Bucket(g.bucket).Object(key)
	
	opts := &storage.SignedURLOptions{
		Method:  "GET",
		Expires: time.Now().Add(expiry),
	}
	
	return obj.SignedURL(opts)
}

type FSStorage struct {
	basePath string
}

func NewFSStorage(config map[string]string) (*FSStorage, error) {
	basePath, ok := config["path"]
	if !ok {
		basePath = "/tmp/evidence"
	}
	
	if err := os.MkdirAll(basePath, 0755); err != nil {
		return nil, fmt.Errorf("failed to create storage directory: %w", err)
	}
	
	return &FSStorage{
		basePath: basePath,
	}, nil
}

func (f *FSStorage) Put(ctx context.Context, key string, data io.Reader, metadata map[string]string) (string, error) {
	fullPath := filepath.Join(f.basePath, key)
	dir := filepath.Dir(fullPath)
	
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}
	
	file, err := os.Create(fullPath)
	if err != nil {
		return "", fmt.Errorf("failed to create file: %w", err)
	}
	defer file.Close()
	
	if _, err := io.Copy(file, data); err != nil {
		return "", fmt.Errorf("failed to write data: %w", err)
	}
	
	return fmt.Sprintf("file://%s", fullPath), nil
}

func (f *FSStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	fullPath := filepath.Join(f.basePath, key)
	return os.Open(fullPath)
}

func (f *FSStorage) GetSignedURL(ctx context.Context, key string, expiry time.Duration) (string, error) {
	fullPath := filepath.Join(f.basePath, key)
	return fmt.Sprintf("file://%s", fullPath), nil
}

func generateID() string {
	return fmt.Sprintf("01HXMPLE%d", time.Now().UnixNano())
}

