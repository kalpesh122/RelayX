package vendors

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var (
	tracer = otel.Tracer("trace/vendors")
	meter  = otel.Meter("trace/vendors")
)

// Vendor represents a downstream vendor
type Vendor struct {
	VendorID        string                 `json:"vendor_id" db:"vendor_id"`
	Name            string                 `json:"name" db:"name"`
	ErasureAPIKind  string                 `json:"erasure_api_kind" db:"erasure_api_kind"`
	AuthConfig      map[string]interface{} `json:"auth_cfg" db:"auth_cfg"`
	CreatedAt       time.Time              `json:"created_at" db:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at" db:"updated_at"`
}

// EndpointMapping represents endpoint to vendor mapping
type EndpointMapping struct {
	EndpointID string    `json:"endpoint_id" db:"endpoint_id"`
	VendorID   string    `json:"vendor_id" db:"vendor_id"`
	CreatedAt  time.Time `json:"created_at" db:"created_at"`
}

// Registry manages vendor catalog and endpoint mappings with caching
type Registry struct {
	db *pgxpool.Pool

	// In-memory cache
	mu            sync.RWMutex
	vendorCache   map[string]*Vendor
	endpointCache map[string]string // endpoint_id -> vendor_id
	lastRefresh   time.Time

	// Cache configuration
	cacheTTL time.Duration

	// Metrics
	cacheHits   metric.Int64Counter
	cacheMisses metric.Int64Counter
	cacheSize   metric.Int64Gauge
}

// New creates a new vendor registry
func New(db *pgxpool.Pool) (*Registry, error) {
	cacheHits, err := meter.Int64Counter(
		"trace_vendor_cache_hits_total",
		metric.WithDescription("Total number of vendor cache hits"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cache hits counter")
	}

	cacheMisses, err := meter.Int64Counter(
		"trace_vendor_cache_misses_total",
		metric.WithDescription("Total number of vendor cache misses"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cache misses counter")
	}

	cacheSize, err := meter.Int64Gauge(
		"trace_vendor_cache_size",
		metric.WithDescription("Current size of vendor cache"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cache size gauge")
	}

	registry := &Registry{
		db:            db,
		vendorCache:   make(map[string]*Vendor),
		endpointCache: make(map[string]string),
		cacheTTL:      5 * time.Minute, // 5 minute cache TTL
		cacheHits:     cacheHits,
		cacheMisses:   cacheMisses,
		cacheSize:     cacheSize,
	}

	// Pre-populate cache
	if err := registry.RefreshCache(context.Background()); err != nil {
		// Non-fatal - continue without cache
	}

	return registry, nil
}

// CreateVendor creates a new vendor entry
func (r *Registry) CreateVendor(ctx context.Context, vendor *Vendor) error {
	ctx, span := tracer.Start(ctx, "create_vendor")
	defer span.End()

	span.SetAttributes(
		attribute.String("vendor_id", vendor.VendorID),
		attribute.String("name", vendor.Name),
		attribute.String("api_kind", vendor.ErasureAPIKind),
	)

	authConfigJSON, err := json.Marshal(vendor.AuthConfig)
	if err != nil {
		return errors.Wrap(err, "failed to marshal auth config")
	}

	query := `
		INSERT INTO vendor_catalog (vendor_id, name, erasure_api_kind, auth_cfg)
		VALUES ($1, $2, $3, $4)
		RETURNING created_at, updated_at`

	err = r.db.QueryRow(ctx, query,
		vendor.VendorID,
		vendor.Name,
		vendor.ErasureAPIKind,
		authConfigJSON,
	).Scan(&vendor.CreatedAt, &vendor.UpdatedAt)

	if err != nil {
		span.RecordError(err)
		return errors.Wrap(err, "failed to create vendor")
	}

	// Update cache
	r.mu.Lock()
	r.vendorCache[vendor.VendorID] = vendor
	r.cacheSize.Record(ctx, int64(len(r.vendorCache)))
	r.mu.Unlock()

	return nil
}

// UpdateVendor updates an existing vendor
func (r *Registry) UpdateVendor(ctx context.Context, vendor *Vendor) error {
	ctx, span := tracer.Start(ctx, "update_vendor")
	defer span.End()

	span.SetAttributes(attribute.String("vendor_id", vendor.VendorID))

	authConfigJSON, err := json.Marshal(vendor.AuthConfig)
	if err != nil {
		return errors.Wrap(err, "failed to marshal auth config")
	}

	query := `
		UPDATE vendor_catalog 
		SET name = $2, erasure_api_kind = $3, auth_cfg = $4, updated_at = NOW()
		WHERE vendor_id = $1
		RETURNING updated_at`

	err = r.db.QueryRow(ctx, query,
		vendor.VendorID,
		vendor.Name,
		vendor.ErasureAPIKind,
		authConfigJSON,
	).Scan(&vendor.UpdatedAt)

	if err != nil {
		span.RecordError(err)
		return errors.Wrap(err, "failed to update vendor")
	}

	// Update cache
	r.mu.Lock()
	r.vendorCache[vendor.VendorID] = vendor
	r.mu.Unlock()

	return nil
}

// GetVendor retrieves a vendor by ID
func (r *Registry) GetVendor(ctx context.Context, vendorID string) (*Vendor, error) {
	ctx, span := tracer.Start(ctx, "get_vendor")
	defer span.End()

	span.SetAttributes(attribute.String("vendor_id", vendorID))

	// Check cache first
	if vendor := r.getCachedVendor(vendorID); vendor != nil {
		r.cacheHits.Add(ctx, 1)
		span.SetAttributes(attribute.Bool("cache_hit", true))
		return vendor, nil
	}

	r.cacheMisses.Add(ctx, 1)
	span.SetAttributes(attribute.Bool("cache_hit", false))

	// Query database
	query := `
		SELECT vendor_id, name, erasure_api_kind, auth_cfg, created_at, updated_at
		FROM vendor_catalog
		WHERE vendor_id = $1`

	var vendor Vendor
	var authConfigJSON []byte

	err := r.db.QueryRow(ctx, query, vendorID).Scan(
		&vendor.VendorID,
		&vendor.Name,
		&vendor.ErasureAPIKind,
		&authConfigJSON,
		&vendor.CreatedAt,
		&vendor.UpdatedAt,
	)

	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "failed to get vendor")
	}

	// Unmarshal auth config
	if err := json.Unmarshal(authConfigJSON, &vendor.AuthConfig); err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal auth config")
	}

	// Cache the result
	r.mu.Lock()
	r.vendorCache[vendorID] = &vendor
	r.mu.Unlock()

	return &vendor, nil
}

// ListVendors retrieves all vendors
func (r *Registry) ListVendors(ctx context.Context) ([]*Vendor, error) {
	ctx, span := tracer.Start(ctx, "list_vendors")
	defer span.End()

	query := `
		SELECT vendor_id, name, erasure_api_kind, auth_cfg, created_at, updated_at
		FROM vendor_catalog
		ORDER BY name ASC`

	rows, err := r.db.Query(ctx, query)
	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "failed to list vendors")
	}
	defer rows.Close()

	var vendors []*Vendor
	for rows.Next() {
		var vendor Vendor
		var authConfigJSON []byte

		err := rows.Scan(
			&vendor.VendorID,
			&vendor.Name,
			&vendor.ErasureAPIKind,
			&authConfigJSON,
			&vendor.CreatedAt,
			&vendor.UpdatedAt,
		)

		if err != nil {
			span.RecordError(err)
			continue
		}

		// Unmarshal auth config
		if err := json.Unmarshal(authConfigJSON, &vendor.AuthConfig); err != nil {
			continue
		}

		vendors = append(vendors, &vendor)
	}

	span.SetAttributes(attribute.Int("vendor_count", len(vendors)))

	return vendors, nil
}

// CreateEndpointMapping creates a mapping from endpoint to vendor
func (r *Registry) CreateEndpointMapping(ctx context.Context, endpointID, vendorID string) error {
	ctx, span := tracer.Start(ctx, "create_endpoint_mapping")
	defer span.End()

	span.SetAttributes(
		attribute.String("endpoint_id", endpointID),
		attribute.String("vendor_id", vendorID),
	)

	query := `
		INSERT INTO endpoint_vendor_map (endpoint_id, vendor_id)
		VALUES ($1, $2)
		ON CONFLICT (endpoint_id) 
		DO UPDATE SET vendor_id = $2`

	_, err := r.db.Exec(ctx, query, endpointID, vendorID)
	if err != nil {
		span.RecordError(err)
		return errors.Wrap(err, "failed to create endpoint mapping")
	}

	// Update cache
	r.mu.Lock()
	r.endpointCache[endpointID] = vendorID
	r.mu.Unlock()

	return nil
}

// GetVendorForEndpoint retrieves the vendor ID for an endpoint
func (r *Registry) GetVendorForEndpoint(ctx context.Context, endpointID string) (string, error) {
	ctx, span := tracer.Start(ctx, "get_vendor_for_endpoint")
	defer span.End()

	span.SetAttributes(attribute.String("endpoint_id", endpointID))

	// Check cache first
	if vendorID := r.getCachedEndpointMapping(endpointID); vendorID != "" {
		r.cacheHits.Add(ctx, 1)
		span.SetAttributes(attribute.Bool("cache_hit", true))
		return vendorID, nil
	}

	r.cacheMisses.Add(ctx, 1)
	span.SetAttributes(attribute.Bool("cache_hit", false))

	// Query database
	query := `SELECT vendor_id FROM endpoint_vendor_map WHERE endpoint_id = $1`

	var vendorID string
	err := r.db.QueryRow(ctx, query, endpointID).Scan(&vendorID)
	if err != nil {
		span.RecordError(err)
		return "", errors.Wrap(err, "failed to get vendor for endpoint")
	}

	// Cache the result
	r.mu.Lock()
	r.endpointCache[endpointID] = vendorID
	r.mu.Unlock()

	return vendorID, nil
}

// RefreshCache reloads the cache from database
func (r *Registry) RefreshCache(ctx context.Context) error {
	ctx, span := tracer.Start(ctx, "refresh_cache")
	defer span.End()

	// Load vendors
	vendors, err := r.ListVendors(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to load vendors for cache")
	}

	// Load endpoint mappings
	mappingQuery := `SELECT endpoint_id, vendor_id FROM endpoint_vendor_map`
	rows, err := r.db.Query(ctx, mappingQuery)
	if err != nil {
		return errors.Wrap(err, "failed to load endpoint mappings")
	}
	defer rows.Close()

	endpointMappings := make(map[string]string)
	for rows.Next() {
		var endpointID, vendorID string
		if err := rows.Scan(&endpointID, &vendorID); err != nil {
			continue
		}
		endpointMappings[endpointID] = vendorID
	}

	// Update cache atomically
	r.mu.Lock()
	r.vendorCache = make(map[string]*Vendor)
	for _, vendor := range vendors {
		r.vendorCache[vendor.VendorID] = vendor
	}
	r.endpointCache = endpointMappings
	r.lastRefresh = time.Now()
	r.mu.Unlock()

	r.cacheSize.Record(ctx, int64(len(vendors)))

	span.SetAttributes(
		attribute.Int("vendor_count", len(vendors)),
		attribute.Int("mapping_count", len(endpointMappings)),
	)

	return nil
}

// getCachedVendor retrieves a vendor from cache
func (r *Registry) getCachedVendor(vendorID string) *Vendor {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Check if cache is stale
	if time.Since(r.lastRefresh) > r.cacheTTL {
		return nil
	}

	return r.vendorCache[vendorID]
}

// getCachedEndpointMapping retrieves an endpoint mapping from cache
func (r *Registry) getCachedEndpointMapping(endpointID string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Check if cache is stale
	if time.Since(r.lastRefresh) > r.cacheTTL {
		return ""
	}

	return r.endpointCache[endpointID]
}

// StartCacheRefreshWorker starts a background worker to refresh cache periodically
func (r *Registry) StartCacheRefreshWorker(ctx context.Context) {
	ticker := time.NewTicker(r.cacheTTL / 2) // Refresh every half TTL
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := r.RefreshCache(ctx); err != nil {
				// Log error but continue
			}
		case <-ctx.Done():
			return
		}
	}
}