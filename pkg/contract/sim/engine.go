package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"time"

	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/relayx/backend/pkg/contract/store"
	"github.com/relayx/backend/pkg/contract/types"
	"github.com/relayx/backend/pkg/contract/validate"
)

var (
	tracer = otel.Tracer("contract/sim")
	meter  = otel.Meter("contract/sim")
)

// Engine handles schema validation simulations
type Engine struct {
	store     *store.Store
	validator *validate.Validator
	
	// Metrics
	simulationsStarted   metric.Int64Counter
	simulationsCompleted metric.Int64Counter
	simulationsFailed    metric.Int64Counter
	simulationDuration   metric.Int64Histogram
	payloadsProcessed    metric.Int64Counter
}

// SimulationResult represents the result of running a simulation
type SimulationResult struct {
	JobID         string
	SchemaID      string
	Version       int
	TotalSample   int
	BreakPct      float64
	Counts        map[string]int
	Violations    []types.ViolationSummary
	Duration      time.Duration
	CompletedAt   time.Time
}

// PayloadSample represents a historical payload for simulation
type PayloadSample struct {
	ID        string
	Payload   json.RawMessage
	Timestamp time.Time
	TenantID  string
}

// New creates a new simulation engine
func New(store *store.Store, validator *validate.Validator) (*Engine, error) {
	simulationsStarted, err := meter.Int64Counter(
		"contract_simulations_started_total",
		metric.WithDescription("Total number of simulations started"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create simulations started counter")
	}

	simulationsCompleted, err := meter.Int64Counter(
		"contract_simulations_completed_total",
		metric.WithDescription("Total number of simulations completed"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create simulations completed counter")
	}

	simulationsFailed, err := meter.Int64Counter(
		"contract_simulations_failed_total",
		metric.WithDescription("Total number of simulations failed"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create simulations failed counter")
	}

	simulationDuration, err := meter.Int64Histogram(
		"contract_simulation_duration_ms",
		metric.WithDescription("Simulation duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create simulation duration histogram")
	}

	payloadsProcessed, err := meter.Int64Counter(
		"contract_simulation_payloads_processed_total",
		metric.WithDescription("Total number of payloads processed in simulations"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create payloads processed counter")
	}

	return &Engine{
		store:                store,
		validator:            validator,
		simulationsStarted:   simulationsStarted,
		simulationsCompleted: simulationsCompleted,
		simulationsFailed:    simulationsFailed,
		simulationDuration:   simulationDuration,
		payloadsProcessed:    payloadsProcessed,
	}, nil
}

// StartSimulation begins a new schema validation simulation
func (e *Engine) StartSimulation(ctx context.Context, tenantID, schemaID string, version int, since, until *time.Time, sampleRate float64) (*types.SimJob, error) {
	ctx, span := tracer.Start(ctx, "start_simulation")
	defer span.End()

	span.SetAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("schema_id", schemaID),
		attribute.Int("version", version),
		attribute.Float64("sample_rate", sampleRate),
	)

	if sampleRate <= 0 || sampleRate > 1.0 {
		sampleRate = 1.0 // Default to 100% sampling
	}

	// Create simulation job
	job, err := e.store.CreateSimJob(ctx, tenantID, schemaID, version, since, until, sampleRate)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create simulation job")
	}

	e.simulationsStarted.Add(ctx, 1)

	span.SetAttributes(attribute.String("job_id", job.ID))

	// Start simulation in background
	go func() {
		ctx := context.Background() // Create new context for background work
		if err := e.runSimulation(ctx, job); err != nil {
			fmt.Printf("Simulation %s failed: %v\n", job.ID, err)
		}
	}()

	return job, nil
}

// runSimulation executes the simulation job
func (e *Engine) runSimulation(ctx context.Context, job *types.SimJob) error {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "run_simulation")
	defer span.End()

	span.SetAttributes(
		attribute.String("job_id", job.ID),
		attribute.String("schema_id", job.SchemaID),
		attribute.Int("version", job.Version),
	)

	// Collect historical payloads
	samples, err := e.collectHistoricalPayloads(ctx, job)
	if err != nil {
		e.updateJobFailed(ctx, job, err)
		return errors.Wrap(err, "failed to collect historical payloads")
	}

	if len(samples) == 0 {
		report := &types.SimReport{
			BreakPct:      0.0,
			Sample:        0,
			Counts:        map[string]int{"no_data": 1},
			TopViolations: []types.ViolationSummary{},
		}
		
		if err := e.store.UpdateSimJob(ctx, job.ID, types.SimCompleted, report); err != nil {
			return errors.Wrap(err, "failed to update job with no data")
		}
		return nil
	}

	// Apply sampling rate
	sampledPayloads := e.applySampling(samples, job.SampleRate)

	span.SetAttributes(
		attribute.Int("total_payloads", len(samples)),
		attribute.Int("sampled_payloads", len(sampledPayloads)),
	)

	// Run validation simulation
	result, err := e.simulateValidation(ctx, job, sampledPayloads)
	if err != nil {
		e.updateJobFailed(ctx, job, err)
		return errors.Wrap(err, "simulation validation failed")
	}

	// Generate report
	report := e.generateReport(result)

	// Update job with results
	if err := e.store.UpdateSimJob(ctx, job.ID, types.SimCompleted, report); err != nil {
		return errors.Wrap(err, "failed to update job with results")
	}

	// Record metrics
	duration := time.Since(start)
	e.simulationDuration.Record(ctx, duration.Milliseconds())
	e.simulationsCompleted.Add(ctx, 1)
	e.payloadsProcessed.Add(ctx, int64(len(sampledPayloads)))

	span.SetAttributes(
		attribute.Int64("duration_ms", duration.Milliseconds()),
		attribute.Float64("break_pct", report.BreakPct),
		attribute.Int("violations", len(report.TopViolations)),
	)

	return nil
}

// collectHistoricalPayloads gathers payloads for simulation
func (e *Engine) collectHistoricalPayloads(ctx context.Context, job *types.SimJob) ([]PayloadSample, error) {
	ctx, span := tracer.Start(ctx, "collect_historical_payloads")
	defer span.End()

	// This is a simplified implementation
	// In production, this would query the delivery history from the main RelayX database
	// For now, we'll simulate some sample payloads
	
	samples := e.generateSamplePayloads(job.TenantID, 100) // Generate 100 sample payloads
	
	span.SetAttributes(attribute.Int("sample_count", len(samples)))
	
	return samples, nil
}

// generateSamplePayloads creates sample payloads for simulation
func (e *Engine) generateSamplePayloads(tenantID string, count int) []PayloadSample {
	samples := make([]PayloadSample, count)
	
	for i := 0; i < count; i++ {
		// Generate diverse sample payloads
		var payload json.RawMessage
		
		switch i % 4 {
		case 0:
			// Valid payload
			payload = json.RawMessage(`{"user_id": "user123", "event": "order_created", "amount": 99.99, "currency": "USD"}`)
		case 1:
			// Missing required field
			payload = json.RawMessage(`{"event": "order_created", "amount": 99.99, "currency": "USD"}`)
		case 2:
			// Wrong data type
			payload = json.RawMessage(`{"user_id": "user123", "event": "order_created", "amount": "ninety-nine", "currency": "USD"}`)
		case 3:
			// Additional field
			payload = json.RawMessage(`{"user_id": "user123", "event": "order_created", "amount": 99.99, "currency": "USD", "extra_field": "unexpected"}`)
		}
		
		samples[i] = PayloadSample{
			ID:        fmt.Sprintf("payload_%d", i),
			Payload:   payload,
			Timestamp: time.Now().Add(-time.Duration(rand.Intn(3600)) * time.Second),
			TenantID:  tenantID,
		}
	}
	
	return samples
}

// applySampling applies the sampling rate to payloads
func (e *Engine) applySampling(samples []PayloadSample, sampleRate float64) []PayloadSample {
	if sampleRate >= 1.0 {
		return samples
	}
	
	targetCount := int(float64(len(samples)) * sampleRate)
	if targetCount == 0 {
		targetCount = 1 // Always sample at least one
	}
	
	// Randomly sample payloads
	rand.Shuffle(len(samples), func(i, j int) {
		samples[i], samples[j] = samples[j], samples[i]
	})
	
	if targetCount > len(samples) {
		targetCount = len(samples)
	}
	
	return samples[:targetCount]
}

// simulateValidation runs validation against all sampled payloads
func (e *Engine) simulateValidation(ctx context.Context, job *types.SimJob, samples []PayloadSample) (*SimulationResult, error) {
	ctx, span := tracer.Start(ctx, "simulate_validation")
	defer span.End()

	result := &SimulationResult{
		JobID:       job.ID,
		SchemaID:    job.SchemaID,
		Version:     job.Version,
		TotalSample: len(samples),
		Counts:      make(map[string]int),
		Violations:  make([]types.ViolationSummary, 0),
	}

	violationCounts := make(map[string]int)
	
	// Create temporary subscription for validation
	tempSubscriptionID := fmt.Sprintf("sim_%s", job.ID)
	
	// This would need proper setup - simplified for demonstration
	for _, sample := range samples {
		// Validate payload (this is simplified - would need proper schema setup)
		decision, err := e.validatePayloadForSim(ctx, tempSubscriptionID, sample.Payload, job.SchemaID, job.Version)
		if err != nil {
			result.Counts["error"]++
			continue
		}
		
		// Count results
		result.Counts[decision.Action]++
		
		// Collect violation patterns
		if decision.Action == types.ActionBlock {
			violationKey := fmt.Sprintf("blocked_%s", decision.Reason)
			violationCounts[violationKey]++
		}
	}
	
	// Calculate break percentage
	blocked := result.Counts[types.ActionBlock]
	result.BreakPct = float64(blocked) / float64(result.TotalSample) * 100.0
	
	// Convert violation counts to sorted summary
	result.Violations = e.topViolations(violationCounts, 10)
	
	span.SetAttributes(
		attribute.Int("total_sample", result.TotalSample),
		attribute.Float64("break_pct", result.BreakPct),
		attribute.Int("unique_violations", len(violationCounts)),
	)
	
	return result, nil
}

// validatePayloadForSim validates a payload for simulation purposes
func (e *Engine) validatePayloadForSim(ctx context.Context, subscriptionID string, payload json.RawMessage, schemaID string, version int) (*types.ValidationDecision, error) {
	// This is a simplified implementation
	// In production, this would set up proper validation context
	
	// For simulation, we'll do basic JSON validation
	var data interface{}
	if err := json.Unmarshal(payload, &data); err != nil {
		return &types.ValidationDecision{
			Action: types.ActionBlock,
			Reason: "Invalid JSON",
		}, nil
	}
	
	// Simple heuristic validation based on payload characteristics
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return &types.ValidationDecision{
			Action: types.ActionBlock,
			Reason: "Payload is not an object",
		}, nil
	}
	
	// Check for common required fields
	if _, hasUserID := dataMap["user_id"]; !hasUserID {
		return &types.ValidationDecision{
			Action: types.ActionBlock,
			Reason: "Missing required field: user_id",
		}, nil
	}
	
	if _, hasEvent := dataMap["event"]; !hasEvent {
		return &types.ValidationDecision{
			Action: types.ActionBlock,
			Reason: "Missing required field: event",
		}, nil
	}
	
	// Check for type issues
	if amount, hasAmount := dataMap["amount"]; hasAmount {
		switch amount.(type) {
		case int, int64, float64:
			// OK
		default:
			return &types.ValidationDecision{
				Action: types.ActionBlock,
				Reason: "Invalid type for amount field",
			}, nil
		}
	}
	
	return &types.ValidationDecision{
		Action: types.ActionOK,
		Reason: "Validation passed",
	}, nil
}

// generateReport creates the final simulation report
func (e *Engine) generateReport(result *SimulationResult) *types.SimReport {
	return &types.SimReport{
		BreakPct:      result.BreakPct,
		Sample:        result.TotalSample,
		Counts:        result.Counts,
		TopViolations: result.Violations,
	}
}

// topViolations returns the most common violations sorted by frequency
func (e *Engine) topViolations(violations map[string]int, limit int) []types.ViolationSummary {
	type violation struct {
		path  string
		count int
	}
	
	var sorted []violation
	for path, count := range violations {
		sorted = append(sorted, violation{path: path, count: count})
	}
	
	// Sort by count descending
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].count > sorted[j].count
	})
	
	// Convert to ViolationSummary and limit results
	result := make([]types.ViolationSummary, 0, limit)
	for i, v := range sorted {
		if i >= limit {
			break
		}
		
		result = append(result, types.ViolationSummary{
			Path:   v.path,
			Reason: v.path, // Simplified - would parse actual reason
			Count:  v.count,
		})
	}
	
	return result
}

// updateJobFailed updates a simulation job as failed
func (e *Engine) updateJobFailed(ctx context.Context, job *types.SimJob, err error) {
	e.simulationsFailed.Add(ctx, 1)
	
	// Try to update job status - if this fails, we just log it
	if updateErr := e.store.UpdateSimJob(ctx, job.ID, types.SimFailed, nil); updateErr != nil {
		fmt.Printf("Failed to update job %s as failed: %v\n", job.ID, updateErr)
	}
}

// GetSimulationStatus returns the current status of a simulation
func (e *Engine) GetSimulationStatus(ctx context.Context, jobID string) (*types.SimJob, error) {
	ctx, span := tracer.Start(ctx, "get_simulation_status")
	defer span.End()

	span.SetAttributes(attribute.String("job_id", jobID))

	job, err := e.store.GetSimJob(ctx, jobID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get simulation job")
	}

	return job, nil
}

// ListSimulations returns simulations for a tenant
func (e *Engine) ListSimulations(ctx context.Context, tenantID string) ([]*types.SimJob, error) {
	ctx, span := tracer.Start(ctx, "list_simulations")
	defer span.End()

	span.SetAttributes(attribute.String("tenant_id", tenantID))

	// This would need to be implemented in the store
	// For now, return empty list
	return []*types.SimJob{}, nil
}