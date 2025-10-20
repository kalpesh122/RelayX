package main

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"github.com/relayx/internal/config"
	"github.com/relayx/internal/server"
	"github.com/relayx/pkg/comp/anchor"
	"github.com/relayx/pkg/comp/auth"
	"github.com/relayx/pkg/comp/controls"
	"github.com/relayx/pkg/comp/evidence"
	"github.com/relayx/pkg/comp/pack"
	"github.com/relayx/pkg/comp/policy"
	"github.com/relayx/pkg/comp/risk"
	"github.com/relayx/pkg/comp/store"
)

type ComplianceServer struct {
	*server.Server
	store    *store.Store
	policy   *policy.Engine
	controls *controls.Runner
	evidence *evidence.Service
	pack     *pack.Builder
	risk     *risk.Calculator
	auth     *auth.AuthService
	anchor   *anchor.Client
}

func main() {
	ctx := context.Background()
	
	compServer, err := NewComplianceServer(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create server: %v\n", err)
		os.Exit(1)
	}
	defer compServer.Close()
	
	port := server.GetPort()
	srv := &http.Server{
		Addr:    ":" + port,
		Handler: compServer.Router,
	}
	
	if err := server.RunServerWithGracefulShutdown(srv, "ComplianceHub API"); err != nil {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		os.Exit(1)
	}
}

func NewComplianceServer(ctx context.Context) (*ComplianceServer, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	
	db, err := server.NewDatabaseConnection(ctx, cfg.PostgresDSN)
	if err != nil {
		return nil, fmt.Errorf("database connection failed: %w", err)
	}
	
	redisClient, err := server.NewRedisConnection(ctx, cfg.RedisURL)
	if err != nil {
		fmt.Printf("Redis connection failed, continuing without cache: %v\n", err)
		redisClient = nil
	}
	
	store := store.New(db)
	policyEngine := policy.New(store)
	controlRunner := controls.New(store)
	riskCalc := risk.New(store)
	
	hmacSecret := os.Getenv("API_AUTH_HMAC_SECRET")
	auditorSecret := os.Getenv("AUDITOR_TOKEN_SECRET")
	if hmacSecret == "" || auditorSecret == "" {
		return nil, fmt.Errorf("API_AUTH_HMAC_SECRET and AUDITOR_TOKEN_SECRET environment variables required")
	}
	authService := auth.New(hmacSecret, auditorSecret, store)
	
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
	
	var anchorClient *anchor.Client
	if trustmeshURL := os.Getenv("TRUSTMESH_URL"); trustmeshURL != "" {
		anchorClient = anchor.New(trustmeshURL, os.Getenv("TRUSTMESH_API_KEY"))
	}
	
	packSigner := os.Getenv("PACK_SIGNER")
	if packSigner == "" {
		packSigner = "veriduct-compliance-v1"
	}
	packBuilder := pack.New(store, anchorClient, packSigner)
	
	baseServer := &server.Server{
		Router: server.SetupRouter(),
		DB:     db,
		Redis:  redisClient,
		Config: cfg,
	}
	
	compServer := &ComplianceServer{
		Server:   baseServer,
		store:    store,
		policy:   policyEngine,
		controls: controlRunner,
		evidence: evidenceService,
		pack:     packBuilder,
		risk:     riskCalc,
		auth:     authService,
		anchor:   anchorClient,
	}
	
	compServer.setupRoutes()
	
	return compServer, nil
}

func (s *ComplianceServer) setupRoutes() {
	s.Router.GET("/health", s.healthCheck)
	s.Router.GET("/ready", s.readyCheck)
	
	v1 := s.Router.Group("/v1/compliance")
	
	public := v1.Group("")
	public.Use(s.auth.OptionalAuth())
	{
		public.GET("/frameworks", s.getFrameworks)
	}
	
	api := v1.Group("")
	api.Use(s.auth.HMACMiddleware())
	{
		api.GET("/controls", s.getControls)
		api.POST("/controls/:key/run", s.runControl)
		api.GET("/status/summary", s.getStatusSummary)
		api.GET("/violations", s.getViolations)
		
		api.GET("/policies", s.getPolicies)
		api.PUT("/policies/:id", s.updatePolicy)
		api.POST("/preflight", s.preflight)
		
		api.POST("/evidence/collect", s.collectEvidence)
		api.GET("/evidence/:id", s.getEvidence)
		
		api.POST("/audit-packs", s.createAuditPack)
		api.GET("/audit-packs/:id", s.getAuditPack)
		
		api.GET("/vendors", s.getVendors)
		api.POST("/vendors", s.createVendor)
		api.POST("/dpia", s.createDPIA)
		
		api.POST("/auditors/sessions", s.createAuditorSession)
		api.DELETE("/auditors/sessions/:id", s.deleteAuditorSession)
	}
	
	auditor := v1.Group("/audit")
	auditor.Use(s.auth.AuditorMiddleware())
	{
		auditor.GET("/frameworks", s.getFrameworks)
		auditor.GET("/controls", s.getControls)
		auditor.GET("/status/summary", s.getStatusSummary)
		auditor.GET("/audit-packs/:id", s.getAuditPack)
		auditor.GET("/evidence/:id", s.getEvidence)
	}
}

