#!/bin/bash

# RelayX Backend Health Monitor
# Comprehensive infrastructure health checking and monitoring

set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
PURPLE='\033[0;35m'
CYAN='\033[0;36m'
NC='\033[0m' # No Color

# Health check results
TOTAL_CHECKS=0
PASSED_CHECKS=0
FAILED_CHECKS=0
WARNINGS=0

log() {
    echo -e "${BLUE}[$(date +'%Y-%m-%d %H:%M:%S')] $1${NC}"
}

success() {
    echo -e "${GREEN}✅ $1${NC}"
    ((PASSED_CHECKS++))
}

error() {
    echo -e "${RED}❌ $1${NC}"
    ((FAILED_CHECKS++))
}

warning() {
    echo -e "${YELLOW}⚠️  $1${NC}"
    ((WARNINGS++))
}

info() {
    echo -e "${CYAN}ℹ️  $1${NC}"
}

# Helper function to check service health
check_service() {
    local service_name="$1"
    local check_command="$2"
    local description="$3"
    
    ((TOTAL_CHECKS++))
    log "Checking $service_name: $description"
    
    if eval "$check_command" >/dev/null 2>&1; then
        success "$service_name is healthy"
        return 0
    else
        error "$service_name is not healthy: $description"
        return 1
    fi
}

# Check if a port is listening
check_port() {
    local port="$1"
    local service="$2"
    
    ((TOTAL_CHECKS++))
    log "Checking port $port for $service"
    
    if netstat -an 2>/dev/null | grep -q ":$port.*LISTEN" || \
       lsof -i :$port >/dev/null 2>&1; then
        success "$service is listening on port $port"
        return 0
    else
        error "$service is not listening on port $port"
        return 1
    fi
}

# Check database connectivity
check_database() {
    log "🗄️  Checking Database Connectivity"
    echo "================================="
    
    # Check PostgreSQL process
    if pgrep -f postgres >/dev/null; then
        success "PostgreSQL process is running"
    else
        error "PostgreSQL process is not running"
    fi
    
    # Check PostgreSQL port
    check_port 5432 "PostgreSQL"
    
    # Test database connection with different methods
    local db_urls=(
        "postgres://postgres:password@localhost:5432/postgres"
        "postgres://relayx:relayx_password@localhost:5432/relayx"
        "postgres://localhost:5432/postgres"
    )
    
    local connection_successful=false
    
    for db_url in "${db_urls[@]}"; do
        ((TOTAL_CHECKS++))
        log "Testing database connection: $db_url"
        
        if command -v psql >/dev/null 2>&1; then
            if psql "$db_url" -c "SELECT 1;" >/dev/null 2>&1; then
                success "Database connection successful: $db_url"
                connection_successful=true
                
                # Test database operations
                log "Testing database operations..."
                
                # Check database size
                local db_size
                db_size=$(psql "$db_url" -t -c "SELECT pg_size_pretty(pg_database_size(current_database()));" 2>/dev/null | xargs)
                if [[ -n "$db_size" ]]; then
                    info "Database size: $db_size"
                fi
                
                # Check active connections
                local active_connections
                active_connections=$(psql "$db_url" -t -c "SELECT count(*) FROM pg_stat_activity;" 2>/dev/null | xargs)
                if [[ -n "$active_connections" ]]; then
                    info "Active connections: $active_connections"
                fi
                
                # Check for RelayX tables
                log "Checking for RelayX database schema..."
                local table_count
                table_count=$(psql "$db_url" -t -c "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public';" 2>/dev/null | xargs)
                if [[ "$table_count" -gt 0 ]]; then
                    success "Found $table_count tables in database"
                    
                    # List some tables
                    log "Database tables:"
                    psql "$db_url" -c "\dt" 2>/dev/null | head -10 || warning "Could not list tables"
                else
                    warning "No tables found - database may need migration"
                fi
                
                break
            else
                error "Database connection failed: $db_url"
            fi
        else
            warning "psql command not available - cannot test database connection"
            break
        fi
    done
    
    if [[ "$connection_successful" == false ]]; then
        error "All database connection attempts failed"
        info "Database troubleshooting:"
        info "  1. Check if PostgreSQL is running: brew services list | grep postgresql"
        info "  2. Start PostgreSQL: brew services start postgresql@14"
        info "  3. Create database: createdb relayx"
        info "  4. Check connection: psql postgres://localhost:5432/postgres"
    fi
    
    echo
}

# Check Redis connectivity
check_redis() {
    log "🔴 Checking Redis Connectivity"
    echo "=============================="
    
    # Check Redis process
    if pgrep -f redis >/dev/null; then
        success "Redis process is running"
    else
        warning "Redis process is not running"
    fi
    
    # Check Redis port
    if check_port 6379 "Redis"; then
        # Test Redis connection
        if command -v redis-cli >/dev/null 2>&1; then
            ((TOTAL_CHECKS++))
            log "Testing Redis connection..."
            
            if redis-cli ping >/dev/null 2>&1; then
                success "Redis connection successful"
                
                # Test Redis operations
                log "Testing Redis operations..."
                
                # Get Redis info
                local redis_version
                redis_version=$(redis-cli info server 2>/dev/null | grep redis_version | cut -d: -f2 | tr -d '\r')
                if [[ -n "$redis_version" ]]; then
                    info "Redis version: $redis_version"
                fi
                
                # Test basic operations
                if redis-cli set test_key "test_value" >/dev/null 2>&1 && \
                   redis-cli get test_key >/dev/null 2>&1 && \
                   redis-cli del test_key >/dev/null 2>&1; then
                    success "Redis read/write operations working"
                else
                    error "Redis read/write operations failed"
                fi
                
                # Check memory usage
                local memory_usage
                memory_usage=$(redis-cli info memory 2>/dev/null | grep used_memory_human | cut -d: -f2 | tr -d '\r')
                if [[ -n "$memory_usage" ]]; then
                    info "Redis memory usage: $memory_usage"
                fi
                
            else
                error "Redis connection failed"
            fi
        else
            warning "redis-cli command not available"
        fi
    else
        warning "Redis is not running"
        info "Redis troubleshooting:"
        info "  1. Start Redis: brew services start redis"
        info "  2. Or run manually: redis-server"
        info "  3. Test connection: redis-cli ping"
    fi
    
    echo
}

# Check service endpoints
check_service_endpoints() {
    log "🌐 Checking Service Endpoints"
    echo "============================="
    
    local services=(
        "ComplianceHub:8080:/health"
        "RevenueGrid:8081:/health"
        "TraceGraph:8082:/health"
        "ContractGuard:8083:/health"
        "TrustMesh:8084:/health"
    )
    
    for service_info in "${services[@]}"; do
        IFS=':' read -r service_name port endpoint <<< "$service_info"
        
        ((TOTAL_CHECKS++))
        log "Checking $service_name on port $port"
        
        # Check if port is listening
        if netstat -an 2>/dev/null | grep -q ":$port.*LISTEN"; then
            success "$service_name port $port is listening"
            
            # Test HTTP endpoint
            if command -v curl >/dev/null 2>&1; then
                local response
                response=$(curl -s -w "%{http_code}" "http://localhost:$port$endpoint" 2>/dev/null || echo "000")
                local status_code="${response: -3}"
                local response_body="${response%???}"
                
                if [[ "$status_code" == "200" ]]; then
                    success "$service_name health endpoint responding (200)"
                    if [[ -n "$response_body" && "$response_body" != "null" ]]; then
                        info "Response: ${response_body:0:100}$([ ${#response_body} -gt 100 ] && echo '...')"
                    fi
                else
                    error "$service_name health endpoint not responding (status: $status_code)"
                fi
            else
                warning "curl not available - cannot test HTTP endpoints"
            fi
        else
            warning "$service_name is not running on port $port"
        fi
    done
    
    echo
}

# Check environment configuration
check_environment() {
    log "🔧 Checking Environment Configuration"
    echo "===================================="
    
    # Check for environment files
    local env_files=(".env" ".env.local" ".env.development" ".env.test")
    
    for env_file in "${env_files[@]}"; do
        ((TOTAL_CHECKS++))
        if [[ -f "$env_file" ]]; then
            success "Environment file $env_file exists"
            info "File size: $(wc -c < "$env_file") bytes"
        else
            info "Environment file $env_file not found (optional)"
        fi
    done
    
    # Check critical environment variables
    local critical_vars=(
        "PG_DSN:Database connection string"
        "DATABASE_URL:Alternative database connection"
        "REDIS_URL:Redis connection string"
        "API_AUTH_HMAC_SECRET:API authentication secret"
        "AUDITOR_TOKEN_SECRET:Auditor token secret"
    )
    
    for var_info in "${critical_vars[@]}"; do
        IFS=':' read -r var_name description <<< "$var_info"
        
        ((TOTAL_CHECKS++))
        if [[ -n "${!var_name}" ]]; then
            success "$var_name is set ($description)"
        else
            warning "$var_name is not set ($description)"
        fi
    done
    
    # Check Go environment
    if command -v go >/dev/null 2>&1; then
        local go_version
        go_version=$(go version 2>/dev/null)
        success "Go is available: $go_version"
    else
        warning "Go is not available in PATH"
    fi
    
    echo
}

# Check system resources
check_system_resources() {
    log "💾 Checking System Resources"
    echo "============================"
    
    # Check disk space
    log "Disk space usage:"
    df -h . 2>/dev/null | tail -1 | while read -r filesystem size used avail capacity mounted; do
        info "Disk: $used used of $size ($capacity full) on $mounted"
        
        # Extract percentage
        local usage_pct="${capacity%?}"
        if [[ "$usage_pct" -gt 90 ]]; then
            error "Disk usage is critical: $capacity"
        elif [[ "$usage_pct" -gt 80 ]]; then
            warning "Disk usage is high: $capacity"
        else
            success "Disk usage is acceptable: $capacity"
        fi
    done
    
    # Check memory usage
    if command -v vm_stat >/dev/null 2>&1; then
        log "Memory usage:"
        local pages_free pages_active pages_inactive page_size
        pages_free=$(vm_stat | grep "Pages free" | awk '{print $3}' | sed 's/\.//')
        pages_active=$(vm_stat | grep "Pages active" | awk '{print $3}' | sed 's/\.//')
        pages_inactive=$(vm_stat | grep "Pages inactive" | awk '{print $3}' | sed 's/\.//')
        page_size=$(vm_stat | grep "page size" | awk '{print $8}')
        
        if [[ -n "$pages_free" && -n "$page_size" ]]; then
            local free_mb=$((pages_free * page_size / 1024 / 1024))
            local active_mb=$((pages_active * page_size / 1024 / 1024))
            info "Memory: ${active_mb}MB active, ${free_mb}MB free"
            
            if [[ "$free_mb" -lt 512 ]]; then
                warning "Low free memory: ${free_mb}MB"
            else
                success "Memory usage is acceptable"
            fi
        fi
    fi
    
    # Check CPU load
    if command -v uptime >/dev/null 2>&1; then
        local load_avg
        load_avg=$(uptime | awk -F'load averages:' '{print $2}' | xargs)
        info "Load average: $load_avg"
        
        local load_1min
        load_1min=$(echo "$load_avg" | awk '{print $1}')
        if (( $(echo "$load_1min > 4.0" | bc -l 2>/dev/null || echo 0) )); then
            warning "High CPU load: $load_1min"
        else
            success "CPU load is acceptable: $load_1min"
        fi
    fi
    
    # Check process limits
    if command -v ulimit >/dev/null 2>&1; then
        local open_files
        open_files=$(ulimit -n)
        info "Open files limit: $open_files"
        
        if [[ "$open_files" -lt 1024 ]]; then
            warning "Low open files limit: $open_files"
        else
            success "Open files limit is adequate: $open_files"
        fi
    fi
    
    echo
}

# Check Docker infrastructure (if available)
check_docker_infrastructure() {
    log "🐳 Checking Docker Infrastructure"
    echo "================================="
    
    if command -v docker >/dev/null 2>&1; then
        success "Docker is available"
        
        # Check Docker daemon
        if docker info >/dev/null 2>&1; then
            success "Docker daemon is running"
            
            # Check Docker version
            local docker_version
            docker_version=$(docker --version 2>/dev/null)
            info "$docker_version"
            
            # Check running containers
            log "Checking Docker containers..."
            local containers
            containers=$(docker ps --format "table {{.Names}}\t{{.Status}}\t{{.Ports}}" 2>/dev/null)
            
            if [[ -n "$containers" ]]; then
                echo "$containers"
                
                # Check specific RelayX containers
                local relayx_containers
                relayx_containers=$(docker ps --filter "name=relayx" --format "{{.Names}}" 2>/dev/null)
                
                if [[ -n "$relayx_containers" ]]; then
                    success "RelayX containers are running:"
                    echo "$relayx_containers" | while read -r container; do
                        info "  - $container"
                    done
                else
                    warning "No RelayX containers are running"
                fi
            else
                warning "No Docker containers are running"
            fi
            
            # Check Docker Compose
            if command -v docker-compose >/dev/null 2>&1; then
                success "Docker Compose is available"
                
                # Check for docker-compose.yml
                if [[ -f "docker-compose.yml" ]]; then
                    success "docker-compose.yml file exists"
                    
                    # Check compose services status
                    local compose_status
                    compose_status=$(docker-compose ps 2>/dev/null || echo "")
                    
                    if [[ -n "$compose_status" ]]; then
                        info "Docker Compose services:"
                        echo "$compose_status"
                    else
                        warning "No Docker Compose services are running"
                    fi
                else
                    warning "docker-compose.yml file not found"
                fi
            else
                warning "Docker Compose is not available"
            fi
            
        else
            error "Docker daemon is not running"
        fi
    else
        warning "Docker is not available"
        info "Docker troubleshooting:"
        info "  1. Install Docker: https://docs.docker.com/get-docker/"
        info "  2. Start Docker Desktop"
        info "  3. Verify: docker --version"
    fi
    
    echo
}

# Check log files
check_logs() {
    log "📋 Checking Log Files"
    echo "===================="
    
    local log_directories=("logs" "./logs" "/var/log/relayx" "/tmp/relayx-logs")
    local found_logs=false
    
    for log_dir in "${log_directories[@]}"; do
        if [[ -d "$log_dir" ]]; then
            success "Log directory found: $log_dir"
            found_logs=true
            
            # Check log files
            local log_files
            log_files=$(find "$log_dir" -name "*.log" -type f 2>/dev/null | head -10)
            
            if [[ -n "$log_files" ]]; then
                info "Recent log files:"
                echo "$log_files" | while read -r log_file; do
                    local file_size
                    file_size=$(du -h "$log_file" 2>/dev/null | cut -f1)
                    local last_modified
                    last_modified=$(stat -f "%Sm" -t "%Y-%m-%d %H:%M" "$log_file" 2>/dev/null)
                    info "  - $log_file ($file_size, modified: $last_modified)"
                done
            else
                warning "No log files found in $log_dir"
            fi
        fi
    done
    
    if [[ "$found_logs" == false ]]; then
        warning "No log directories found"
        info "Expected log locations: logs/, /var/log/relayx/, /tmp/relayx-logs/"
    fi
    
    echo
}

# Generate health report
generate_health_report() {
    log "📊 Health Check Summary"
    echo "======================"
    
    local total_score=$((PASSED_CHECKS * 100 / TOTAL_CHECKS))
    
    echo "Total Checks: $TOTAL_CHECKS"
    echo "Passed: $PASSED_CHECKS"
    echo "Failed: $FAILED_CHECKS"
    echo "Warnings: $WARNINGS"
    echo "Health Score: $total_score%"
    echo
    
    if [[ "$FAILED_CHECKS" -eq 0 ]]; then
        success "All critical health checks passed! 🎉"
        
        if [[ "$WARNINGS" -gt 0 ]]; then
            warning "Some warnings were found - review the output above"
        fi
    else
        error "Some health checks failed - system may not be production ready"
        
        echo
        info "Recommended actions:"
        info "1. Review failed checks above"
        info "2. Start missing services (PostgreSQL, Redis)"
        info "3. Fix configuration issues"
        info "4. Re-run health check"
    fi
    
    # Generate timestamp report
    local timestamp
    timestamp=$(date '+%Y-%m-%d %H:%M:%S')
    
    echo
    info "Health check completed at: $timestamp"
    info "To monitor continuously: watch -n 30 ./health_monitor.sh"
    info "To start infrastructure: make -f Makefile.test infrastructure"
}

# Main execution
main() {
    echo
    log "🏥 RelayX Backend Health Monitor"
    echo "==============================="
    echo
    
    case "${1:-all}" in
        "db"|"database")
            check_database
            ;;
        "redis")
            check_redis
            ;;
        "services")
            check_service_endpoints
            ;;
        "docker")
            check_docker_infrastructure
            ;;
        "env"|"environment")
            check_environment
            ;;
        "system"|"resources")
            check_system_resources
            ;;
        "logs")
            check_logs
            ;;
        "all")
            check_database
            check_redis
            check_service_endpoints
            check_docker_infrastructure
            check_environment
            check_system_resources
            check_logs
            generate_health_report
            ;;
        "help"|"-h"|"--help")
            echo "Usage: $0 [check_type]"
            echo
            echo "Check types:"
            echo "  db, database    - Database connectivity and health"
            echo "  redis          - Redis cache connectivity"
            echo "  services       - Service endpoint health checks"
            echo "  docker         - Docker infrastructure status"
            echo "  env            - Environment configuration"
            echo "  system         - System resources and limits"
            echo "  logs           - Log file analysis"
            echo "  all            - Run all health checks (default)"
            echo "  help           - Show this help"
            echo
            ;;
        *)
            error "Unknown check type: $1"
            echo "Run '$0 help' for usage information"
            exit 1
            ;;
    esac
}

# Run the health monitor
main "$@"