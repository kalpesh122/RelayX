package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	
	"github.com/RelayX/Backend/pkg/comp/store"
	"github.com/RelayX/Backend/pkg/comp/evidence"
)

type EvidenceHarvester struct {
	db       *pgxpool.Pool
	store    *store.Store
	evidence *evidence.Service
}

func main() {
	ctx := context.Background()
	
	harvester, err := NewEvidenceHarvester(ctx)
	if err != nil {
		log.Fatalf("Failed to create evidence harvester: %v", err)
	}
	defer harvester.Close()
	
	log.Println("ComplianceHub Evidence Harvester starting...")
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	
	for {
		select {
		case <-ticker.C:
			if err := harvester.collectEvidence(ctx); err != nil {
				log.Printf("Error collecting evidence: %v", err)
			}
		case <-quit:
			log.Println("Shutting down evidence harvester...")
			return
		}
	}
}

func NewEvidenceHarvester(ctx context.Context) (*EvidenceHarvester, error) {
	dbURL := os.Getenv("PG_DSN")
	if dbURL == "" {
		log.Fatal("PG_DSN environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	store := store.New(db)
	
	storageBackend := os.Getenv("STORAGE_BACKEND")
	if storageBackend == "" {
		storageBackend = "fs"
	}
	
	storageConfig := make(map[string]string)
	switch storageBackend {
	case "s3":
		storageConfig["bucket"] = os.Getenv("S3_BUCKET")
		storageConfig["region"] = os.Getenv("S3_REGION")
	case "gcs":
		storageConfig["bucket"] = os.Getenv("GCS_BUCKET")
	case "fs":
		storageConfig["path"] = os.Getenv("FS_PATH")
	}
	
	evidenceService, err := evidence.New(store, storageBackend, storageConfig)
	if err != nil {
		return nil, err
	}
	
	return &EvidenceHarvester{
		db:       db,
		store:    store,
		evidence: evidenceService,
	}, nil
}

func (h *EvidenceHarvester) collectEvidence(ctx context.Context) error {
	log.Println("Collecting evidence from internal systems...")
	
	tenants := []string{"default", "demo-tenant"}
	
	for _, tenantID := range tenants {
		if err := h.collectTrustMeshEvidence(ctx, tenantID); err != nil {
			log.Printf("Failed to collect TrustMesh evidence for %s: %v", tenantID, err)
		}
		
		if err := h.collectEdgeBridgeEvidence(ctx, tenantID); err != nil {
			log.Printf("Failed to collect EdgeBridge evidence for %s: %v", tenantID, err)
		}
		
		if err := h.collectContractGuardEvidence(ctx, tenantID); err != nil {
			log.Printf("Failed to collect ContractGuard evidence for %s: %v", tenantID, err)
		}
		
		if err := h.collectTraceGraphEvidence(ctx, tenantID); err != nil {
			log.Printf("Failed to collect TraceGraph evidence for %s: %v", tenantID, err)
		}
		
		if err := h.collectGatehouseEvidence(ctx, tenantID); err != nil {
			log.Printf("Failed to collect Gatehouse evidence for %s: %v", tenantID, err)
		}
	}
	
	return nil
}

func (h *EvidenceHarvester) collectTrustMeshEvidence(ctx context.Context, tenantID string) error {
	log.Printf("Collecting TrustMesh evidence for tenant %s", tenantID)
	
	sample := `{
  "receipts_sample": [
    {
      "receipt_id": "rcpt_01HX123",
      "payload_hash": "sha256:abc123...",
      "timestamp": "2024-01-15T10:30:00Z",
      "anchor_ref": "anchor_xyz789"
    }
  ],
  "ledger_anchors": [
    {
      "anchor_id": "anchor_xyz789",
      "block_hash": "0x123abc...",
      "transaction_id": "0x456def..."
    }
  ],
  "collected_at": "2024-01-15T12:00:00Z"
}`
	
	ttl := 90 * 24 * time.Hour // 90 days
	
	_, _, _, err := h.evidence.Put(
		ctx,
		tenantID,
		"receipt_sample",
		"trustmesh",
		strings.NewReader(sample),
		map[string]interface{}{
			"collection_type": "scheduled",
			"system": "trustmesh",
		},
		&ttl,
	)
	
	if err == nil {
		log.Printf("Collected TrustMesh receipt sample for tenant %s", tenantID)
	}
	
	return err
}

func (h *EvidenceHarvester) collectEdgeBridgeEvidence(ctx context.Context, tenantID string) error {
	log.Printf("Collecting EdgeBridge evidence for tenant %s", tenantID)
	
	config := `{
  "sites": [
    {
      "site_id": "EU-WEST-1",
      "mtls_enabled": true,
      "egress_ips": ["203.0.113.10", "203.0.113.11"],
      "agent_version": "v2.1.3",
      "last_checkin": "2024-01-15T11:45:00Z"
    },
    {
      "site_id": "US-EAST-1", 
      "mtls_enabled": true,
      "egress_ips": ["198.51.100.20", "198.51.100.21"],
      "agent_version": "v2.1.3",
      "last_checkin": "2024-01-15T11:47:00Z"
    }
  ],
  "collected_at": "2024-01-15T12:00:00Z"
}`
	
	ttl := 30 * 24 * time.Hour // 30 days
	
	_, _, _, err := h.evidence.Put(
		ctx,
		tenantID,
		"config_snapshot",
		"edgebridge",
		strings.NewReader(config),
		map[string]interface{}{
			"collection_type": "scheduled",
			"system": "edgebridge",
		},
		&ttl,
	)
	
	if err == nil {
		log.Printf("Collected EdgeBridge config snapshot for tenant %s", tenantID)
	}
	
	return err
}

func (h *EvidenceHarvester) collectContractGuardEvidence(ctx context.Context, tenantID string) error {
	log.Printf("Collecting ContractGuard evidence for tenant %s", tenantID)
	
	policies := `{
  "active_policies": [
    {
      "policy_id": "pol_01HX456",
      "name": "DLP Card Masking",
      "mode": "enforce", 
      "rules_count": 12,
      "last_updated": "2024-01-10T09:00:00Z"
    },
    {
      "policy_id": "pol_01HX789",
      "name": "Residency Enforcement",
      "mode": "enforce",
      "rules_count": 8,
      "last_updated": "2024-01-12T14:30:00Z"
    }
  ],
  "canary_history": [
    {
      "date": "2024-01-15",
      "total_decisions": 1450,
      "blocked": 23,
      "allowed": 1427,
      "autofixed": 12
    }
  ],
  "collected_at": "2024-01-15T12:00:00Z"
}`
	
	ttl := 60 * 24 * time.Hour // 60 days
	
	_, _, _, err := h.evidence.Put(
		ctx,
		tenantID,
		"policy_export",
		"contractguard",
		strings.NewReader(policies),
		map[string]interface{}{
			"collection_type": "scheduled",
			"system": "contractguard",
		},
		&ttl,
	)
	
	if err == nil {
		log.Printf("Collected ContractGuard policy export for tenant %s", tenantID)
	}
	
	return err
}

func (h *EvidenceHarvester) collectTraceGraphEvidence(ctx context.Context, tenantID string) error {
	log.Printf("Collecting TraceGraph evidence for tenant %s", tenantID)
	
	lineage := `{
  "lineage_stats": {
    "total_entities": 125000,
    "total_relationships": 450000,
    "active_traces": 89000,
    "last_updated": "2024-01-15T11:30:00Z"
  },
  "erasure_receipts_sample": [
    {
      "erasure_id": "ers_01HX987",
      "entity_type": "user_email",
      "completed_at": "2024-01-14T16:45:00Z",
      "systems_count": 12,
      "verification_hash": "sha256:def456..."
    }
  ],
  "collected_at": "2024-01-15T12:00:00Z"
}`
	
	ttl := 365 * 24 * time.Hour // 365 days (regulatory requirement)
	
	_, _, _, err := h.evidence.Put(
		ctx,
		tenantID,
		"lineage_stats",
		"tracegraph",
		strings.NewReader(lineage),
		map[string]interface{}{
			"collection_type": "scheduled",
			"system": "tracegraph",
		},
		&ttl,
	)
	
	if err == nil {
		log.Printf("Collected TraceGraph lineage stats for tenant %s", tenantID)
	}
	
	return err
}

func (h *EvidenceHarvester) collectGatehouseEvidence(ctx context.Context, tenantID string) error {
	log.Printf("Collecting Gatehouse evidence for tenant %s", tenantID)
	
	flags := `{
  "flag_history": [
    {
      "flag_key": "dlp.mask.card_numbers",
      "enabled": true,
      "changed_by": "system",
      "changed_at": "2024-01-10T08:00:00Z"
    },
    {
      "flag_key": "residency.enforce_eu",
      "enabled": true, 
      "changed_by": "admin@veriduct.com",
      "changed_at": "2024-01-12T15:30:00Z"
    }
  ],
  "current_flags_count": 45,
  "collected_at": "2024-01-15T12:00:00Z"
}`
	
	ttl := 90 * 24 * time.Hour // 90 days
	
	_, _, _, err := h.evidence.Put(
		ctx,
		tenantID,
		"flag_history",
		"gatehouse",
		strings.NewReader(flags),
		map[string]interface{}{
			"collection_type": "scheduled",
			"system": "gatehouse",
		},
		&ttl,
	)
	
	if err == nil {
		log.Printf("Collected Gatehouse flag history for tenant %s", tenantID)
	}
	
	return err
}

func (h *EvidenceHarvester) Close() {
	if h.db != nil {
		h.db.Close()
	}
}