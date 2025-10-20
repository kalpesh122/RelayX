package trustmesh

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// TrustMesh metrics
var (
	// Ledger metrics
	ReceiptsCreated = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "receipts_created_total",
			Help:      "Total number of PoD receipts created",
		},
		[]string{"tenant_id", "status", "region"},
	)

	BlocksSealed = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "blocks_sealed_total",
			Help:      "Total number of Merkle blocks sealed",
		},
		[]string{"tenant_id"},
	)

	PendingReceipts = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "pending_receipts",
			Help:      "Number of pending receipts awaiting sealing",
		},
		[]string{"tenant_id"},
	)

	// DLP metrics
	PolicyEvaluations = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "policy_evaluations_total",
			Help:      "Total number of DLP policy evaluations",
		},
		[]string{"tenant_id", "policy_id", "result"},
	)

	PolicyViolations = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "policy_violations_total",
			Help:      "Total number of DLP policy violations",
		},
		[]string{"tenant_id", "policy_id", "violation_type", "severity"},
	)

	PayloadTransformations = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "payload_transformations_total",
			Help:      "Total number of payload transformations",
		},
		[]string{"tenant_id", "transformation_type"},
	)

	// BYOK metrics
	EncryptionOperations = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "encryption_operations_total",
			Help:      "Total number of BYOK encryption operations",
		},
		[]string{"tenant_id", "key_id", "operation", "status"},
	)

	KMSLatency = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "kms_operation_duration_seconds",
			Help:      "Time taken for KMS operations",
			Buckets:   []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0},
		},
		[]string{"tenant_id", "kms_provider", "operation"},
	)

	// Quarantine metrics
	QuarantinedDeliveries = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "quarantined_deliveries_total",
			Help:      "Total number of quarantined deliveries",
		},
		[]string{"tenant_id", "reason", "policy_id"},
	)

	QuarantineReviews = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "quarantine_reviews_total",
			Help:      "Total number of quarantine reviews",
		},
		[]string{"tenant_id", "outcome"},
	)

	PendingQuarantine = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "pending_quarantine_items",
			Help:      "Number of pending quarantine items",
		},
		[]string{"tenant_id"},
	)

	// Egress control metrics
	EgressEvaluations = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "egress_evaluations_total",
			Help:      "Total number of egress control evaluations",
		},
		[]string{"tenant_id", "rule_id", "action"},
	)

	MTLSConnections = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "mtls_connections_total",
			Help:      "Total number of mTLS connections",
		},
		[]string{"tenant_id", "status"},
	)

	// Audit metrics
	AuditEvents = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh",
			Name:      "audit_events_total",
			Help:      "Total number of audit events",
		},
		[]string{"tenant_id", "event_type", "resource_type", "status"},
	)
)

// NewMetricsHandler creates a new metrics HTTP handler
func NewMetricsHandler() http.Handler {
	return promhttp.Handler()
}

// NewWorkerMetricsHandler creates a metrics handler with worker-specific metrics
func NewWorkerMetricsHandler() http.Handler {
	// Create a custom registry for worker metrics
	registry := prometheus.NewRegistry()
	
	// Worker-specific metrics
	workerJobsProcessed := promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh_worker",
			Name:      "jobs_processed_total",
			Help:      "Total number of worker jobs processed",
		},
		[]string{"worker_type", "status"},
	)

	workerJobDuration := promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh_worker",
			Name:      "job_duration_seconds",
			Help:      "Time taken to process worker jobs",
			Buckets:   prometheus.DefBuckets,
		},
		[]string{"worker_type"},
	)

	workerQueueDepth := promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "relayx",
			Subsystem: "trustmesh_worker",
			Name:      "queue_depth",
			Help:      "Current depth of worker queues",
		},
		[]string{"worker_type"},
	)

	// Register metrics
	registry.MustRegister(workerJobsProcessed)
	registry.MustRegister(workerJobDuration)
	registry.MustRegister(workerQueueDepth)

	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
}

// SetupMetricsRoutes adds metrics endpoints to a Gin router
func SetupMetricsRoutes(router *gin.Engine) {
	// Main metrics endpoint
	router.GET("/metrics", gin.WrapH(NewMetricsHandler()))
	
	// Health check
	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "healthy",
			"service": "trustmesh",
		})
	})
	
	// Readiness probe
	router.GET("/ready", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "ready",
			"service": "trustmesh",
		})
	})
}