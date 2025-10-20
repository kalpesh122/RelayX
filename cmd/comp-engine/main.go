package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	
	"github.com/RelayX/Backend/pkg/comp/store"
	"github.com/RelayX/Backend/pkg/comp/controls"
	"github.com/RelayX/Backend/pkg/comp/policy"
)

type ControlEngine struct {
	db       *pgxpool.Pool
	store    *store.Store
	controls *controls.Runner
	policy   *policy.Engine
}

func main() {
	ctx := context.Background()
	
	engine, err := NewControlEngine(ctx)
	if err != nil {
		log.Fatalf("Failed to create control engine: %v", err)
	}
	defer engine.Close()
	
	log.Println("ComplianceHub Control Engine starting...")
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	
	for {
		select {
		case <-ticker.C:
			if err := engine.runScheduledControls(ctx); err != nil {
				log.Printf("Error running scheduled controls: %v", err)
			}
		case <-quit:
			log.Println("Shutting down control engine...")
			return
		}
	}
}

func NewControlEngine(ctx context.Context) (*ControlEngine, error) {
	dbURL := os.Getenv("PG_DSN")
	if dbURL == "" {
		log.Fatal("PG_DSN environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	store := store.New(db)
	controlRunner := controls.New(store)
	policyEngine := policy.New(store)
	
	return &ControlEngine{
		db:       db,
		store:    store,
		controls: controlRunner,
		policy:   policyEngine,
	}, nil
}

func (e *ControlEngine) runScheduledControls(ctx context.Context) error {
	log.Println("Running scheduled control checks...")
	
	automatedControls := []string{
		"edgebridge_mtls_enabled",
		"egress_ip_allowlist",
		"dlp_mask_card",
		"residency_pinned",
		"secrets_rotation_90d",
		"backup_encrypted",
		"log_retention_365d",
	}
	
	tenants := []string{"default", "demo-tenant"}
	
	for _, tenantID := range tenants {
		for _, controlKey := range automatedControls {
			result, err := e.controls.RunControl(ctx, tenantID, controlKey)
			if err != nil {
				log.Printf("Failed to run control %s for tenant %s: %v", controlKey, tenantID, err)
				continue
			}
			
			log.Printf("Control %s for tenant %s: %s (%s)", 
				controlKey, tenantID, result.Status, result.Message)
		}
	}
	
	return nil
}

func (e *ControlEngine) Close() {
	if e.db != nil {
		e.db.Close()
	}
}