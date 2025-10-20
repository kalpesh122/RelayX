package canary

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/relayx/backend/pkg/contract/store"
	"github.com/relayx/backend/pkg/contract/types"
)

var (
	tracer = otel.Tracer("contract/canary")
	meter  = otel.Meter("contract/canary")
)

// Controller manages canary rollouts for schema versions
type Controller struct {
	store *store.Store
	
	// Metrics
	rolloutAdvances   metric.Int64Counter
	rolloutRollbacks  metric.Int64Counter
	rolloutCompletions metric.Int64Counter
	activeCanaries    metric.Int64Gauge
}

// CanaryMetrics represents metrics for a canary step
type CanaryMetrics struct {
	TotalRequests   int64
	SuccessRequests int64
	ErrorRequests   int64
	ErrorRate       float64
	Sample          int64
}

// StepDecision represents the decision for a canary step
type StepDecision struct {
	Action     string    // advance, rollback, pause
	Reason     string
	NextStep   int
	Metrics    CanaryMetrics
	Timestamp  time.Time
}

// New creates a new canary controller
func New(store *store.Store) (*Controller, error) {
	rolloutAdvances, err := meter.Int64Counter(
		"contract_canary_advances_total",
		metric.WithDescription("Total number of canary rollout advances"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create rollout advances counter")
	}

	rolloutRollbacks, err := meter.Int64Counter(
		"contract_canary_rollbacks_total",
		metric.WithDescription("Total number of canary rollout rollbacks"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create rollout rollbacks counter")
	}

	rolloutCompletions, err := meter.Int64Counter(
		"contract_canary_completions_total",
		metric.WithDescription("Total number of canary rollout completions"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create rollout completions counter")
	}

	activeCanaries, err := meter.Int64Gauge(
		"contract_canary_active_count",
		metric.WithDescription("Current number of active canary rollouts"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create active canaries gauge")
	}

	return &Controller{
		store:              store,
		rolloutAdvances:    rolloutAdvances,
		rolloutRollbacks:   rolloutRollbacks,
		rolloutCompletions: rolloutCompletions,
		activeCanaries:     activeCanaries,
	}, nil
}

// StartCanary initiates a new canary rollout
func (c *Controller) StartCanary(ctx context.Context, subscriptionID string, targetVersion int, steps []types.CanaryStep, thresholds *types.CanaryThresholds) (*types.Canary, error) {
	ctx, span := tracer.Start(ctx, "start_canary")
	defer span.End()

	span.SetAttributes(
		attribute.String("subscription_id", subscriptionID),
		attribute.Int("target_version", targetVersion),
		attribute.Int("step_count", len(steps)),
	)

	// Validate steps
	if len(steps) == 0 {
		return nil, errors.New("canary rollout requires at least one step")
	}

	// Ensure steps have valid percentages
	for i, step := range steps {
		if step.Percent <= 0 || step.Percent > 100 {
			return nil, errors.Errorf("invalid percentage in step %d: %d", i, step.Percent)
		}
		if step.DurationS <= 0 {
			return nil, errors.Errorf("invalid duration in step %d: %d", i, step.DurationS)
		}
	}

	// Default thresholds if not provided
	if thresholds == nil {
		thresholds = &types.CanaryThresholds{
			MaxErrorPct: 5.0, // 5% error rate threshold
			MinSample:   10,  // Minimum 10 requests for statistical significance
		}
	}

	// Create canary
	canary, err := c.store.CreateCanary(ctx, subscriptionID, targetVersion, steps, thresholds)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create canary")
	}

	span.SetAttributes(attribute.String("canary_id", canary.ID))

	return canary, nil
}

// EvaluateCanaries checks all running canaries and makes progression decisions
func (c *Controller) EvaluateCanaries(ctx context.Context) error {
	ctx, span := tracer.Start(ctx, "evaluate_canaries")
	defer span.End()

	// Get all running canaries
	canaries, err := c.store.ListRunningCanaries(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to list running canaries")
	}

	span.SetAttributes(attribute.Int("canary_count", len(canaries)))
	c.activeCanaries.Record(ctx, int64(len(canaries)))

	for _, canary := range canaries {
		if err := c.evaluateCanary(ctx, canary); err != nil {
			// Log error but continue with other canaries
			fmt.Printf("Error evaluating canary %s: %v\n", canary.ID, err)
			continue
		}
	}

	return nil
}

// evaluateCanary evaluates a single canary and makes progression decision
func (c *Controller) evaluateCanary(ctx context.Context, canary *types.Canary) error {
	ctx, span := tracer.Start(ctx, "evaluate_canary")
	defer span.End()

	span.SetAttributes(
		attribute.String("canary_id", canary.ID),
		attribute.String("subscription_id", canary.SubscriptionID),
		attribute.Int("step_index", canary.StepIndex),
		attribute.String("status", canary.Status),
	)

	// Parse steps and thresholds
	var steps []types.CanaryStep
	if err := json.Unmarshal(canary.Steps, &steps); err != nil {
		return errors.Wrap(err, "failed to unmarshal canary steps")
	}

	var thresholds types.CanaryThresholds
	if err := json.Unmarshal(canary.Thresholds, &thresholds); err != nil {
		return errors.Wrap(err, "failed to unmarshal canary thresholds")
	}

	// Check if current step has run long enough
	if canary.StepIndex >= len(steps) {
		// Canary is complete
		return c.completeCanary(ctx, canary)
	}

	currentStep := steps[canary.StepIndex]
	stepDuration := time.Duration(currentStep.DurationS) * time.Second
	stepStart := canary.UpdatedAt // Last update was when this step started

	if time.Since(stepStart) < stepDuration {
		// Step hasn't run long enough yet
		return nil
	}

	// Collect metrics for current step
	metrics, err := c.collectStepMetrics(ctx, canary, currentStep)
	if err != nil {
		return errors.Wrap(err, "failed to collect step metrics")
	}

	// Make progression decision
	decision := c.makeStepDecision(canary, currentStep, metrics, thresholds)
	
	span.SetAttributes(
		attribute.String("decision_action", decision.Action),
		attribute.Float64("error_rate", metrics.ErrorRate),
		attribute.Int64("sample_size", metrics.Sample),
	)

	// Execute decision
	return c.executeDecision(ctx, canary, decision)
}

// collectStepMetrics gathers metrics for the current canary step
func (c *Controller) collectStepMetrics(ctx context.Context, canary *types.Canary, step types.CanaryStep) (CanaryMetrics, error) {
	ctx, span := tracer.Start(ctx, "collect_step_metrics")
	defer span.End()

	// Time window for metrics collection (step duration)
	since := canary.UpdatedAt
	
	// Get validation metrics from the store
	contractMetrics, err := c.store.GetMetrics(ctx, canary.SubscriptionID, since)
	if err != nil {
		return CanaryMetrics{}, errors.Wrap(err, "failed to get contract metrics")
	}

	// Aggregate metrics
	var totalRequests, successRequests, errorRequests int64
	
	for _, metric := range contractMetrics {
		totalRequests += int64(metric.Total)
		successRequests += int64(metric.OK + metric.Autofixed + metric.Warned)
		errorRequests += int64(metric.Blocked)
	}

	// Calculate error rate
	var errorRate float64
	if totalRequests > 0 {
		errorRate = float64(errorRequests) / float64(totalRequests) * 100.0
	}

	metrics := CanaryMetrics{
		TotalRequests:   totalRequests,
		SuccessRequests: successRequests,
		ErrorRequests:   errorRequests,
		ErrorRate:       errorRate,
		Sample:          totalRequests, // Use total requests as sample size
	}

	span.SetAttributes(
		attribute.Int64("total_requests", totalRequests),
		attribute.Int64("success_requests", successRequests),
		attribute.Int64("error_requests", errorRequests),
		attribute.Float64("error_rate", errorRate),
	)

	return metrics, nil
}

// makeStepDecision decides whether to advance, rollback, or pause the canary
func (c *Controller) makeStepDecision(canary *types.Canary, step types.CanaryStep, metrics CanaryMetrics, thresholds types.CanaryThresholds) StepDecision {
	now := time.Now()

	// Check if we have enough sample size
	if metrics.Sample < int64(thresholds.MinSample) {
		return StepDecision{
			Action:    "pause",
			Reason:    fmt.Sprintf("insufficient sample size: %d < %d", metrics.Sample, thresholds.MinSample),
			NextStep:  canary.StepIndex,
			Metrics:   metrics,
			Timestamp: now,
		}
	}

	// Check error rate threshold
	if metrics.ErrorRate > thresholds.MaxErrorPct {
		return StepDecision{
			Action:    "rollback",
			Reason:    fmt.Sprintf("error rate %.2f%% exceeds threshold %.2f%%", metrics.ErrorRate, thresholds.MaxErrorPct),
			NextStep:  canary.StepIndex,
			Metrics:   metrics,
			Timestamp: now,
		}
	}

	// All checks passed - advance to next step
	return StepDecision{
		Action:    "advance",
		Reason:    fmt.Sprintf("step successful: %.2f%% error rate with %d samples", metrics.ErrorRate, metrics.Sample),
		NextStep:  canary.StepIndex + 1,
		Metrics:   metrics,
		Timestamp: now,
	}
}

// executeDecision executes the canary progression decision
func (c *Controller) executeDecision(ctx context.Context, canary *types.Canary, decision StepDecision) error {
	ctx, span := tracer.Start(ctx, "execute_decision")
	defer span.End()

	span.SetAttributes(
		attribute.String("canary_id", canary.ID),
		attribute.String("action", decision.Action),
		attribute.String("reason", decision.Reason),
	)

	switch decision.Action {
	case "advance":
		return c.advanceCanary(ctx, canary, decision.NextStep)
	case "rollback":
		return c.rollbackCanary(ctx, canary, decision.Reason)
	case "pause":
		// For now, we just wait - could implement explicit pause state
		return nil
	default:
		return errors.Errorf("unknown canary decision action: %s", decision.Action)
	}
}

// advanceCanary moves the canary to the next step or completes it
func (c *Controller) advanceCanary(ctx context.Context, canary *types.Canary, nextStep int) error {
	ctx, span := tracer.Start(ctx, "advance_canary")
	defer span.End()

	var steps []types.CanaryStep
	if err := json.Unmarshal(canary.Steps, &steps); err != nil {
		return errors.Wrap(err, "failed to unmarshal canary steps")
	}

	if nextStep >= len(steps) {
		// Canary is complete
		return c.completeCanary(ctx, canary)
	}

	// Update canary to next step
	if err := c.store.UpdateCanary(ctx, canary.ID, nextStep, types.CanaryRunning); err != nil {
		return errors.Wrap(err, "failed to update canary step")
	}

	// Update the active schema version for the subscription
	nextStepData := steps[nextStep]
	policy := &types.ContractPolicy{
		SubscriptionID:      canary.SubscriptionID,
		Mode:               "shadow", // Use shadow mode during canary
		ActiveSchemaVersion: canary.TargetVersion,
		MapID:              nil,
		ShadowEndpoint:     nil,
	}

	if err := c.store.UpsertContractPolicy(ctx, policy); err != nil {
		return errors.Wrap(err, "failed to update contract policy")
	}

	c.rolloutAdvances.Add(ctx, 1)

	span.SetAttributes(
		attribute.Int("next_step", nextStep),
		attribute.Int("step_percent", nextStepData.Percent),
	)

	return nil
}

// rollbackCanary reverts the canary and restores previous schema version
func (c *Controller) rollbackCanary(ctx context.Context, canary *types.Canary, reason string) error {
	ctx, span := tracer.Start(ctx, "rollback_canary")
	defer span.End()

	span.SetAttributes(
		attribute.String("canary_id", canary.ID),
		attribute.String("reason", reason),
	)

	// Update canary status
	if err := c.store.UpdateCanary(ctx, canary.ID, canary.StepIndex, types.CanaryRolledBack); err != nil {
		return errors.Wrap(err, "failed to update canary status")
	}

	// Get consumer contract to find previous version
	contract, err := c.store.GetConsumerContract(ctx, canary.SubscriptionID)
	if err != nil {
		return errors.Wrap(err, "failed to get consumer contract")
	}

	// Revert to previous version (assuming we roll back to accept_max)
	revertVersion := contract.AcceptMax
	if revertVersion == canary.TargetVersion {
		// Use accept_min as fallback
		revertVersion = contract.AcceptMin
	}

	// Update policy to use previous version
	policy := &types.ContractPolicy{
		SubscriptionID:      canary.SubscriptionID,
		Mode:               "enforce", // Revert to enforce mode
		ActiveSchemaVersion: revertVersion,
		MapID:              nil,
		ShadowEndpoint:     nil,
	}

	if err := c.store.UpsertContractPolicy(ctx, policy); err != nil {
		return errors.Wrap(err, "failed to revert contract policy")
	}

	c.rolloutRollbacks.Add(ctx, 1)

	return nil
}

// completeCanary marks the canary as completed and updates the final policy
func (c *Controller) completeCanary(ctx context.Context, canary *types.Canary) error {
	ctx, span := tracer.Start(ctx, "complete_canary")
	defer span.End()

	span.SetAttributes(attribute.String("canary_id", canary.ID))

	// Update canary status
	if err := c.store.UpdateCanary(ctx, canary.ID, canary.StepIndex, types.CanaryCompleted); err != nil {
		return errors.Wrap(err, "failed to update canary status")
	}

	// Update policy to use target version in enforce mode
	policy := &types.ContractPolicy{
		SubscriptionID:      canary.SubscriptionID,
		Mode:               "enforce",
		ActiveSchemaVersion: canary.TargetVersion,
		MapID:              nil,
		ShadowEndpoint:     nil,
	}

	if err := c.store.UpsertContractPolicy(ctx, policy); err != nil {
		return errors.Wrap(err, "failed to update final contract policy")
	}

	c.rolloutCompletions.Add(ctx, 1)

	return nil
}

// GetCanaryStatus returns the current status of a canary rollout
func (c *Controller) GetCanaryStatus(ctx context.Context, canaryID string) (*types.Canary, error) {
	ctx, span := tracer.Start(ctx, "get_canary_status")
	defer span.End()

	span.SetAttributes(attribute.String("canary_id", canaryID))

	canary, err := c.store.GetCanary(ctx, canaryID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get canary")
	}

	return canary, nil
}

// PauseCanary temporarily halts a running canary
func (c *Controller) PauseCanary(ctx context.Context, canaryID string) error {
	ctx, span := tracer.Start(ctx, "pause_canary")
	defer span.End()

	span.SetAttributes(attribute.String("canary_id", canaryID))

	canary, err := c.store.GetCanary(ctx, canaryID)
	if err != nil {
		return errors.Wrap(err, "failed to get canary")
	}

	if canary.Status != types.CanaryRunning {
		return errors.Errorf("cannot pause canary in status: %s", canary.Status)
	}

	return c.store.UpdateCanary(ctx, canaryID, canary.StepIndex, types.CanaryPaused)
}

// ResumeCanary resumes a paused canary
func (c *Controller) ResumeCanary(ctx context.Context, canaryID string) error {
	ctx, span := tracer.Start(ctx, "resume_canary")
	defer span.End()

	span.SetAttributes(attribute.String("canary_id", canaryID))

	canary, err := c.store.GetCanary(ctx, canaryID)
	if err != nil {
		return errors.Wrap(err, "failed to get canary")
	}

	if canary.Status != types.CanaryPaused {
		return errors.Errorf("cannot resume canary in status: %s", canary.Status)
	}

	return c.store.UpdateCanary(ctx, canaryID, canary.StepIndex, types.CanaryRunning)
}