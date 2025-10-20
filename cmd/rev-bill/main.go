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
	"github.com/google/uuid"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/price"
	"github.com/RelayX/Backend/pkg/rev/invoice"
	"github.com/RelayX/Backend/pkg/rev/types"
)

type BillingService struct {
	db       *pgxpool.Pool
	store    *store.Store
	pricing  *price.Engine
	invoice  *invoice.Service
}

func main() {
	ctx := context.Background()
	
	service, err := NewBillingService(ctx)
	if err != nil {
		log.Fatalf("Failed to create billing service: %v", err)
	}
	defer service.Close()
	
	log.Println("RevenueGrid Billing Service starting...")
	
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	
	for {
		select {
		case <-ticker.C:
			if err := service.processBilling(ctx); err != nil {
				log.Printf("Error processing billing: %v", err)
			}
		case <-quit:
			log.Println("Shutting down billing service...")
			return
		}
	}
}

func NewBillingService(ctx context.Context) (*BillingService, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL environment variable required")
	}
	
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	
	store := store.New(db)
	pricing := price.New(store)
	invoicing := invoice.New(store, pricing)
	
	return &BillingService{
		db:      db,
		store:   store,
		pricing: pricing,
		invoice: invoicing,
	}, nil
}

func (s *BillingService) processBilling(ctx context.Context) error {
	log.Println("Processing billing cycle...")
	
	subscriptions, err := s.getSubscriptionsForBilling(ctx)
	if err != nil {
		return err
	}
	
	log.Printf("Found %d subscriptions for billing", len(subscriptions))
	
	for _, sub := range subscriptions {
		if err := s.processSubscription(ctx, sub); err != nil {
			log.Printf("Failed to process subscription %s: %v", sub.ID, err)
			continue
		}
	}
	
	log.Println("Billing cycle completed")
	return nil
}

func (s *BillingService) processSubscription(ctx context.Context, sub types.Subscription) error {
	log.Printf("Processing subscription %s for customer %s", sub.ID, sub.CustomerID)
	
	invoice, err := s.invoice.GenerateInvoice(ctx, sub.CustomerID)
	if err != nil {
		return err
	}
	
	if invoice.Total > 0 {
		if err := s.invoice.FinalizeInvoice(ctx, invoice.ID); err != nil {
			return err
		}
		log.Printf("Generated invoice %s for amount $%.2f", invoice.InvoiceNumber, invoice.Total)
	}
	
	if err := s.updateSubscriptionBillingPeriod(ctx, sub.ID); err != nil {
		return err
	}
	
	return nil
}

func (s *BillingService) getSubscriptionsForBilling(ctx context.Context) ([]types.Subscription, error) {
	query := `
		SELECT id, customer_id, plan_id, status, trial_start, trial_end, current_period_start, current_period_end, cancel_at_period_end, cancelled_at, stripe_subscription_id, razorpay_subscription_id, created_at, updated_at
		FROM subscriptions
		WHERE status IN ('active', 'trialing') 
		AND current_period_end <= now() + interval '1 day'
		ORDER BY current_period_end ASC`
	
	rows, err := s.store.DB().Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var subscriptions []types.Subscription
	for rows.Next() {
		var sub types.Subscription
		err := rows.Scan(
			&sub.ID, &sub.CustomerID, &sub.PlanID, &sub.Status,
			&sub.TrialStart, &sub.TrialEnd, &sub.CurrentPeriodStart, &sub.CurrentPeriodEnd,
			&sub.CancelAtPeriodEnd, &sub.CancelledAt, &sub.StripeSubscriptionID,
			&sub.RazorpaySubscriptionID, &sub.CreatedAt, &sub.UpdatedAt)
		if err != nil {
			return nil, err
		}
		subscriptions = append(subscriptions, sub)
	}
	
	return subscriptions, rows.Err()
}

func (s *BillingService) updateSubscriptionBillingPeriod(ctx context.Context, subscriptionID uuid.UUID) error {
	query := `
		UPDATE subscriptions 
		SET current_period_start = current_period_end,
		    current_period_end = current_period_end + interval '1 month',
		    updated_at = now()
		WHERE id = $1`
	
	_, err := s.store.DB().Exec(ctx, query, subscriptionID)
	return err
}

func (s *BillingService) Close() {
	if s.db != nil {
		s.db.Close()
	}
}