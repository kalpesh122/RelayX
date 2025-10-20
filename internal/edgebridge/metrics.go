package edgebridge

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics holds all EdgeBridge metrics
type Metrics struct {
	// Message flow metrics
	MessagesAppended prometheus.CounterVec
	MessagesLeased   prometheus.CounterVec
	MessagesAcked    prometheus.CounterVec
	MessagesNacked   prometheus.CounterVec
	MessagesExpired  prometheus.CounterVec

	// Inbox metrics
	InboxDepth     prometheus.GaugeVec
	InboxLag       prometheus.GaugeVec
	PartitionDepth prometheus.GaugeVec

	// Agent metrics
	ActiveAgents   prometheus.GaugeVec
	AgentSessions  prometheus.GaugeVec
	AgentInflight  prometheus.GaugeVec
	AgentFetchRate prometheus.CounterVec

	// Performance metrics
	LeaseLatency   prometheus.HistogramVec
	AckLatency     prometheus.HistogramVec
	FetchBatchSize prometheus.HistogramVec
	ProcessingTime prometheus.HistogramVec

	// Error metrics
	AuthFailures     prometheus.CounterVec
	LeaseFailures    prometheus.CounterVec
	DeliveryFailures prometheus.CounterVec
	ConnectionErrors prometheus.CounterVec
}

// NewMetrics creates a new metrics instance
func NewMetrics() *Metrics {
	return &Metrics{
		MessagesAppended: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "messages_appended_total",
				Help:      "Total number of messages appended to inboxes",
			},
			[]string{"tenant_id", "inbox_id", "partition"},
		),

		MessagesLeased: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "messages_leased_total",
				Help:      "Total number of messages leased to agents",
			},
			[]string{"tenant_id", "agent_id", "inbox_id"},
		),

		MessagesAcked: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "messages_acked_total",
				Help:      "Total number of messages acknowledged by agents",
			},
			[]string{"tenant_id", "agent_id"},
		),

		MessagesNacked: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "messages_nacked_total",
				Help:      "Total number of messages negative acknowledged by agents",
			},
			[]string{"tenant_id", "agent_id", "reason"},
		),

		MessagesExpired: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "messages_expired_total",
				Help:      "Total number of messages that had their leases expired",
			},
			[]string{"tenant_id", "inbox_id"},
		),

		InboxDepth: *promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "inbox_depth",
				Help:      "Current number of unacked messages in inbox",
			},
			[]string{"tenant_id", "inbox_id", "partition"},
		),

		InboxLag: *promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "inbox_lag_seconds",
				Help:      "Age of oldest unacked message in inbox",
			},
			[]string{"tenant_id", "inbox_id", "partition"},
		),

		PartitionDepth: *promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "partition_depth",
				Help:      "Current number of messages in partition",
			},
			[]string{"tenant_id", "inbox_id", "partition"},
		),

		ActiveAgents: *promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "active_agents",
				Help:      "Number of active agents by tenant",
			},
			[]string{"tenant_id"},
		),

		AgentSessions: *promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "agent_sessions",
				Help:      "Number of active agent sessions",
			},
			[]string{"tenant_id", "agent_id"},
		),

		AgentInflight: *promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "agent_inflight_messages",
				Help:      "Number of inflight messages per agent",
			},
			[]string{"tenant_id", "agent_id"},
		),

		AgentFetchRate: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "agent_fetch_rate_total",
				Help:      "Rate of message fetches by agent",
			},
			[]string{"tenant_id", "agent_id"},
		),

		LeaseLatency: *promauto.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "lease_duration_seconds",
				Help:      "Time taken to lease messages from inbox",
				Buckets:   prometheus.DefBuckets,
			},
			[]string{"tenant_id", "inbox_id"},
		),

		AckLatency: *promauto.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "ack_duration_seconds",
				Help:      "Time taken to acknowledge messages",
				Buckets:   prometheus.DefBuckets,
			},
			[]string{"tenant_id", "agent_id"},
		),

		FetchBatchSize: *promauto.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "fetch_batch_size",
				Help:      "Number of messages fetched per batch",
				Buckets:   []float64{1, 5, 10, 25, 50, 100, 250, 500, 1000},
			},
			[]string{"tenant_id", "inbox_id"},
		),

		ProcessingTime: *promauto.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "processing_duration_seconds",
				Help:      "Time taken to process messages end-to-end",
				Buckets:   []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0},
			},
			[]string{"tenant_id", "agent_id"},
		),

		AuthFailures: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "auth_failures_total",
				Help:      "Total number of authentication failures",
			},
			[]string{"reason"},
		),

		LeaseFailures: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "lease_failures_total",
				Help:      "Total number of lease operation failures",
			},
			[]string{"tenant_id", "inbox_id", "operation"},
		),

		DeliveryFailures: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "delivery_failures_total",
				Help:      "Total number of delivery failures by reason",
			},
			[]string{"tenant_id", "agent_id", "reason"},
		),

		ConnectionErrors: *promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "relayx",
				Subsystem: "edgebridge",
				Name:      "connection_errors_total",
				Help:      "Total number of connection errors",
			},
			[]string{"error_type"},
		),
	}
}

// UpdateInboxMetrics updates metrics for an inbox
func (m *Metrics) UpdateInboxMetrics(tenantID, inboxID string, depths map[int]int64) {
	for partition, depth := range depths {
		m.InboxDepth.WithLabelValues(tenantID, inboxID, string(rune(partition))).Set(float64(depth))
		m.PartitionDepth.WithLabelValues(tenantID, inboxID, string(rune(partition))).Set(float64(depth))
	}
}

// UpdateAgentMetrics updates metrics for an agent session
func (m *Metrics) UpdateAgentMetrics(tenantID, agentID string, inflightCount int) {
	m.AgentInflight.WithLabelValues(tenantID, agentID).Set(float64(inflightCount))
}

// RecordLeaseLatency records the time taken to lease messages
func (m *Metrics) RecordLeaseLatency(tenantID, inboxID string, duration float64) {
	m.LeaseLatency.WithLabelValues(tenantID, inboxID).Observe(duration)
}

// RecordAckLatency records the time taken to acknowledge a message
func (m *Metrics) RecordAckLatency(tenantID, agentID string, duration float64) {
	m.AckLatency.WithLabelValues(tenantID, agentID).Observe(duration)
}

// RecordFetchBatchSize records the size of a fetch batch
func (m *Metrics) RecordFetchBatchSize(tenantID, inboxID string, size int) {
	m.FetchBatchSize.WithLabelValues(tenantID, inboxID).Observe(float64(size))
}

// RecordProcessingTime records end-to-end processing time
func (m *Metrics) RecordProcessingTime(tenantID, agentID string, duration float64) {
	m.ProcessingTime.WithLabelValues(tenantID, agentID).Observe(duration)
}
