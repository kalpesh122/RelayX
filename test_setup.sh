#!/bin/bash

# RelayX Testing Setup Script
# Sets up test environment and runs comprehensive tests

set -e

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

log() {
    echo -e "${BLUE}[$(date +'%Y-%m-%d %H:%M:%S')] $1${NC}"
}

success() {
    echo -e "${GREEN}✅ $1${NC}"
}

error() {
    echo -e "${RED}❌ $1${NC}"
}

warning() {
    echo -e "${YELLOW}⚠️  $1${NC}"
}

# Check prerequisites
check_prerequisites() {
    log "Checking prerequisites..."
    
    # Check Docker
    if ! command -v docker &> /dev/null; then
        error "Docker is not installed"
        exit 1
    fi
    
    # Check Docker Compose
    if ! docker compose version &> /dev/null; then
        error "Docker Compose is not available"
        exit 1
    fi
    
    # Check curl
    if ! command -v curl &> /dev/null; then
        error "curl is not installed"
        exit 1
    fi
    
    # Check jq for JSON processing
    if ! command -v jq &> /dev/null; then
        warning "jq not installed - JSON output won't be formatted"
    fi
    
    success "Prerequisites check passed"
}

# Setup test environment
setup_test_env() {
    log "Setting up test environment..."
    
    # Create test environment file
    cat > .env.test << EOF
# Test Environment Configuration
RELAYX_ENV=test
RELAYX_LOG_LEVEL=debug

# Database
PG_DSN=postgres://relayx:relayx_password@localhost:5432/relayx?sslmode=disable
DATABASE_URL=postgres://relayx:relayx_password@localhost:5432/relayx?sslmode=disable

# Redis
REDIS_URL=redis://localhost:6379/0

# Authentication
API_AUTH_HMAC_SECRET=test-hmac-secret-for-api-auth
AUDITOR_TOKEN_SECRET=test-auditor-token-secret
ADMIN_API_TOKEN=admin-token-789

# Storage
STORAGE_BACKEND=fs
FS_PATH=/tmp/relayx-test-storage

# API Settings
API_BASE_URL=http://localhost:8080
MAX_AUDITOR_SESSION_HOURS=72
PACK_SIGNER=test-compliance-signer

# TrustMesh
TRUSTMESH_URL=http://localhost:8082
TRUSTMESH_API_KEY=test-trustmesh-key

# Service Ports
COMP_API_PORT=8080
REV_API_PORT=8081
TRACE_API_PORT=8082
CONTRACT_API_PORT=8083
TRUSTMESH_API_PORT=8084
EOF

    success "Test environment setup complete"
}

# Start infrastructure services
start_infrastructure() {
    log "Starting infrastructure services..."
    
    # Start PostgreSQL and Redis
    docker compose up -d postgres redis
    
    # Wait for services to be healthy
    log "Waiting for infrastructure to be ready..."
    
    local max_attempts=30
    local attempt=1
    
    while [[ $attempt -le $max_attempts ]]; do
        if docker compose exec postgres pg_isready -U relayx -d relayx >/dev/null 2>&1 && \
           docker compose exec redis redis-cli ping >/dev/null 2>&1; then
            success "Infrastructure is ready"
            return 0
        fi
        
        log "Attempt $attempt/$max_attempts - Infrastructure not ready yet..."
        sleep 2
        ((attempt++))
    done
    
    error "Infrastructure failed to start within timeout"
    return 1
}

# Run database migrations
run_migrations() {
    log "Running database migrations..."
    
    # Check if migration files exist
    if [[ -d "migrations" ]]; then
        # Use migrate tool if available
        if command -v migrate &> /dev/null; then
            migrate -path migrations -database "$DATABASE_URL" up
            success "Database migrations completed"
        else
            warning "migrate tool not found - you may need to run migrations manually"
        fi
    else
        warning "No migrations directory found"
    fi
}

# Create test data
create_test_data() {
    log "Creating test data..."
    
    # Create SQL for test data
    cat > test_data.sql << 'EOF'
-- Test data for RelayX services

-- ComplianceHub test data
INSERT INTO compliance_frameworks (key, name, description) VALUES 
('soc2', 'SOC 2 Type II', 'SOC 2 Type II compliance framework'),
('gdpr', 'GDPR', 'General Data Protection Regulation'),
('hipaa', 'HIPAA', 'Health Insurance Portability and Accountability Act')
ON CONFLICT (key) DO NOTHING;

INSERT INTO compliance_controls (key, framework_key, name, description) VALUES 
('access_control', 'soc2', 'Access Control Management', 'Manage user access controls'),
('data_encryption', 'soc2', 'Data Encryption', 'Encrypt data at rest and in transit'),
('audit_logging', 'soc2', 'Audit Logging', 'Maintain comprehensive audit logs')
ON CONFLICT (key) DO NOTHING;

-- RevenueGrid test data
INSERT INTO customers (id, tenant_id, name, email) VALUES 
('550e8400-e29b-41d4-a716-446655440000', 'test-tenant-123', 'Test Customer', 'test@example.com')
ON CONFLICT (id) DO NOTHING;

INSERT INTO features (id, name, description) VALUES 
('api_calls', 'API Calls', 'Number of API calls made'),
('storage', 'Storage', 'Amount of storage used'),
('users', 'Users', 'Number of active users')
ON CONFLICT (id) DO NOTHING;

-- TraceGraph test data
INSERT INTO vendors (vendor_id, name, erasure_api_kind, auth_config) VALUES 
('salesforce', 'Salesforce CRM', 'rest', '{"type": "oauth2"}'),
('hubspot', 'HubSpot', 'rest', '{"type": "api_key"}')
ON CONFLICT (vendor_id) DO NOTHING;

EOF

    # Execute test data SQL
    if docker compose exec postgres psql -U relayx -d relayx -f /dev/stdin < test_data.sql >/dev/null 2>&1; then
        success "Test data created successfully"
    else
        warning "Failed to create test data - tables may not exist yet"
    fi
    
    rm -f test_data.sql
}

# Function to test if a service is responsive
test_service_health() {
    local service_name="$1"
    local port="$2"
    local max_attempts=30
    local attempt=1
    
    log "Testing $service_name health on port $port..."
    
    while [[ $attempt -le $max_attempts ]]; do
        if curl -s "http://localhost:$port/health" >/dev/null 2>&1; then
            success "$service_name is healthy"
            return 0
        fi
        
        log "Attempt $attempt/$max_attempts - $service_name not ready..."
        sleep 2
        ((attempt++))
    done
    
    error "$service_name failed health check"
    return 1
}

# Main test execution
run_comprehensive_tests() {
    log "Running comprehensive API tests..."
    
    # Set environment variables for tests
    export BASE_URL="http://localhost:8080"
    export TENANT_ID="test-tenant-123"
    export API_TOKEN="test-token-456"
    export ADMIN_TOKEN="admin-token-789"
    
    # Run the flow tests
    if [[ -f "test_flows.sh" ]]; then
        ./test_flows.sh all
    else
        error "test_flows.sh not found"
        return 1
    fi
}

# Load testing
run_load_tests() {
    log "Running load tests..."
    
    # Simple load test with curl
    log "Testing concurrent requests..."
    
    local concurrent_requests=10
    local total_requests=100
    
    for i in $(seq 1 $concurrent_requests); do
        {
            for j in $(seq 1 $((total_requests / concurrent_requests))); do
                curl -s "http://localhost:8080/health" >/dev/null
            done
        } &
    done
    
    wait
    success "Load test completed"
}

# Cleanup function
cleanup() {
    log "Cleaning up test environment..."
    
    # Stop all services
    docker compose down
    
    # Remove test files
    rm -f .env.test
    rm -f test_data.sql
    
    success "Cleanup complete"
}

# Trap cleanup on exit
trap cleanup EXIT

# Main execution
main() {
    case "${1:-setup}" in
        "setup")
            check_prerequisites
            setup_test_env
            start_infrastructure
            run_migrations
            create_test_data
            success "Test environment setup complete!"
            ;;
        "test")
            run_comprehensive_tests
            ;;
        "load")
            run_load_tests
            ;;
        "health")
            test_service_health "ComplianceHub" "8080"
            test_service_health "RevenueGrid" "8081"
            test_service_health "TraceGraph" "8082"
            ;;
        "all")
            check_prerequisites
            setup_test_env
            start_infrastructure
            run_migrations
            create_test_data
            
            # Wait a bit for services to stabilize
            sleep 5
            
            run_comprehensive_tests
            run_load_tests
            ;;
        "cleanup")
            cleanup
            ;;
        "help"|"-h"|"--help")
            echo "Usage: $0 [command]"
            echo "Commands:"
            echo "  setup    - Setup test environment (default)"
            echo "  test     - Run comprehensive API tests"
            echo "  load     - Run load tests"
            echo "  health   - Check service health"
            echo "  all      - Setup and run all tests"
            echo "  cleanup  - Clean up test environment"
            echo "  help     - Show this help"
            ;;
        *)
            error "Unknown command: $1"
            echo "Run '$0 help' for usage information"
            exit 1
            ;;
    esac
}

# Execute main function
main "$@"