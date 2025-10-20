#!/bin/bash
set -e

# Test script for RelayX
# Usage: ./scripts/test.sh [type]

echo "🧪 Running RelayX tests..."

case "${1:-unit}" in
  "unit")
    echo "Running unit tests..."
    go test -v ./...
    ;;
  "race")
    echo "Running tests with race detector..."
    go test -race -v ./...
    ;;
  "cover")
    echo "Running tests with coverage..."
    go test -coverprofile=coverage.out ./...
    go tool cover -html=coverage.out -o coverage.html
    echo "Coverage report generated: coverage.html"
    ;;
  "bench")
    echo "Running benchmarks..."
    go test -bench=. -benchmem ./...
    ;;
  "integration")
    echo "Running integration tests..."
    # Check if test database is available
    if ! docker-compose ps | grep -q "postgres.*Up.*healthy"; then
        echo "Starting test infrastructure..."
        docker-compose up -d postgres redis
        sleep 5
    fi
    
    # Set test environment
    export RELAYX_ENV=test
    export RELAYX_DATABASE_URL="postgres://relayx:relayx_password@localhost:5432/relayx?sslmode=disable"
    export RELAYX_REDIS_URL="redis://localhost:6379/1"
    
    go test -tags=integration -v ./...
    ;;
  "all")
    echo "Running all tests..."
    ./scripts/test.sh unit
    ./scripts/test.sh race
    ./scripts/test.sh cover
    ;;
  *)
    echo "Unknown test type: $1"
    echo "Available types: unit, race, cover, bench, integration, all"
    exit 1
    ;;
esac

echo "✅ Tests complete!"