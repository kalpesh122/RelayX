#!/bin/bash
set -e

echo "🚀 Setting up RelayX development environment..."

# Check if Docker is running
if ! docker info >/dev/null 2>&1; then
    echo "❌ Docker is not running. Please start Docker and try again."
    exit 1
fi

# Check if Go is installed
if ! command -v go &> /dev/null; then
    echo "❌ Go is not installed. Please install Go 1.22 or later."
    exit 1
fi

# Create .env file if it doesn't exist
if [ ! -f .env ]; then
    echo "📝 Creating .env file from template..."
    cp .env.example .env
    echo "✅ Created .env file. Please review and modify as needed."
fi

# Install Go dependencies
echo "📦 Installing Go dependencies..."
go mod download
go mod tidy

# Create logs directory
mkdir -p logs

# Start infrastructure services
echo "🐳 Starting PostgreSQL and Redis..."
docker-compose up -d postgres redis

# Wait for services to be ready
echo "⏳ Waiting for services to start..."
sleep 10

# Check if services are healthy
echo "🔍 Checking service health..."
if ! docker-compose ps | grep -q "postgres.*Up.*healthy"; then
    echo "❌ PostgreSQL is not healthy"
    docker-compose logs postgres
    exit 1
fi

if ! docker-compose ps | grep -q "redis.*Up.*healthy"; then
    echo "❌ Redis is not healthy"
    docker-compose logs redis
    exit 1
fi

# Install migrate tool if not present
if [ ! -f bin/migrate ]; then
    echo "🔧 Installing golang-migrate..."
    mkdir -p bin
    go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
    ln -sf $(go env GOPATH)/bin/migrate bin/migrate
fi

# Run database migrations
echo "🗃️  Running database migrations..."
make migrate

# Build binaries
echo "🔨 Building binaries..."
make build-all

echo "✅ Development environment is ready!"
echo ""
echo "📚 Quick start commands:"
echo "  make run-api          # Start API server"
echo "  make run-scheduler    # Start scheduler service"
echo "  make run-delivery     # Start delivery service"
echo "  make cli              # Run CLI tool"
echo "  make dev-tenant       # Create development tenant"
echo ""
echo "🔍 Monitoring URLs (after starting observability stack):"
echo "  Prometheus: http://localhost:9090"
echo "  Grafana:    http://localhost:3000 (admin/admin)"
echo "  Jaeger:     http://localhost:16686"
echo ""
echo "To start the full stack: make docker-up-full"