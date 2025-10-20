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
	"github.com/RelayX/Backend/pkg/comp/pack"
	"github.com/RelayX/Backend/pkg/comp/anchor"
)

type AuditPackBuilder struct {
	db     *pgxpool.Pool
	store  *store.Store
	pack   *pack.Builder
	anchor *anchor.Client
}

func main() {
	ctx := context.Background()
	
	builder, err := NewAuditPackBuilder(ctx)
	if err != nil {
		log.Fatalf("Failed to create audit pack builder: %v", err)
	}
	defer builder.Close()
	
	log.Println("ComplianceHub Audit Pack Builder starting...")
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	
	ticker := time.NewTicker(24 * time.Hour) // Daily pack generation
	defer ticker.Stop()
	
	for {
		select {
		case <-ticker.C:
			if err := builder.generateScheduledPacks(ctx); err != nil {
				log.Printf("Error generating scheduled packs: %v", err)
			}
		case <-quit:
			log.Println("Shutting down audit pack builder...")
			return
		}
	}
}

func NewAuditPackBuilder(ctx context.Context) (*AuditPackBuilder, error) {
	dbURL := os.Getenv("PG_DSN")
	if dbURL == "" {
		log.Fatal("PG_DSN environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	store := store.New(db)
	
	var anchorClient *anchor.Client
	if trustmeshURL := os.Getenv("TRUSTMESH_URL"); trustmeshURL != "" {
		anchorClient = anchor.New(trustmeshURL, os.Getenv("TRUSTMESH_API_KEY"))
	}
	
	packSigner := os.Getenv("PACK_SIGNER")
	if packSigner == "" {
		packSigner = "veriduct-compliance-v1"
	}
	
	packBuilder := pack.New(store, anchorClient, packSigner)
	
	return &AuditPackBuilder{
		db:     db,
		store:  store,
		pack:   packBuilder,
		anchor: anchorClient,
	}, nil
}

func (b *AuditPackBuilder) generateScheduledPacks(ctx context.Context) error {
	log.Println("Generating scheduled audit packs...")
	
	frameworks := []string{"soc2", "iso27001", "gdpr"}
	tenants := []string{"default", "demo-tenant"}
	
	now := time.Now()
	quarterStart := time.Date(now.Year(), ((now.Month()-1)/3)*3+1, 1, 0, 0, 0, 0, now.Location())
	quarterEnd := quarterStart.AddDate(0, 3, 0).Add(-time.Nanosecond)
	
	if now.Before(quarterEnd.AddDate(0, 0, -7)) {
		log.Println("Not yet time to generate quarterly packs (waiting for quarter to near completion)")
		return nil
	}
	
	for _, tenantID := range tenants {
		for _, framework := range frameworks {
			log.Printf("Generating %s audit pack for tenant %s (period: %s to %s)",
				framework, tenantID, quarterStart.Format("2006-01-02"), quarterEnd.Format("2006-01-02"))
			
			auditPack, err := b.pack.BuildAuditPack(ctx, tenantID, framework, quarterStart, quarterEnd)
			if err != nil {
				log.Printf("Failed to build %s pack for tenant %s: %v", framework, tenantID, err)
				continue
			}
			
			log.Printf("Generated audit pack %s for tenant %s framework %s", 
				auditPack.ID, tenantID, framework)
			
			if auditPack.Anchored {
				log.Printf("Audit pack %s anchored to TrustMesh: %s", 
					auditPack.ID, *auditPack.AnchorRef)
			}
		}
	}
	
	return nil
}

func (b *AuditPackBuilder) generateOnDemandPack(ctx context.Context, tenantID, framework string) error {
	log.Printf("Generating on-demand audit pack for tenant %s framework %s", tenantID, framework)
	
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	monthEnd := monthStart.AddDate(0, 1, 0).Add(-time.Nanosecond)
	
	auditPack, err := b.pack.BuildAuditPack(ctx, tenantID, framework, monthStart, monthEnd)
	if err != nil {
		return err
	}
	
	log.Printf("Generated on-demand audit pack %s for tenant %s", auditPack.ID, tenantID)
	return nil
}

func (b *AuditPackBuilder) Close() {
	if b.db != nil {
		b.db.Close()
	}
}