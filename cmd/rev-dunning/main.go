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
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/payments"
	"github.com/RelayX/Backend/pkg/rev/dunning"
)

type DunningService struct {
	db       *pgxpool.Pool
	store    *store.Store
	payments *payments.Service
	dunning  *dunning.Service
}

func main() {
	ctx := context.Background()
	
	service, err := NewDunningService(ctx)
	if err != nil {
		log.Fatalf("Failed to create dunning service: %v", err)
	}
	defer service.Close()
	
	log.Println("RevenueGrid Dunning Service starting...")
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	
	for {
		select {
		case <-ticker.C:
			if err := service.processDunning(ctx); err != nil {
				log.Printf("Error processing dunning: %v", err)
			}
		case <-quit:
			log.Println("Shutting down dunning service...")
			return
		}
	}
}

func NewDunningService(ctx context.Context) (*DunningService, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	store := store.New(db)
	payments := payments.New(store, nil, nil) // TODO: Add gateway implementations
	dunning := dunning.New(store, payments)
	
	return &DunningService{
		db:       db,
		store:    store,
		payments: payments,
		dunning:  dunning,
	}, nil
}

func (s *DunningService) processDunning(ctx context.Context) error {
	log.Println("Processing dunning cycle...")
	
	config := s.getDunningConfig()
	
	start := time.Now()
	err := s.dunning.ProcessFailedPayments(ctx, config)
	duration := time.Since(start)
	
	if err != nil {
		log.Printf("Failed to process dunning: %v", err)
		return err
	}
	
	log.Printf("Dunning cycle completed in %v", duration)
	return nil
}

func (s *DunningService) getDunningConfig() dunning.DunningConfig {
	config := s.dunning.GetDefaultConfig()
	
	if maxRetries := getEnvInt("DUNNING_MAX_RETRIES", 0); maxRetries > 0 {
		config.MaxRetries = maxRetries
	}
	
	if suspendAfterHours := getEnvInt("DUNNING_SUSPEND_AFTER_HOURS", 0); suspendAfterHours > 0 {
		config.SuspendAfter = time.Duration(suspendAfterHours) * time.Hour
	}
	
	if cancelAfterHours := getEnvInt("DUNNING_CANCEL_AFTER_HOURS", 0); cancelAfterHours > 0 {
		config.CancelAfter = time.Duration(cancelAfterHours) * time.Hour
	}
	
	return config
}

func (s *DunningService) Close() {
	if s.db != nil {
		s.db.Close()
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