package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
	"github.com/relayx/backend/pkg/contract/types"
)

// Store handles database operations for ContractGuard
type Store struct {
	db *pgxpool.Pool
}

// New creates a new store instance
func New(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Schema operations

// CreateSchema creates a new schema
func (s *Store) CreateSchema(ctx context.Context, tenantID, schemaType, format string) (*types.Schema, error) {
	schema := &types.Schema{
		ID:        ulid.Make().String(),
		TenantID:  tenantID,
		Type:      schemaType,
		Format:    format,
		CreatedAt: time.Now(),
	}

	query := `INSERT INTO schemas (id, tenant_id, type, format) VALUES ($1, $2, $3, $4) RETURNING created_at`
	err := s.db.QueryRow(ctx, query, schema.ID, schema.TenantID, schema.Type, schema.Format).Scan(&schema.CreatedAt)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create schema")
	}

	return schema, nil
}

// GetSchema retrieves a schema by ID
func (s *Store) GetSchema(ctx context.Context, schemaID string) (*types.Schema, error) {
	query := `SELECT id, tenant_id, type, format, created_at FROM schemas WHERE id = $1`
	
	var schema types.Schema
	err := s.db.QueryRow(ctx, query, schemaID).Scan(
		&schema.ID, &schema.TenantID, &schema.Type, &schema.Format, &schema.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get schema")
	}

	return &schema, nil
}

// GetSchemaByType retrieves a schema by tenant and type
func (s *Store) GetSchemaByType(ctx context.Context, tenantID, schemaType string) (*types.Schema, error) {
	query := `SELECT id, tenant_id, type, format, created_at FROM schemas WHERE tenant_id = $1 AND type = $2`
	
	var schema types.Schema
	err := s.db.QueryRow(ctx, query, tenantID, schemaType).Scan(
		&schema.ID, &schema.TenantID, &schema.Type, &schema.Format, &schema.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get schema by type")
	}

	return &schema, nil
}

// Schema version operations

// CreateSchemaVersion creates a new schema version
func (s *Store) CreateSchemaVersion(ctx context.Context, schemaID string, version int, jsonSchema json.RawMessage, compatibility string) (*types.SchemaVersion, error) {
	schemaVersion := &types.SchemaVersion{
		ID:            ulid.Make().String(),
		SchemaID:      schemaID,
		Version:       version,
		JSON:          jsonSchema,
		Compatibility: compatibility,
		CreatedAt:     time.Now(),
	}

	query := `INSERT INTO schema_versions (id, schema_id, version, json, compatibility) VALUES ($1, $2, $3, $4, $5) RETURNING created_at`
	err := s.db.QueryRow(ctx, query, 
		schemaVersion.ID, schemaVersion.SchemaID, schemaVersion.Version, 
		schemaVersion.JSON, schemaVersion.Compatibility,
	).Scan(&schemaVersion.CreatedAt)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create schema version")
	}

	return schemaVersion, nil
}

// GetSchemaVersion retrieves a specific schema version
func (s *Store) GetSchemaVersion(ctx context.Context, schemaID string, version int) (*types.SchemaVersion, error) {
	query := `SELECT id, schema_id, version, json, compatibility, created_at FROM schema_versions WHERE schema_id = $1 AND version = $2`
	
	var sv types.SchemaVersion
	err := s.db.QueryRow(ctx, query, schemaID, version).Scan(
		&sv.ID, &sv.SchemaID, &sv.Version, &sv.JSON, &sv.Compatibility, &sv.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get schema version")
	}

	return &sv, nil
}

// ListSchemaVersions lists all versions for a schema
func (s *Store) ListSchemaVersions(ctx context.Context, schemaID string) ([]*types.SchemaVersion, error) {
	query := `SELECT id, schema_id, version, json, compatibility, created_at FROM schema_versions WHERE schema_id = $1 ORDER BY version ASC`
	
	rows, err := s.db.Query(ctx, query, schemaID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to list schema versions")
	}
	defer rows.Close()

	var versions []*types.SchemaVersion
	for rows.Next() {
		var sv types.SchemaVersion
		err := rows.Scan(&sv.ID, &sv.SchemaID, &sv.Version, &sv.JSON, &sv.Compatibility, &sv.CreatedAt)
		if err != nil {
			return nil, errors.Wrap(err, "failed to scan schema version")
		}
		versions = append(versions, &sv)
	}

	return versions, nil
}

// GetLatestSchemaVersion gets the highest version for a schema
func (s *Store) GetLatestSchemaVersion(ctx context.Context, schemaID string) (*types.SchemaVersion, error) {
	query := `SELECT id, schema_id, version, json, compatibility, created_at FROM schema_versions WHERE schema_id = $1 ORDER BY version DESC LIMIT 1`
	
	var sv types.SchemaVersion
	err := s.db.QueryRow(ctx, query, schemaID).Scan(
		&sv.ID, &sv.SchemaID, &sv.Version, &sv.JSON, &sv.Compatibility, &sv.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get latest schema version")
	}

	return &sv, nil
}

// Version map operations

// CreateVersionMap creates a transformation map between versions
func (s *Store) CreateVersionMap(ctx context.Context, schemaID string, fromVersion, toVersion int, mapSpec types.MapSpec) (*types.VersionMap, error) {
	mapJSON, err := json.Marshal(mapSpec)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal map spec")
	}

	versionMap := &types.VersionMap{
		ID:          ulid.Make().String(),
		FromVersion: fromVersion,
		ToVersion:   toVersion,
		SchemaID:    schemaID,
		MapJSON:     mapJSON,
		CreatedAt:   time.Now(),
	}

	query := `INSERT INTO version_maps (id, from_version, to_version, schema_id, map_json) VALUES ($1, $2, $3, $4, $5) RETURNING created_at`
	err = s.db.QueryRow(ctx, query, 
		versionMap.ID, versionMap.FromVersion, versionMap.ToVersion, 
		versionMap.SchemaID, versionMap.MapJSON,
	).Scan(&versionMap.CreatedAt)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create version map")
	}

	return versionMap, nil
}

// GetVersionMap retrieves a version map
func (s *Store) GetVersionMap(ctx context.Context, mapID string) (*types.VersionMap, error) {
	query := `SELECT id, from_version, to_version, schema_id, map_json, created_at FROM version_maps WHERE id = $1`
	
	var vm types.VersionMap
	err := s.db.QueryRow(ctx, query, mapID).Scan(
		&vm.ID, &vm.FromVersion, &vm.ToVersion, &vm.SchemaID, &vm.MapJSON, &vm.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get version map")
	}

	return &vm, nil
}

// GetVersionMapByVersions retrieves a version map by schema and versions
func (s *Store) GetVersionMapByVersions(ctx context.Context, schemaID string, fromVersion, toVersion int) (*types.VersionMap, error) {
	query := `SELECT id, from_version, to_version, schema_id, map_json, created_at FROM version_maps WHERE schema_id = $1 AND from_version = $2 AND to_version = $3`
	
	var vm types.VersionMap
	err := s.db.QueryRow(ctx, query, schemaID, fromVersion, toVersion).Scan(
		&vm.ID, &vm.FromVersion, &vm.ToVersion, &vm.SchemaID, &vm.MapJSON, &vm.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get version map by versions")
	}

	return &vm, nil
}

// Consumer contract operations

// CreateConsumerContract creates a new consumer contract
func (s *Store) CreateConsumerContract(ctx context.Context, tenantID, subscriptionID, schemaID string, acceptMin, acceptMax int, constraints *types.Constraints) (*types.ConsumerContract, error) {
	var constraintsJSON json.RawMessage = []byte("{}")
	if constraints != nil {
		var err error
		constraintsJSON, err = json.Marshal(constraints)
		if err != nil {
			return nil, errors.Wrap(err, "failed to marshal constraints")
		}
	}

	contract := &types.ConsumerContract{
		ID:             ulid.Make().String(),
		TenantID:       tenantID,
		SubscriptionID: subscriptionID,
		SchemaID:       schemaID,
		AcceptMin:      acceptMin,
		AcceptMax:      acceptMax,
		Constraints:    constraintsJSON,
		CreatedAt:      time.Now(),
	}

	query := `INSERT INTO consumer_contracts (id, tenant_id, subscription_id, schema_id, accept_min, accept_max, constraints) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING created_at`
	err := s.db.QueryRow(ctx, query, 
		contract.ID, contract.TenantID, contract.SubscriptionID, 
		contract.SchemaID, contract.AcceptMin, contract.AcceptMax, contract.Constraints,
	).Scan(&contract.CreatedAt)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create consumer contract")
	}

	return contract, nil
}

// GetConsumerContract retrieves a consumer contract by subscription ID
func (s *Store) GetConsumerContract(ctx context.Context, subscriptionID string) (*types.ConsumerContract, error) {
	query := `SELECT id, tenant_id, subscription_id, schema_id, accept_min, accept_max, constraints, created_at FROM consumer_contracts WHERE subscription_id = $1`
	
	var cc types.ConsumerContract
	err := s.db.QueryRow(ctx, query, subscriptionID).Scan(
		&cc.ID, &cc.TenantID, &cc.SubscriptionID, &cc.SchemaID, 
		&cc.AcceptMin, &cc.AcceptMax, &cc.Constraints, &cc.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get consumer contract")
	}

	return &cc, nil
}

// Contract policy operations

// UpsertContractPolicy creates or updates a contract policy
func (s *Store) UpsertContractPolicy(ctx context.Context, policy *types.ContractPolicy) error {
	query := `INSERT INTO contract_policies (subscription_id, mode, active_schema_version, map_id, shadow_endpoint, updated_at) 
			  VALUES ($1, $2, $3, $4, $5, $6)
			  ON CONFLICT (subscription_id) 
			  DO UPDATE SET mode = $2, active_schema_version = $3, map_id = $4, shadow_endpoint = $5, updated_at = $6`
	
	policy.UpdatedAt = time.Now()
	_, err := s.db.Exec(ctx, query, 
		policy.SubscriptionID, policy.Mode, policy.ActiveSchemaVersion, 
		policy.MapID, policy.ShadowEndpoint, policy.UpdatedAt,
	)
	if err != nil {
		return errors.Wrap(err, "failed to upsert contract policy")
	}

	return nil
}

// GetContractPolicy retrieves a contract policy
func (s *Store) GetContractPolicy(ctx context.Context, subscriptionID string) (*types.ContractPolicy, error) {
	query := `SELECT subscription_id, mode, active_schema_version, map_id, shadow_endpoint, updated_at FROM contract_policies WHERE subscription_id = $1`
	
	var cp types.ContractPolicy
	err := s.db.QueryRow(ctx, query, subscriptionID).Scan(
		&cp.SubscriptionID, &cp.Mode, &cp.ActiveSchemaVersion, 
		&cp.MapID, &cp.ShadowEndpoint, &cp.UpdatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get contract policy")
	}

	return &cp, nil
}

// GetActiveContract gets combined contract info for validation
func (s *Store) GetActiveContract(ctx context.Context, subscriptionID string) (*types.ActiveContract, error) {
	query := `SELECT subscription_id, tenant_id, schema_type, mode, active_schema_version, accept_min, accept_max, constraints, shadow_endpoint, map_id FROM active_contracts WHERE subscription_id = $1`
	
	var ac types.ActiveContract
	err := s.db.QueryRow(ctx, query, subscriptionID).Scan(
		&ac.SubscriptionID, &ac.TenantID, &ac.SchemaType, &ac.Mode, 
		&ac.ActiveSchemaVersion, &ac.AcceptMin, &ac.AcceptMax, 
		&ac.Constraints, &ac.ShadowEndpoint, &ac.MapID,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get active contract")
	}

	return &ac, nil
}

// Canary operations

// CreateCanary creates a new canary rollout
func (s *Store) CreateCanary(ctx context.Context, subscriptionID string, targetVersion int, steps []types.CanaryStep, thresholds *types.CanaryThresholds) (*types.Canary, error) {
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal steps")
	}

	thresholdsJSON, err := json.Marshal(thresholds)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal thresholds")
	}

	canary := &types.Canary{
		ID:             ulid.Make().String(),
		SubscriptionID: subscriptionID,
		TargetVersion:  targetVersion,
		Steps:          stepsJSON,
		StepIndex:      0,
		Status:         types.CanaryRunning,
		Thresholds:     thresholdsJSON,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}

	query := `INSERT INTO canaries (id, subscription_id, target_version, steps, step_index, status, thresholds) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING created_at, updated_at`
	err = s.db.QueryRow(ctx, query, 
		canary.ID, canary.SubscriptionID, canary.TargetVersion, 
		canary.Steps, canary.StepIndex, canary.Status, canary.Thresholds,
	).Scan(&canary.CreatedAt, &canary.UpdatedAt)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create canary")
	}

	return canary, nil
}

// GetCanary retrieves a canary by ID
func (s *Store) GetCanary(ctx context.Context, canaryID string) (*types.Canary, error) {
	query := `SELECT id, subscription_id, target_version, steps, step_index, status, thresholds, created_at, updated_at FROM canaries WHERE id = $1`
	
	var c types.Canary
	err := s.db.QueryRow(ctx, query, canaryID).Scan(
		&c.ID, &c.SubscriptionID, &c.TargetVersion, &c.Steps, 
		&c.StepIndex, &c.Status, &c.Thresholds, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get canary")
	}

	return &c, nil
}

// UpdateCanary updates canary status and step index
func (s *Store) UpdateCanary(ctx context.Context, canaryID string, stepIndex int, status string) error {
	query := `UPDATE canaries SET step_index = $1, status = $2, updated_at = NOW() WHERE id = $3`
	_, err := s.db.Exec(ctx, query, stepIndex, status, canaryID)
	if err != nil {
		return errors.Wrap(err, "failed to update canary")
	}

	return nil
}

// ListRunningCanaries gets all running canaries
func (s *Store) ListRunningCanaries(ctx context.Context) ([]*types.Canary, error) {
	query := `SELECT id, subscription_id, target_version, steps, step_index, status, thresholds, created_at, updated_at FROM running_canaries`
	
	rows, err := s.db.Query(ctx, query)
	if err != nil {
		return nil, errors.Wrap(err, "failed to list running canaries")
	}
	defer rows.Close()

	var canaries []*types.Canary
	for rows.Next() {
		var c types.Canary
		err := rows.Scan(
			&c.ID, &c.SubscriptionID, &c.TargetVersion, &c.Steps, 
			&c.StepIndex, &c.Status, &c.Thresholds, &c.CreatedAt, &c.UpdatedAt,
		)
		if err != nil {
			return nil, errors.Wrap(err, "failed to scan canary")
		}
		canaries = append(canaries, &c)
	}

	return canaries, nil
}

// Simulation operations

// CreateSimJob creates a new simulation job
func (s *Store) CreateSimJob(ctx context.Context, tenantID, schemaID string, version int, since, until *time.Time, sampleRate float64) (*types.SimJob, error) {
	simJob := &types.SimJob{
		ID:         ulid.Make().String(),
		TenantID:   tenantID,
		SchemaID:   schemaID,
		Version:    version,
		Since:      since,
		Until:      until,
		SampleRate: sampleRate,
		Status:     types.SimRunning,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}

	query := `INSERT INTO sim_jobs (id, tenant_id, schema_id, version, since, until, sample_rate, status) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING created_at, updated_at`
	err := s.db.QueryRow(ctx, query, 
		simJob.ID, simJob.TenantID, simJob.SchemaID, simJob.Version,
		simJob.Since, simJob.Until, simJob.SampleRate, simJob.Status,
	).Scan(&simJob.CreatedAt, &simJob.UpdatedAt)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create sim job")
	}

	return simJob, nil
}

// UpdateSimJob updates simulation job status and report
func (s *Store) UpdateSimJob(ctx context.Context, jobID, status string, report *types.SimReport) error {
	var reportJSON json.RawMessage
	if report != nil {
		var err error
		reportJSON, err = json.Marshal(report)
		if err != nil {
			return errors.Wrap(err, "failed to marshal report")
		}
	}

	query := `UPDATE sim_jobs SET status = $1, report = $2, updated_at = NOW() WHERE id = $3`
	_, err := s.db.Exec(ctx, query, status, reportJSON, jobID)
	if err != nil {
		return errors.Wrap(err, "failed to update sim job")
	}

	return nil
}

// GetSimJob retrieves a simulation job
func (s *Store) GetSimJob(ctx context.Context, jobID string) (*types.SimJob, error) {
	query := `SELECT id, tenant_id, schema_id, version, since, until, sample_rate, status, report, created_at, updated_at FROM sim_jobs WHERE id = $1`
	
	var sj types.SimJob
	err := s.db.QueryRow(ctx, query, jobID).Scan(
		&sj.ID, &sj.TenantID, &sj.SchemaID, &sj.Version, 
		&sj.Since, &sj.Until, &sj.SampleRate, &sj.Status, 
		&sj.Report, &sj.CreatedAt, &sj.UpdatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get sim job")
	}

	return &sj, nil
}

// Metrics operations

// RecordMetrics records validation metrics
func (s *Store) RecordMetrics(ctx context.Context, subscriptionID string, total, ok, autofixed, warned, blocked int) error {
	query := `INSERT INTO contract_metrics (subscription_id, ts, total, ok, autofixed, warned, blocked) VALUES ($1, NOW(), $2, $3, $4, $5, $6)`
	_, err := s.db.Exec(ctx, query, subscriptionID, total, ok, autofixed, warned, blocked)
	if err != nil {
		return errors.Wrap(err, "failed to record metrics")
	}

	return nil
}

// GetMetrics retrieves metrics for a subscription within a time range
func (s *Store) GetMetrics(ctx context.Context, subscriptionID string, since time.Time) ([]*types.ContractMetrics, error) {
	query := `SELECT id, subscription_id, ts, total, ok, autofixed, warned, blocked, created_at FROM contract_metrics WHERE subscription_id = $1 AND ts >= $2 ORDER BY ts DESC`
	
	rows, err := s.db.Query(ctx, query, subscriptionID, since)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get metrics")
	}
	defer rows.Close()

	var metrics []*types.ContractMetrics
	for rows.Next() {
		var m types.ContractMetrics
		err := rows.Scan(
			&m.ID, &m.SubscriptionID, &m.Timestamp, &m.Total, 
			&m.OK, &m.Autofixed, &m.Warned, &m.Blocked, &m.CreatedAt,
		)
		if err != nil {
			return nil, errors.Wrap(err, "failed to scan metrics")
		}
		metrics = append(metrics, &m)
	}

	return metrics, nil
}

// Shadow queue operations

// EnqueueShadowDelivery adds a shadow delivery to the queue
func (s *Store) EnqueueShadowDelivery(ctx context.Context, item *types.ShadowQueueItem) error {
	item.ID = 0 // Will be auto-generated
	item.Status = types.ShadowPending
	item.CreatedAt = time.Now()

	query := `INSERT INTO shadow_queue (subscription_id, endpoint_url, headers, payload, schema_version, status) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, created_at`
	err := s.db.QueryRow(ctx, query, 
		item.SubscriptionID, item.EndpointURL, item.Headers, 
		item.Payload, item.SchemaVersion, item.Status,
	).Scan(&item.ID, &item.CreatedAt)
	if err != nil {
		return errors.Wrap(err, "failed to enqueue shadow delivery")
	}

	return nil
}

// DequeueShadowDeliveries gets pending shadow deliveries
func (s *Store) DequeueShadowDeliveries(ctx context.Context, limit int) ([]*types.ShadowQueueItem, error) {
	query := `UPDATE shadow_queue SET status = $1 WHERE id IN (
				SELECT id FROM shadow_queue WHERE status = $2 ORDER BY created_at ASC LIMIT $3 FOR UPDATE SKIP LOCKED
			  ) RETURNING id, subscription_id, endpoint_url, headers, payload, schema_version, status, created_at`
	
	rows, err := s.db.Query(ctx, query, types.ShadowProcessing, types.ShadowPending, limit)
	if err != nil {
		return nil, errors.Wrap(err, "failed to dequeue shadow deliveries")
	}
	defer rows.Close()

	var items []*types.ShadowQueueItem
	for rows.Next() {
		var item types.ShadowQueueItem
		err := rows.Scan(
			&item.ID, &item.SubscriptionID, &item.EndpointURL, 
			&item.Headers, &item.Payload, &item.SchemaVersion, 
			&item.Status, &item.CreatedAt,
		)
		if err != nil {
			return nil, errors.Wrap(err, "failed to scan shadow queue item")
		}
		items = append(items, &item)
	}

	return items, nil
}

// UpdateShadowDeliveryStatus updates shadow delivery status
func (s *Store) UpdateShadowDeliveryStatus(ctx context.Context, id int64, status string) error {
	query := `UPDATE shadow_queue SET status = $1, processed_at = NOW() WHERE id = $2`
	_, err := s.db.Exec(ctx, query, status, id)
	if err != nil {
		return errors.Wrap(err, "failed to update shadow delivery status")
	}

	return nil
}

// CleanupShadowQueue removes old completed/failed shadow deliveries
func (s *Store) CleanupShadowQueue(ctx context.Context, olderThan time.Duration) error {
	query := `DELETE FROM shadow_queue WHERE status IN ($1, $2) AND processed_at < NOW() - INTERVAL '%d seconds'`
	query = fmt.Sprintf(query, int(olderThan.Seconds()))
	_, err := s.db.Exec(ctx, query, types.ShadowCompleted, types.ShadowFailed)
	if err != nil {
		return errors.Wrap(err, "failed to cleanup shadow queue")
	}

	return nil
}