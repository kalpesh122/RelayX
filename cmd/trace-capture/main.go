package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/relayx/backend/pkg/trace/capture"
	"github.com/relayx/backend/pkg/trace/store"
	"github.com/relayx/backend/pkg/trace/token"
	"github.com/relayx/backend/pkg/trace/vendors"
	pb "github.com/relayx/backend/proto/trace"
)

// CaptureService handles gRPC capture requests
type CaptureService struct {
	pb.UnimplementedTraceCaptureServer
	
	db        *pgxpool.Pool
	store     *store.Store
	tokenizer *token.Tokenizer
	capturer  *capture.Capturer
	registry  *vendors.Registry
	
	// Metrics
	captureRequests metric.Int64Counter
	captureDuration metric.Int64Histogram
	captureErrors   metric.Int64Counter
}

func main() {
	ctx := context.Background()

	// Setup OpenTelemetry metrics
	if err := setupMetrics(); err != nil {
		log.Fatalf("Failed to setup metrics: %v", err)
	}

	// Create service
	service, err := NewCaptureService(ctx)
	if err != nil {
		log.Fatalf("Failed to create capture service: %v", err)
	}

	// Start gRPC server
	if err := service.Start(ctx); err != nil {
		log.Fatalf("Failed to start service: %v", err)
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down TraceGraph capture service...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := service.Shutdown(ctx); err != nil {
		log.Printf("Service shutdown error: %v", err)
	}

	log.Println("Service stopped")
}

// NewCaptureService creates a new capture service
func NewCaptureService(ctx context.Context) (*CaptureService, error) {
	// Database connection
	databaseURL := getEnv("DATABASE_URL", "postgres://localhost/relayx?sslmode=disable")
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, errors.Wrap(err, "failed to connect to database")
	}

	// Test database connection
	if err := db.Ping(ctx); err != nil {
		return nil, errors.Wrap(err, "failed to ping database")
	}

	// Initialize components
	traceStore, err := store.New(db)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create store")
	}

	tokenSecret := getEnv("TOKEN_HKDF_SECRET", "")
	if tokenSecret == "" {
		return nil, errors.New("TOKEN_HKDF_SECRET environment variable is required")
	}

	tokenizer, err := token.NewFromSecret(tokenSecret)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create tokenizer")
	}

	capturer, err := capture.New(tokenizer)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create capturer")
	}

	registry, err := vendors.New(db)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create vendor registry")
	}

	// Create metrics
	meter := otel.Meter("trace-capture")
	
	captureRequests, err := meter.Int64Counter(
		"capture_requests_total",
		metric.WithDescription("Total number of capture requests"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create capture requests counter")
	}

	captureDuration, err := meter.Int64Histogram(
		"capture_duration_ms",
		metric.WithDescription("Capture request duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create capture duration histogram")
	}

	captureErrors, err := meter.Int64Counter(
		"capture_errors_total",
		metric.WithDescription("Total number of capture errors"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create capture errors counter")
	}

	return &CaptureService{
		db:              db,
		store:           traceStore,
		tokenizer:       tokenizer,
		capturer:        capturer,
		registry:        registry,
		captureRequests: captureRequests,
		captureDuration: captureDuration,
		captureErrors:   captureErrors,
	}, nil
}

// Start starts the gRPC server
func (s *CaptureService) Start(ctx context.Context) error {
	port := getEnv("GRPC_PORT", "9090")
	addr := fmt.Sprintf(":%s", port)

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return errors.Wrapf(err, "failed to listen on %s", addr)
	}

	server := grpc.NewServer()
	pb.RegisterTraceCaptureServer(server, s)

	log.Printf("Starting TraceGraph capture service on %s", addr)

	go func() {
		if err := server.Serve(listener); err != nil {
			log.Fatalf("gRPC server failed: %v", err)
		}
	}()

	// Start vendor registry cache refresh worker
	go s.registry.StartCacheRefreshWorker(ctx)

	return nil
}

// Shutdown gracefully shuts down the service
func (s *CaptureService) Shutdown(ctx context.Context) error {
	// Close database connection
	if s.db != nil {
		s.db.Close()
	}

	return nil
}

// InsertLineage handles gRPC lineage insertion requests
func (s *CaptureService) InsertLineage(ctx context.Context, req *pb.InsertLineageRequest) (*pb.InsertLineageResponse, error) {
	start := time.Now()

	s.captureRequests.Add(ctx, 1)

	// Validate request
	if req.TenantId == "" || req.EventId == "" || req.SubscriptionId == "" || req.EndpointId == "" {
		s.captureErrors.Add(ctx, 1)
		return nil, status.Error(codes.InvalidArgument, "missing required fields")
	}

	// Get vendor for endpoint
	vendorID, err := s.registry.GetVendorForEndpoint(ctx, req.EndpointId)
	if err != nil {
		s.captureErrors.Add(ctx, 1)
		return nil, status.Errorf(codes.NotFound, "vendor not found for endpoint: %v", err)
	}

	// Convert protobuf to internal types
	attempt := capture.AttemptInfo{
		ID:             req.AttemptId,
		TenantID:       req.TenantId,
		EventID:        req.EventId,
		SubscriptionID: req.SubscriptionId,
		EndpointID:     req.EndpointId,
		EventType:      req.EventType,
		DeliveredAt:    time.Unix(req.DeliveredAt, 0),
		BlockID:        req.BlockId,
		ReceiptRef:     convertReceiptRef(req.ReceiptRef),
	}

	// Convert payload from protobuf
	payload, err := convertPayload(req.Payload)
	if err != nil {
		s.captureErrors.Add(ctx, 1)
		return nil, status.Errorf(codes.InvalidArgument, "invalid payload: %v", err)
	}

	// Create capture config
	config := capture.CaptureConfig{
		TenantID: req.TenantId,
		Paths:    req.FieldPaths,
	}

	// Use default paths if none specified
	if len(config.Paths) == 0 {
		config.Paths = capture.DefaultPaths()
	}

	// Capture and insert lineage
	err = s.capturer.CaptureAndInsert(ctx, s.store, config, attempt, vendorID, payload)
	if err != nil {
		s.captureErrors.Add(ctx, 1)
		return nil, status.Errorf(codes.Internal, "lineage capture failed: %v", err)
	}

	// Record metrics
	duration := time.Since(start)
	s.captureDuration.Record(ctx, duration.Milliseconds())

	return &pb.InsertLineageResponse{
		Success: true,
	}, nil
}

// Helper functions

func convertReceiptRef(pbReceipt *pb.ReceiptRef) map[string]interface{} {
	if pbReceipt == nil {
		return nil
	}

	return map[string]interface{}{
		"attempt_id": pbReceipt.AttemptId,
		"block_id":   pbReceipt.BlockId,
		"signature":  pbReceipt.Signature,
		"timestamp":  pbReceipt.Timestamp,
	}
}

func convertPayload(pbPayload *pb.Payload) (map[string]interface{}, error) {
	if pbPayload == nil {
		return nil, errors.New("payload is required")
	}

	payload := make(map[string]interface{})

	for key, value := range pbPayload.Fields {
		switch v := value.Value.(type) {
		case *pb.PayloadValue_StringValue:
			payload[key] = v.StringValue
		case *pb.PayloadValue_IntValue:
			payload[key] = v.IntValue
		case *pb.PayloadValue_FloatValue:
			payload[key] = v.FloatValue
		case *pb.PayloadValue_BoolValue:
			payload[key] = v.BoolValue
		case *pb.PayloadValue_ObjectValue:
			// Recursively convert nested objects
			nested, err := convertNestedObject(v.ObjectValue)
			if err != nil {
				return nil, err
			}
			payload[key] = nested
		case *pb.PayloadValue_ArrayValue:
			// Convert arrays
			arr := make([]interface{}, len(v.ArrayValue.Values))
			for i, item := range v.ArrayValue.Values {
				switch av := item.Value.(type) {
				case *pb.PayloadValue_StringValue:
					arr[i] = av.StringValue
				case *pb.PayloadValue_IntValue:
					arr[i] = av.IntValue
				case *pb.PayloadValue_FloatValue:
					arr[i] = av.FloatValue
				case *pb.PayloadValue_BoolValue:
					arr[i] = av.BoolValue
				}
			}
			payload[key] = arr
		}
	}

	return payload, nil
}

func convertNestedObject(pbObject *pb.PayloadObject) (map[string]interface{}, error) {
	if pbObject == nil {
		return nil, nil
	}

	result := make(map[string]interface{})

	for key, value := range pbObject.Fields {
		switch v := value.Value.(type) {
		case *pb.PayloadValue_StringValue:
			result[key] = v.StringValue
		case *pb.PayloadValue_IntValue:
			result[key] = v.IntValue
		case *pb.PayloadValue_FloatValue:
			result[key] = v.FloatValue
		case *pb.PayloadValue_BoolValue:
			result[key] = v.BoolValue
		case *pb.PayloadValue_ObjectValue:
			nested, err := convertNestedObject(v.ObjectValue)
			if err != nil {
				return nil, err
			}
			result[key] = nested
		}
	}

	return result, nil
}

func setupMetrics() error {
	exporter, err := prometheus.New()
	if err != nil {
		return err
	}

	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter))
	otel.SetMeterProvider(provider)

	return nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}