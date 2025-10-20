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
)

type Scheduler struct {
	db    *pgxpool.Pool
	store *store.Store
}

func main() {
	ctx := context.Background()
	
	scheduler, err := NewScheduler(ctx)
	if err != nil {
		log.Fatalf("Failed to create scheduler: %v", err)
	}
	defer scheduler.Close()
	
	log.Println("ComplianceHub Scheduler starting...")
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	
	// Multiple tickers for different scheduled tasks
	evidenceCleanupTicker := time.NewTicker(24 * time.Hour) // Daily evidence cleanup
	violationSLATicker := time.NewTicker(1 * time.Hour)     // Hourly SLA checks
	
	defer evidenceCleanupTicker.Stop()
	defer violationSLATicker.Stop()
	
	for {
		select {
		case <-evidenceCleanupTicker.C:
			if err := scheduler.cleanupExpiredEvidence(ctx); err != nil {
				log.Printf("Error cleaning up expired evidence: %v", err)
			}
		case <-violationSLATicker.C:
			if err := scheduler.checkViolationSLAs(ctx); err != nil {
				log.Printf("Error checking violation SLAs: %v", err)
			}
		case <-quit:
			log.Println("Shutting down scheduler...")
			return
		}
	}
}

func NewScheduler(ctx context.Context) (*Scheduler, error) {
	dbURL := os.Getenv("PG_DSN")
	if dbURL == "" {
		log.Fatal("PG_DSN environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	store := store.New(db)
	
	return &Scheduler{
		db:    db,
		store: store,
	}, nil
}

func (s *Scheduler) cleanupExpiredEvidence(ctx context.Context) error {
	log.Println("Cleaning up expired evidence...")
	
	// Get all expired evidence
	expiredEvidence, err := s.store.GetExpiredEvidence(ctx)
	if err != nil {
		return err
	}
	
	cleanedCount := 0
	for _, evidence := range expiredEvidence {
		log.Printf("Marking evidence %s as expired (tenant: %s, type: %s)",
			evidence.ID, evidence.TenantID, evidence.Type)
		
		// In a real implementation, we would also delete from object storage
		// For now, just mark as expired in database
		if err := s.store.MarkEvidenceExpired(ctx, evidence.ID); err != nil {
			log.Printf("Failed to mark evidence %s as expired: %v", evidence.ID, err)
			continue
		}
		
		cleanedCount++
	}
	
	if cleanedCount > 0 {
		log.Printf("Cleaned up %d expired evidence records", cleanedCount)
	}
	
	return nil
}

func (s *Scheduler) checkViolationSLAs(ctx context.Context) error {
	log.Println("Checking violation SLAs...")
	
	// Get all open violations
	openViolations, err := s.store.GetViolations(ctx, "", "open")
	if err != nil {
		return err
	}
	
	now := time.Now()
	slaBreaches := 0
	
	for _, violation := range openViolations {
		// SLA policy: High severity violations must be resolved within 24 hours
		// Medium severity within 7 days, Low severity within 30 days
		var slaHours int
		switch violation.Severity {
		case "high":
			slaHours = 24
		case "medium":
			slaHours = 24 * 7
		case "low":
			slaHours = 24 * 30
		default:
			slaHours = 24 * 7 // Default to medium
		}
		
		slaDue := violation.CreatedAt.Add(time.Duration(slaHours) * time.Hour)
		
		if now.After(slaDue) {
			log.Printf("SLA breach detected for violation %s (tenant: %s, severity: %s, age: %v)",
				violation.ID, violation.TenantID, violation.Severity, now.Sub(violation.CreatedAt))
			
			// Update violation to mark SLA breach
			if err := s.store.MarkViolationSLABreach(ctx, violation.ID); err != nil {
				log.Printf("Failed to mark SLA breach for violation %s: %v", violation.ID, err)
				continue
			}
			
			slaBreaches++
		}
	}
	
	if slaBreaches > 0 {
		log.Printf("Detected %d SLA breaches", slaBreaches)
	}
	
	return nil
}

func (s *Scheduler) runMaintenanceTasks(ctx context.Context) error {
	log.Println("Running maintenance tasks...")
	
	// Cleanup old audit packs (keep only last 12 months)
	cutoffDate := time.Now().AddDate(-1, 0, 0)
	if err := s.store.CleanupOldAuditPacks(ctx, cutoffDate); err != nil {
		log.Printf("Failed to cleanup old audit packs: %v", err)
	}
	
	// Cleanup old control results (keep only last 3 months for automated controls)
	cutoffDate = time.Now().AddDate(0, -3, 0)
	if err := s.store.CleanupOldControlResults(ctx, cutoffDate); err != nil {
		log.Printf("Failed to cleanup old control results: %v", err)
	}
	
	// Update compliance coverage statistics
	if err := s.store.RefreshComplianceCoverage(ctx); err != nil {
		log.Printf("Failed to refresh compliance coverage: %v", err)
	}
	
	log.Println("Maintenance tasks completed")
	return nil
}

func (s *Scheduler) Close() {
	if s.db != nil {
		s.db.Close()
	}
}