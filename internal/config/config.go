package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all configuration for the RelayX application
type Config struct {
	// Application settings
	Version  string `env:"VERSION" default:"dev"`
	LogLevel string `env:"LOG_LEVEL" default:"info"`

	// Database configuration
	PostgresDSN     string        `env:"PG_DSN" default:"postgres://postgres:password@localhost:5432/relayx?sslmode=disable"`
	RedisURL        string        `env:"REDIS_URL" default:"redis://localhost:6379/0"`
	MaxOpenConns    int           `env:"PG_MAX_OPEN_CONNS" default:"10"`
	MaxIdleConns    int           `env:"PG_MAX_IDLE_CONNS" default:"5"`
	ConnMaxLifetime time.Duration `env:"PG_CONN_MAX_LIFETIME" default:"5m"`

	// HTTP server configuration
	HTTPAddr        string        `env:"HTTP_ADDR" default:":8080"`
	GRPCAddr        string        `env:"GRPC_ADDR" default:":8081"`
	ReadTimeout     time.Duration `env:"HTTP_READ_TIMEOUT" default:"30s"`
	WriteTimeout    time.Duration `env:"HTTP_WRITE_TIMEOUT" default:"30s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" default:"30s"`

	// Business logic configuration
	EventMaxSize        int64         `env:"EVENT_MAX_SIZE" default:"1048576"` // 1MB in bytes
	DeliveryTimeout     time.Duration `env:"DELIVERY_TIMEOUT" default:"3s"`
	MaxAttempts         int           `env:"MAX_ATTEMPTS" default:"8"`
	BaseBackoff         time.Duration `env:"BASE_BACKOFF" default:"1s"`
	MaxBackoff          time.Duration `env:"MAX_BACKOFF" default:"5m"`
	TenantRPSDefault    int           `env:"TENANT_RPS_DEFAULT" default:"1000"`
	TenantBurstDefault  int           `env:"TENANT_BURST_DEFAULT" default:"2000"`
	EndpointConcurrency int           `env:"ENDPOINT_CONCURRENCY_DEFAULT" default:"8"`
	IdempotencyWindow   time.Duration `env:"IDEMPOTENCY_WINDOW" default:"24h"`

	// Circuit breaker configuration
	CBWindow    int           `env:"CB_WINDOW" default:"20"`
	CBThreshold float64       `env:"CB_THRESHOLD" default:"0.7"`
	CBCooldown  time.Duration `env:"CB_COOLDOWN" default:"60s"`

	// WebSocket configuration
	WSEnabled        bool          `env:"WS_ENABLED" default:"true"`
	WSPingInterval   time.Duration `env:"WS_PING_INTERVAL" default:"25s"`
	WSWriteTimeout   time.Duration `env:"WS_WRITE_TIMEOUT" default:"10s"`
	WSReadTimeout    time.Duration `env:"WS_READ_TIMEOUT" default:"60s"`
	WSMaxMessageSize int64         `env:"WS_MAX_MESSAGE_SIZE" default:"524288"` // 512KB in bytes

	// Worker configuration
	SchedulerWorkers int           `env:"SCHEDULER_WORKERS" default:"8"`
	DeliveryWorkers  int           `env:"DELIVERY_WORKERS" default:"32"`
	LeaseBatchSize   int           `env:"LEASE_BATCH_SIZE" default:"100"`
	LeaseTimeout     time.Duration `env:"LEASE_TIMEOUT" default:"30s"`

	// Observability configuration
	OTELExporter string `env:"OTEL_EXPORTER" default:"stdout"`
	OTELEndpoint string `env:"OTEL_ENDPOINT" default:""`
	MetricsAddr  string `env:"METRICS_ADDR" default:":9090"`
	PProfEnabled bool   `env:"PPROF_ENABLED" default:"false"`

	// Security configuration
	AllowInsecureHTTP bool `env:"ALLOW_INSECURE_HTTP" default:"false"`
}

// Load reads configuration from environment variables with sensible defaults
func Load() (*Config, error) {
	cfg := &Config{
		// Application defaults
		Version:  getEnv("VERSION", "dev"),
		LogLevel: getEnv("LOG_LEVEL", "info"),

		// Database defaults
		PostgresDSN:     getDatabaseURL(),
		RedisURL:        getEnv("REDIS_URL", "redis://localhost:6379/0"),
		MaxOpenConns:    getEnvInt("PG_MAX_OPEN_CONNS", 10),
		MaxIdleConns:    getEnvInt("PG_MAX_IDLE_CONNS", 5),
		ConnMaxLifetime: getEnvDuration("PG_CONN_MAX_LIFETIME", 5*time.Minute),

		// HTTP server defaults
		HTTPAddr:        getEnv("HTTP_ADDR", ":8080"),
		GRPCAddr:        getEnv("GRPC_ADDR", ":8081"),
		ReadTimeout:     getEnvDuration("HTTP_READ_TIMEOUT", 30*time.Second),
		WriteTimeout:    getEnvDuration("HTTP_WRITE_TIMEOUT", 30*time.Second),
		ShutdownTimeout: getEnvDuration("SHUTDOWN_TIMEOUT", 30*time.Second),

		// Business logic defaults
		EventMaxSize:        getEnvInt64("EVENT_MAX_SIZE", 1<<20), // 1MB
		DeliveryTimeout:     getEnvDuration("DELIVERY_TIMEOUT", 3*time.Second),
		MaxAttempts:         getEnvInt("MAX_ATTEMPTS", 8),
		BaseBackoff:         getEnvDuration("BASE_BACKOFF", time.Second),
		MaxBackoff:          getEnvDuration("MAX_BACKOFF", 5*time.Minute),
		TenantRPSDefault:    getEnvInt("TENANT_RPS_DEFAULT", 1000),
		TenantBurstDefault:  getEnvInt("TENANT_BURST_DEFAULT", 2000),
		EndpointConcurrency: getEnvInt("ENDPOINT_CONCURRENCY_DEFAULT", 8),
		IdempotencyWindow:   getEnvDuration("IDEMPOTENCY_WINDOW", 24*time.Hour),

		// Circuit breaker defaults
		CBWindow:    getEnvInt("CB_WINDOW", 20),
		CBThreshold: getEnvFloat64("CB_THRESHOLD", 0.7),
		CBCooldown:  getEnvDuration("CB_COOLDOWN", 60*time.Second),

		// WebSocket defaults
		WSEnabled:        getEnvBool("WS_ENABLED", true),
		WSPingInterval:   getEnvDuration("WS_PING_INTERVAL", 25*time.Second),
		WSWriteTimeout:   getEnvDuration("WS_WRITE_TIMEOUT", 10*time.Second),
		WSReadTimeout:    getEnvDuration("WS_READ_TIMEOUT", 60*time.Second),
		WSMaxMessageSize: getEnvInt64("WS_MAX_MESSAGE_SIZE", 512*1024), // 512KB

		// Worker defaults
		SchedulerWorkers: getEnvInt("SCHEDULER_WORKERS", 8),
		DeliveryWorkers:  getEnvInt("DELIVERY_WORKERS", 32),
		LeaseBatchSize:   getEnvInt("LEASE_BATCH_SIZE", 100),
		LeaseTimeout:     getEnvDuration("LEASE_TIMEOUT", 30*time.Second),

		// Observability defaults
		OTELExporter: getEnv("OTEL_EXPORTER", "stdout"),
		OTELEndpoint: getEnv("OTEL_ENDPOINT", ""),
		MetricsAddr:  getEnv("METRICS_ADDR", ":9090"),
		PProfEnabled: getEnvBool("PPROF_ENABLED", false),

		// Security defaults
		AllowInsecureHTTP: getEnvBool("ALLOW_INSECURE_HTTP", false),
	}

	return cfg, nil
}

// Environment variable helper functions

// getEnv retrieves an environment variable or returns a default value
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getEnvInt retrieves an integer environment variable or returns a default value
func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if i, err := strconv.Atoi(value); err == nil {
			return i
		}
	}
	return defaultValue
}

// getEnvInt64 retrieves a 64-bit integer environment variable or returns a default value
func getEnvInt64(key string, defaultValue int64) int64 {
	if value := os.Getenv(key); value != "" {
		if i, err := strconv.ParseInt(value, 10, 64); err == nil {
			return i
		}
	}
	return defaultValue
}

// getEnvFloat64 retrieves a 64-bit float environment variable or returns a default value
func getEnvFloat64(key string, defaultValue float64) float64 {
	if value := os.Getenv(key); value != "" {
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return f
		}
	}
	return defaultValue
}

// getEnvBool retrieves a boolean environment variable or returns a default value
func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		return strings.ToLower(value) == "true"
	}
	return defaultValue
}

// getEnvDuration retrieves a duration environment variable or returns a default value
func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if d, err := time.ParseDuration(value); err == nil {
			return d
		}
	}
	return defaultValue
}

// getDatabaseURL retrieves database URL supporting both PG_DSN and DATABASE_URL for compatibility
func getDatabaseURL() string {
	if dsn := os.Getenv("PG_DSN"); dsn != "" {
		return dsn
	}
	if url := os.Getenv("DATABASE_URL"); url != "" {
		return url
	}
	return "postgres://postgres:password@localhost:5432/relayx?sslmode=disable"
}
