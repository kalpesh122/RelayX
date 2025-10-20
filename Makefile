# RelayX Development Makefile

.PHONY: help build run test clean docker-build docker-up docker-down migrate migrate-down deps fmt lint vet mod-tidy dev-setup cli install

# Default target
help: ## Display this help message
	@echo "RelayX Development Commands"
	@echo "=========================="
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# Development setup
dev-setup: ## Set up development environment
	@echo "Setting up development environment..."
	@cp .env.example .env
	@echo "Please edit .env file with your configuration"
	@make deps
	@make docker-up
	@sleep 5
	@make migrate
	@echo "Development environment ready!"

# Go dependencies
deps: ## Install Go dependencies
	go mod download
	go mod tidy

mod-tidy: ## Tidy Go modules
	go mod tidy

# Build commands
build: ## Build the main binary
	CGO_ENABLED=0 go build -o bin/relayx ./cmd/relayx

build-cli: ## Build the CLI binary
	CGO_ENABLED=0 go build -o bin/relayx-cli ./cmd/relayx-cli

build-all: ## Build all binaries
	@make build
	@make build-cli

install: ## Install binaries to $GOPATH/bin
	go install ./cmd/relayx
	go install ./cmd/relayx-cli

# Run commands
run-api: ## Run the API server
	go run ./cmd/relayx api

run-scheduler: ## Run the scheduler service
	go run ./cmd/relayx scheduler

run-delivery: ## Run the delivery service
	go run ./cmd/relayx delivery

run-admin: ## Run the admin service
	go run ./cmd/relayx admin

run-all: ## Run all services (requires multiple terminals)
	@echo "Run the following commands in separate terminals:"
	@echo "make run-api"
	@echo "make run-scheduler" 
	@echo "make run-delivery"

# CLI shortcuts
cli: build-cli ## Build and run CLI (pass args with ARGS="...")
	./bin/relayx-cli $(ARGS)

# Testing
test: ## Run all tests
	go test -v ./...

test-race: ## Run tests with race detector
	go test -race -v ./...

test-cover: ## Run tests with coverage
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: coverage.html"

bench: ## Run benchmarks
	go test -bench=. -benchmem ./...

# Code quality
fmt: ## Format code
	go fmt ./...

lint: ## Run golangci-lint
	golangci-lint run

vet: ## Run go vet
	go vet ./...

check: fmt vet lint ## Run all code quality checks

# Database migrations
migrate: ## Run database migrations up
	@if [ ! -f bin/migrate ]; then \
		echo "Installing golang-migrate..."; \
		go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest; \
		ln -sf $$(go env GOPATH)/bin/migrate bin/migrate; \
	fi
	bin/migrate -path migrations -database "postgres://relayx:relayx_password@localhost:5432/relayx?sslmode=disable" up

migrate-down: ## Run database migrations down
	bin/migrate -path migrations -database "postgres://relayx:relayx_password@localhost:5432/relayx?sslmode=disable" down

migrate-force: ## Force migration version (use VERSION=N)
	bin/migrate -path migrations -database "postgres://relayx:relayx_password@localhost:5432/relayx?sslmode=disable" force $(VERSION)

migrate-create: ## Create new migration (use NAME=migration_name)
	bin/migrate create -ext sql -dir migrations -seq $(NAME)

# Docker commands
docker-build: ## Build Docker image
	docker build -t relayx:latest .

docker-up: ## Start all services with docker-compose
	docker-compose up -d postgres redis
	@echo "Waiting for services to be ready..."
	@sleep 5

docker-up-full: ## Start all services including RelayX
	docker-compose up -d

docker-down: ## Stop all docker-compose services
	docker-compose down

docker-logs: ## Show logs from all services
	docker-compose logs -f

docker-logs-api: ## Show logs from API service
	docker-compose logs -f api

docker-logs-scheduler: ## Show logs from scheduler service
	docker-compose logs -f scheduler

docker-logs-delivery: ## Show logs from delivery service
	docker-compose logs -f delivery

docker-clean: ## Clean up docker resources
	docker-compose down -v
	docker system prune -f

# Monitoring
prometheus: ## Open Prometheus UI
	@echo "Opening Prometheus at http://localhost:9090"
	@open http://localhost:9090 || xdg-open http://localhost:9090

grafana: ## Open Grafana UI
	@echo "Opening Grafana at http://localhost:3000 (admin/admin)"
	@open http://localhost:3000 || xdg-open http://localhost:3000

jaeger: ## Open Jaeger UI
	@echo "Opening Jaeger at http://localhost:16686"
	@open http://localhost:16686 || xdg-open http://localhost:16686

# Utility commands
clean: ## Clean build artifacts
	rm -rf bin/
	rm -f coverage.out coverage.html

logs: ## Show application logs (if running locally)
	tail -f logs/*.log

ps: ## Show running RelayX processes
	ps aux | grep relayx | grep -v grep

kill-all: ## Kill all RelayX processes
	pkill -f relayx || true

# Development helpers
dev-tenant: ## Create a development tenant
	./bin/relayx-cli tenant create --name "Development Tenant" --rate-limit 1000

dev-apikey: ## Create a development API key (requires TENANT_ID)
	./bin/relayx-cli apikey create --tenant-id $(TENANT_ID) --name "Development Key" --scopes ingest,manage

dev-endpoint: ## Create a development webhook endpoint (requires TENANT_ID)
	@echo "Creating development endpoint..."
	@echo "Use: ./bin/relayx-cli endpoint create --tenant-id $(TENANT_ID) --url http://localhost:8080/webhook --topics user.created,user.updated"

# Load testing
load-test: ## Run basic load test (requires hey tool)
	@command -v hey >/dev/null 2>&1 || { echo >&2 "hey tool required. Install with: go install github.com/rakyll/hey@latest"; exit 1; }
	hey -n 1000 -c 10 -H "Authorization: Bearer YOUR_API_KEY" -H "Content-Type: application/json" -d '{"topic":"test.event","data":{"message":"hello"}}' -m POST http://localhost:8080/v1/events

# Quick start
start: ## Quick start - build, migrate, and run API
	@make build
	@make docker-up
	@sleep 5
	@make migrate
	@make run-api