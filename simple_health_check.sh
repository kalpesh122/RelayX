#!/bin/bash

# Simple RelayX Health Check
# Quick and reliable infrastructure verification

# Colors
GREEN='\033[0;32m'
RED='\033[0;31m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

echo -e "${BLUE}🏥 RelayX Backend Health Check${NC}"
echo "==============================="
echo "Timestamp: $(date)"
echo

# Check PostgreSQL
echo -e "${BLUE}🗄️  Database Status${NC}"
echo "----------------"

if pgrep -f postgres >/dev/null 2>&1; then
    echo -e "${GREEN}✅ PostgreSQL process running${NC}"
    
    if psql postgres://localhost:5432/postgres -c "SELECT 1;" >/dev/null 2>&1; then
        echo -e "${GREEN}✅ PostgreSQL connection successful${NC}"
        
        # Check RelayX database
        if psql postgres://localhost:5432/relayx -c "SELECT 1;" >/dev/null 2>&1; then
            echo -e "${GREEN}✅ RelayX database accessible${NC}"
        else
            echo -e "${YELLOW}⚠️  RelayX database not accessible${NC}"
        fi
        
        # Get version
        VERSION=$(psql postgres://localhost:5432/postgres -t -c "SELECT version();" 2>/dev/null | head -1 | xargs)
        echo "   Version: ${VERSION:0:50}..."
        
        # Get connection count
        CONNECTIONS=$(psql postgres://localhost:5432/postgres -t -c "SELECT count(*) FROM pg_stat_activity;" 2>/dev/null | xargs)
        echo "   Active connections: $CONNECTIONS"
        
    else
        echo -e "${RED}❌ PostgreSQL connection failed${NC}"
    fi
else
    echo -e "${RED}❌ PostgreSQL process not running${NC}"
    echo "   Start with: brew services start postgresql@14"
fi
echo

# Check Redis
echo -e "${BLUE}🔴 Redis Status${NC}"
echo "-------------"

if pgrep -f redis >/dev/null 2>&1; then
    echo -e "${GREEN}✅ Redis process running${NC}"
    
    if redis-cli ping >/dev/null 2>&1; then
        echo -e "${GREEN}✅ Redis connection successful${NC}"
        
        # Get version
        VERSION=$(redis-cli info server 2>/dev/null | grep redis_version | cut -d: -f2 | tr -d '\r')
        echo "   Version: $VERSION"
        
        # Get memory usage
        MEMORY=$(redis-cli info memory 2>/dev/null | grep used_memory_human | cut -d: -f2 | tr -d '\r')
        echo "   Memory usage: $MEMORY"
        
        # Test read/write
        if redis-cli set test_key "test_value" >/dev/null 2>&1 && \
           redis-cli get test_key >/dev/null 2>&1 && \
           redis-cli del test_key >/dev/null 2>&1; then
            echo -e "${GREEN}✅ Redis read/write operations working${NC}"
        else
            echo -e "${RED}❌ Redis read/write operations failed${NC}"
        fi
        
    else
        echo -e "${RED}❌ Redis connection failed${NC}"
    fi
else
    echo -e "${RED}❌ Redis process not running${NC}"
    echo "   Start with: brew services start redis"
fi
echo

# Check Service Ports
echo -e "${BLUE}🌐 Service Ports${NC}"
echo "---------------"

SERVICES=(
    "8080:ComplianceHub API"
    "8081:RevenueGrid API"
    "8082:TraceGraph API"
    "8083:ContractGuard API"
    "8084:TrustMesh API"
)

for SERVICE in "${SERVICES[@]}"; do
    PORT=$(echo $SERVICE | cut -d: -f1)
    NAME=$(echo $SERVICE | cut -d: -f2)
    
    if lsof -i :$PORT >/dev/null 2>&1; then
        echo -e "${GREEN}✅ $NAME (port $PORT) is listening${NC}"
        
        # Test HTTP endpoint if curl is available
        if command -v curl >/dev/null 2>&1; then
            RESPONSE=$(curl -s -w "%{http_code}" "http://localhost:$PORT/health" 2>/dev/null || echo "000")
            STATUS_CODE="${RESPONSE: -3}"
            
            if [[ "$STATUS_CODE" == "200" ]]; then
                echo "   Health endpoint responding (200 OK)"
            else
                echo "   Health endpoint not responding (status: $STATUS_CODE)"
            fi
        fi
    else
        echo -e "${YELLOW}⚠️  $NAME (port $PORT) not listening${NC}"
    fi
done
echo

# Check System Resources
echo -e "${BLUE}💾 System Resources${NC}"
echo "-----------------"

# Disk space
DISK_USAGE=$(df -h . | tail -1 | awk '{print $5}' | sed 's/%//')
DISK_INFO=$(df -h . | tail -1 | awk '{print $3 " used of " $2 " (" $5 " full)"}')

if [[ $DISK_USAGE -gt 90 ]]; then
    echo -e "${RED}❌ Disk space critical: $DISK_INFO${NC}"
elif [[ $DISK_USAGE -gt 80 ]]; then
    echo -e "${YELLOW}⚠️  Disk space high: $DISK_INFO${NC}"
else
    echo -e "${GREEN}✅ Disk space OK: $DISK_INFO${NC}"
fi

# Memory (if available)
if command -v vm_stat >/dev/null 2>&1; then
    MEMORY_PRESSURE=$(memory_pressure 2>/dev/null | head -1 || echo "System memory pressure: Normal")
    echo "Memory: $MEMORY_PRESSURE"
fi

# Load average
if command -v uptime >/dev/null 2>&1; then
    LOAD=$(uptime | awk -F'load averages:' '{print $2}' | xargs)
    echo "Load average: $LOAD"
fi

# Open files limit
OPEN_FILES=$(ulimit -n 2>/dev/null || echo "unknown")
echo "Open files limit: $OPEN_FILES"
echo

# Environment Check
echo -e "${BLUE}🔧 Environment${NC}"
echo "------------"

# Check Go
if command -v go >/dev/null 2>&1; then
    GO_VERSION=$(go version 2>/dev/null)
    echo -e "${GREEN}✅ Go available: $GO_VERSION${NC}"
else
    echo -e "${YELLOW}⚠️  Go not available${NC}"
fi

# Check Docker
if command -v docker >/dev/null 2>&1; then
    if docker info >/dev/null 2>&1; then
        DOCKER_VERSION=$(docker --version 2>/dev/null)
        echo -e "${GREEN}✅ Docker available: $DOCKER_VERSION${NC}"
        
        # Check for running containers
        CONTAINERS=$(docker ps --format "{{.Names}}" 2>/dev/null | wc -l | xargs)
        echo "   Running containers: $CONTAINERS"
    else
        echo -e "${YELLOW}⚠️  Docker installed but daemon not running${NC}"
    fi
else
    echo -e "${YELLOW}⚠️  Docker not available${NC}"
fi

# Check critical environment variables
ENV_VARS=(
    "PG_DSN"
    "DATABASE_URL"
    "REDIS_URL"
    "API_AUTH_HMAC_SECRET"
)

ENV_SET=0
ENV_TOTAL=${#ENV_VARS[@]}

for VAR in "${ENV_VARS[@]}"; do
    if [[ -n "${!VAR}" ]]; then
        echo -e "${GREEN}✅ $VAR is set${NC}"
        ((ENV_SET++))
    else
        echo -e "${YELLOW}⚠️  $VAR not set${NC}"
    fi
done

echo
echo "Environment variables: $ENV_SET/$ENV_TOTAL configured"
echo

# Overall Summary
echo -e "${BLUE}📊 Health Summary${NC}"
echo "==============="

# Count components
TOTAL_COMPONENTS=7  # DB, Redis, 5 services
HEALTHY_COMPONENTS=0

# Database
if pgrep -f postgres >/dev/null 2>&1 && psql postgres://localhost:5432/postgres -c "SELECT 1;" >/dev/null 2>&1; then
    ((HEALTHY_COMPONENTS++))
fi

# Redis
if pgrep -f redis >/dev/null 2>&1 && redis-cli ping >/dev/null 2>&1; then
    ((HEALTHY_COMPONENTS++))
fi

# Services (count listening ports)
for SERVICE in "${SERVICES[@]}"; do
    PORT=$(echo $SERVICE | cut -d: -f1)
    if lsof -i :$PORT >/dev/null 2>&1; then
        ((HEALTHY_COMPONENTS++))
    fi
done

HEALTH_PERCENTAGE=$((HEALTHY_COMPONENTS * 100 / TOTAL_COMPONENTS))

echo "Components: $HEALTHY_COMPONENTS/$TOTAL_COMPONENTS healthy"
echo "Health Score: $HEALTH_PERCENTAGE%"

if [[ $HEALTH_PERCENTAGE -ge 90 ]]; then
    echo -e "${GREEN}🟢 System Status: Excellent${NC}"
elif [[ $HEALTH_PERCENTAGE -ge 70 ]]; then
    echo -e "${YELLOW}🟡 System Status: Good${NC}"
elif [[ $HEALTH_PERCENTAGE -ge 50 ]]; then
    echo -e "${YELLOW}🟡 System Status: Degraded${NC}"
else
    echo -e "${RED}🔴 System Status: Critical${NC}"
fi

echo
echo "Next steps:"
echo "- To start services: make -f Makefile.test infrastructure"
echo "- To run tests: ./test_flows.sh"
echo "- To monitor continuously: watch -n 30 $0"
echo