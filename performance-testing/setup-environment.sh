#!/bin/bash
# RelayX Performance Testing Environment Setup
# This script sets up the complete performance testing infrastructure

set -e

echo "🚀 RelayX Performance Testing Infrastructure Setup"
echo "=================================================="

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

log_info() {
    echo -e "${BLUE}[INFO]${NC} $1"
}

log_success() {
    echo -e "${GREEN}[SUCCESS]${NC} $1"
}

log_warning() {
    echo -e "${YELLOW}[WARNING]${NC} $1"
}

log_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

# Check prerequisites
log_info "Checking prerequisites..."

# Check if Docker is running
if ! docker info >/dev/null 2>&1; then
    log_error "Docker is not running. Please start Docker first."
    exit 1
fi
log_success "Docker is running"

# Create performance testing namespace
log_info "Setting up performance testing environment..."

# Create Docker network for services
docker network create relayx-perf-network 2>/dev/null || log_warning "Network already exists"

# Start PostgreSQL for testing
log_info "Starting PostgreSQL database..."
docker run -d \
    --name relayx-postgres-perf \
    --network relayx-perf-network \
    -e POSTGRES_DB=relayx_test \
    -e POSTGRES_USER=relayx \
    -e POSTGRES_PASSWORD=testpass123 \
    -p 5433:5432 \
    postgres:14-alpine 2>/dev/null || log_warning "PostgreSQL already running"

# Start Redis for caching
log_info "Starting Redis cache..."
docker run -d \
    --name relayx-redis-perf \
    --network relayx-perf-network \
    -p 6380:6379 \
    redis:7-alpine 2>/dev/null || log_warning "Redis already running"

# Wait for databases to be ready
log_info "Waiting for databases to be ready..."
sleep 10

# Start monitoring stack
log_info "Starting monitoring infrastructure..."

# Prometheus
docker run -d \
    --name relayx-prometheus \
    --network relayx-perf-network \
    -p 9090:9090 \
    -v $(pwd)/monitoring/prometheus.yml:/etc/prometheus/prometheus.yml \
    prom/prometheus:latest 2>/dev/null || log_warning "Prometheus already running"

# Grafana
docker run -d \
    --name relayx-grafana \
    --network relayx-perf-network \
    -p 3000:3000 \
    -e GF_SECURITY_ADMIN_PASSWORD=admin123 \
    grafana/grafana:latest 2>/dev/null || log_warning "Grafana already running"

# InfluxDB for K6 metrics
docker run -d \
    --name relayx-influxdb \
    --network relayx-perf-network \
    -p 8086:8086 \
    -e INFLUXDB_DB=k6 \
    -e INFLUXDB_HTTP_AUTH_ENABLED=false \
    influxdb:1.8-alpine 2>/dev/null || log_warning "InfluxDB already running"

# Start RelayX services for testing
log_info "Starting RelayX services..."

# Build and start ComplianceHub
docker run -d \
    --name relayx-compliancehub \
    --network relayx-perf-network \
    -p 8081:8080 \
    -e DATABASE_URL=postgres://relayx:testpass123@relayx-postgres-perf:5432/relayx_test \
    -e REDIS_URL=redis://relayx-redis-perf:6379 \
    golang:1.21-alpine sh -c '
        apk add --no-cache git && \
        go mod init compliancehub && \
        echo "package main
import (
    \"encoding/json\"
    \"fmt\"
    \"log\"
    \"net/http\"
    \"time\"
    \"math/rand\"
)

type FrameworkResponse struct {
    ID          string \`json:\"id\"\`
    Name        string \`json:\"name\"\`
    Version     string \`json:\"version\"\`
    Status      string \`json:\"status\"\`
    Controls    int    \`json:\"controls\"\`
    LastUpdated string \`json:\"last_updated\"\`
}

func frameworksHandler(w http.ResponseWriter, r *http.Request) {
    // Simulate processing time
    time.Sleep(time.Duration(rand.Intn(100)) * time.Millisecond)
    
    frameworks := []FrameworkResponse{
        {ID: \"soc2\", Name: \"SOC 2 Type II\", Version: \"2017\", Status: \"active\", Controls: 125, LastUpdated: time.Now().Format(time.RFC3339)},
        {ID: \"gdpr\", Name: \"GDPR\", Version: \"2018\", Status: \"active\", Controls: 89, LastUpdated: time.Now().Format(time.RFC3339)},
        {ID: \"hipaa\", Name: \"HIPAA\", Version: \"2013\", Status: \"active\", Controls: 156, LastUpdated: time.Now().Format(time.RFC3339)},
    }
    
    w.Header().Set(\"Content-Type\", \"application/json\")
    json.NewEncoder(w).Encode(map[string]interface{}{\"frameworks\": frameworks})
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
    w.Header().Set(\"Content-Type\", \"application/json\")
    json.NewEncoder(w).Encode(map[string]string{\"status\": \"healthy\", \"service\": \"compliancehub\"})
}

func evidenceHandler(w http.ResponseWriter, r *http.Request) {
    // Simulate file processing
    time.Sleep(time.Duration(rand.Intn(500)) * time.Millisecond)
    
    w.Header().Set(\"Content-Type\", \"application/json\")
    json.NewEncoder(w).Encode(map[string]interface{}{
        \"upload_id\": fmt.Sprintf(\"evidence_%d\", rand.Intn(10000)),
        \"status\": \"processed\",
        \"timestamp\": time.Now().Format(time.RFC3339),
    })
}

func main() {
    http.HandleFunc(\"/v1/compliance/frameworks\", frameworksHandler)
    http.HandleFunc(\"/v1/compliance/health\", healthHandler)
    http.HandleFunc(\"/v1/compliance/evidence\", evidenceHandler)
    
    log.Println(\"ComplianceHub starting on :8080\")
    log.Fatal(http.ListenAndServe(\":8080\", nil))
}" > main.go && go run main.go' 2>/dev/null || log_warning "ComplianceHub already running"

# Start RevenueGrid
docker run -d \
    --name relayx-revenuegrid \
    --network relayx-perf-network \
    -p 8082:8080 \
    -e DATABASE_URL=postgres://relayx:testpass123@relayx-postgres-perf:5432/relayx_test \
    -e REDIS_URL=redis://relayx-redis-perf:6379 \
    golang:1.21-alpine sh -c '
        apk add --no-cache git && \
        go mod init revenuegrid && \
        echo "package main
import (
    \"encoding/json\"
    \"log\"
    \"net/http\"
    \"time\"
    \"math/rand\"
    \"fmt\"
)

func usageEventsHandler(w http.ResponseWriter, r *http.Request) {
    // Simulate high-volume processing
    time.Sleep(time.Duration(rand.Intn(50)) * time.Millisecond)
    
    w.Header().Set(\"Content-Type\", \"application/json\")
    json.NewEncoder(w).Encode(map[string]interface{}{
        \"event_id\": fmt.Sprintf(\"evt_%d\", rand.Intn(100000)),
        \"processed\": true,
        \"timestamp\": time.Now().Format(time.RFC3339),
    })
}

func billingHandler(w http.ResponseWriter, r *http.Request) {
    // Simulate billing calculation
    time.Sleep(time.Duration(rand.Intn(300)) * time.Millisecond)
    
    w.Header().Set(\"Content-Type\", \"application/json\")
    json.NewEncoder(w).Encode(map[string]interface{}{
        \"invoice_id\": fmt.Sprintf(\"inv_%d\", rand.Intn(10000)),
        \"amount\": rand.Float64() * 1000,
        \"status\": \"generated\",
        \"timestamp\": time.Now().Format(time.RFC3339),
    })
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
    w.Header().Set(\"Content-Type\", \"application/json\")
    json.NewEncoder(w).Encode(map[string]string{\"status\": \"healthy\", \"service\": \"revenuegrid\"})
}

func main() {
    http.HandleFunc(\"/v1/revenue/usage-events\", usageEventsHandler)
    http.HandleFunc(\"/v1/revenue/billing\", billingHandler)
    http.HandleFunc(\"/v1/revenue/health\", healthHandler)
    
    log.Println(\"RevenueGrid starting on :8080\")
    log.Fatal(http.ListenAndServe(\":8080\", nil))
}" > main.go && go run main.go' 2>/dev/null || log_warning "RevenueGrid already running"

# Wait for services to start
log_info "Waiting for services to initialize..."
sleep 15

# Verify services are running
log_info "Verifying service health..."

check_service() {
    local service_name=$1
    local url=$2
    
    if curl -s $url >/dev/null 2>&1; then
        log_success "$service_name is healthy"
        return 0
    else
        log_error "$service_name is not responding"
        return 1
    fi
}

check_service "PostgreSQL" "http://localhost:5433"
check_service "Redis" "http://localhost:6380"
check_service "Prometheus" "http://localhost:9090"
check_service "Grafana" "http://localhost:3000"
check_service "InfluxDB" "http://localhost:8086/ping"
check_service "ComplianceHub" "http://localhost:8081/v1/compliance/health"
check_service "RevenueGrid" "http://localhost:8082/v1/revenue/health"

log_success "Performance testing environment is ready!"
echo ""
echo "📊 Access Points:"
echo "   Grafana:      http://localhost:3000 (admin/admin123)"
echo "   Prometheus:   http://localhost:9090"
echo "   InfluxDB:     http://localhost:8086"
echo "   ComplianceHub: http://localhost:8081"
echo "   RevenueGrid:   http://localhost:8082"
echo ""
echo "🔥 Ready to run performance tests!"