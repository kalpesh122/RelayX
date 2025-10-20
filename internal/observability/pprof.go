package observability

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	_ "net/http/pprof" // Register pprof handlers
	"time"
)

// PprofConfig contains configuration for pprof debugging endpoints
type PprofConfig struct {
	Enabled bool   `env:"PPROF_ENABLED" envDefault:"false"`
	Port    string `env:"PPROF_PORT" envDefault:"6060"`
	Host    string `env:"PPROF_HOST" envDefault:"localhost"` // Only bind to localhost by default for security
}

// PprofServer wraps the pprof HTTP server
type PprofServer struct {
	server *http.Server
	config PprofConfig
}

// NewPprofServer creates a new pprof server
func NewPprofServer(config PprofConfig) *PprofServer {
	if !config.Enabled {
		return &PprofServer{config: config}
	}

	mux := http.NewServeMux()

	// Register pprof handlers
	mux.HandleFunc("/debug/pprof/", http.DefaultServeMux.ServeHTTP)
	mux.HandleFunc("/debug/pprof/cmdline", http.DefaultServeMux.ServeHTTP)
	mux.HandleFunc("/debug/pprof/profile", http.DefaultServeMux.ServeHTTP)
	mux.HandleFunc("/debug/pprof/symbol", http.DefaultServeMux.ServeHTTP)
	mux.HandleFunc("/debug/pprof/trace", http.DefaultServeMux.ServeHTTP)

	// Add custom health check endpoint
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	// Add custom info endpoint
	mux.HandleFunc("/debug/info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		info := fmt.Sprintf(`{
			"service": "relayx",
			"version": "%s",
			"build_time": "%s",
			"go_version": "%s",
			"endpoints": {
				"pprof": "/debug/pprof/",
				"heap": "/debug/pprof/heap",
				"goroutine": "/debug/pprof/goroutine",
				"allocs": "/debug/pprof/allocs",
				"block": "/debug/pprof/block",
				"mutex": "/debug/pprof/mutex",
				"profile": "/debug/pprof/profile?seconds=30",
				"trace": "/debug/pprof/trace?seconds=5",
				"health": "/health"
			}
		}`, ServiceVersion, time.Now().Format(time.RFC3339), "go1.22")
		w.Write([]byte(info))
	})

	server := &http.Server{
		Addr:    fmt.Sprintf("%s:%s", config.Host, config.Port),
		Handler: mux,
		// Security settings
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  30 * time.Second,
	}

	return &PprofServer{
		server: server,
		config: config,
	}
}

// Start starts the pprof server
func (ps *PprofServer) Start(ctx context.Context) error {
	if !ps.config.Enabled || ps.server == nil {
		slog.Info("pprof server disabled")
		return nil
	}

	slog.Info("Starting pprof server",
		"addr", ps.server.Addr,
		"endpoints", map[string]string{
			"index": fmt.Sprintf("http://%s/debug/pprof/", ps.server.Addr),
			"info":  fmt.Sprintf("http://%s/debug/info", ps.server.Addr),
		})

	// Start server in goroutine
	go func() {
		if err := ps.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("pprof server failed", "error", err)
		}
	}()

	return nil
}

// Stop stops the pprof server gracefully
func (ps *PprofServer) Stop(ctx context.Context) error {
	if ps.server == nil {
		return nil
	}

	slog.Info("Stopping pprof server")

	// Create shutdown context with timeout
	shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return ps.server.Shutdown(shutdownCtx)
}

// IsEnabled returns whether pprof is enabled
func (ps *PprofServer) IsEnabled() bool {
	return ps.config.Enabled
}

// GetAddr returns the server address
func (ps *PprofServer) GetAddr() string {
	if ps.server != nil {
		return ps.server.Addr
	}
	return ""
}

// Usage instructions for pprof
const PprofUsage = `
pprof Debug Endpoints:

Basic Profiling:
  GET  /debug/pprof/           - Index of available profiles
  GET  /debug/info             - Service information and available endpoints
  GET  /health                 - Health check endpoint

CPU Profiling:
  GET  /debug/pprof/profile?seconds=30    - 30-second CPU profile
  
Memory Profiling:
  GET  /debug/pprof/heap                  - Heap memory profile
  GET  /debug/pprof/allocs                - Memory allocation profile
  
Goroutine and Blocking:
  GET  /debug/pprof/goroutine             - Stack traces of all current goroutines
  GET  /debug/pprof/block                 - Stack traces that led to blocking
  GET  /debug/pprof/mutex                 - Stack traces of holders of contended mutexes

Execution Tracing:
  GET  /debug/pprof/trace?seconds=5       - 5-second execution trace

Command Line Tools:
  go tool pprof http://localhost:6060/debug/pprof/profile?seconds=30
  go tool pprof http://localhost:6060/debug/pprof/heap
  go tool trace http://localhost:6060/debug/pprof/trace?seconds=5

Interactive Analysis:
  # Start interactive pprof session
  go tool pprof -http=:8080 http://localhost:6060/debug/pprof/profile?seconds=30
  
  # Generate flame graph
  go tool pprof -http=:8080 profile.pb.gz

Security Note: 
pprof endpoints are only available when explicitly enabled and should only be 
exposed on internal networks or localhost in production environments.
`
