package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/meter"
)

type AggregationService struct {
	db    *pgxpool.Pool
	redis *redis.Client
	store *store.Store
	meter *meter.Meter
}

func main() {
	ctx := context.Background()
	
	service, err := NewAggregationService(ctx)
	if err != nil {
		log.Fatalf("Failed to create aggregation service: %v", err)
	}
	defer service.Close()
	
	log.Println("RevenueGrid Aggregation Service starting...")
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	
	for {
		select {
		case <-ticker.C:
			if err := service.processEvents(ctx); err != nil {
				log.Printf("Error processing events: %v", err)
			}
		case <-quit:
			log.Println("Shutting down aggregation service...")
			return
		}
	}
}

func NewAggregationService(ctx context.Context) (*AggregationService, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://localhost:6379"
	}
	
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, err
	}
	
	redisClient := redis.NewClient(opt)
	
	if err := redisClient.Ping(ctx).Err(); err != nil {
		return nil, err
	}
	
	store := store.New(db)
	meter := meter.New(store, redisClient)
	
	return &AggregationService{
		db:    db,
		redis: redisClient,
		store: store,
		meter: meter,
	}, nil
}

func (s *AggregationService) processEvents(ctx context.Context) error {
	batchSize := getEnvInt("AGGREGATION_BATCH_SIZE", 100)
	
	log.Printf("Processing metering events batch (size: %d)", batchSize)
	
	start := time.Now()
	err := s.meter.ProcessBatch(ctx, batchSize)
	duration := time.Since(start)
	
	if err != nil {
		log.Printf("Failed to process batch: %v", err)
		return err
	}
	
	log.Printf("Processed batch in %v", duration)
	return nil
}

func (s *AggregationService) Close() {
	if s.db != nil {
		s.db.Close()
	}
	if s.redis != nil {
		s.redis.Close()
	}
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

