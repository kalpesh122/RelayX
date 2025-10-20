# RelayX - Event Delivery Platform

RelayX is a production-grade multi-tenant event delivery platform built with Go. It provides reliable webhook delivery, real-time event streaming, and comprehensive management APIs for event-driven architectures.

## 🚀 Quick Start

### Prerequisites

- Go 1.22+
- Docker & Docker Compose
- Make (optional, but recommended)

### Development Setup

1. **Clone and setup**:
   ```bash
   git clone <your-repo>
   cd RelayX/Backend
   ./scripts/dev-setup.sh
   ```

2. **Start the services**:
   ```bash
   # Terminal 1 - API Server
   make run-api
   
   # Terminal 2 - Scheduler
   make run-scheduler
   
   # Terminal 3 - Delivery Engine
   make run-delivery
   ```

3. **Create a tenant and API key**:
   ```bash
   # Create tenant
   make dev-tenant
   
   # Create API key (replace TENANT_ID)
   make dev-apikey TENANT_ID=<tenant-id>
   ```

### Using Docker Compose

```bash
# Start infrastructure only
make docker-up

# Start full stack
make docker-up-full

# View logs
make docker-logs
```

## 📚 Architecture

RelayX consists of several microservices:

- **API Service**: HTTP/gRPC ingest endpoints and management APIs
- **Scheduler**: Event fanout and delivery task scheduling
- **Delivery Engine**: Webhook delivery with retries and circuit breakers
- **WebSocket Hub**: Real-time event streaming
- **CLI Tool**: Management and administration

### Core Features

- **Multi-tenant SaaS architecture**
- **Reliable webhook delivery** with retries and circuit breakers
- **Real-time event streaming** via WebSockets
- **Event filtering and transformation**
- **Dead letter queue (DLQ)** for failed deliveries
- **Event replay** functionality
- **Comprehensive observability** (metrics, tracing, logging)
- **Rate limiting** and quota management
- **API key authentication** with scoped permissions

## 🛠️ Development

### Available Commands

```bash
make help                 # Show all commands
make dev-setup            # Set up development environment
make build               # Build binaries
make test                # Run tests
make lint                # Run linters
make migrate             # Run database migrations
make docker-up           # Start infrastructure
```

### Project Structure

```
Backend/
├── cmd/                 # Application entry points
│   ├── relayx/         # Main server
│   └── relayx-cli/     # CLI tool
├── internal/           # Private application code
│   ├── auth/           # Authentication & authorization
│   ├── config/         # Configuration management
│   ├── db/             # Database layer
│   ├── delivery/       # Webhook delivery engine
│   ├── filter/         # Event filtering
│   ├── http/           # HTTP handlers
│   ├── ingest/         # Event ingestion
│   ├── observability/  # Tracing, metrics, logging
│   ├── scheduler/      # Task scheduling
│   ├── transform/      # Event transformation
│   ├── types/          # Core types and models
│   └── websocket/      # WebSocket hub
├── migrations/         # Database migrations
├── deployments/        # Deployment configurations
└── scripts/            # Development scripts
```

## 🔧 Configuration

RelayX uses environment variables for configuration. Copy `.env.example` to `.env` and modify as needed:

```bash
cp .env.example .env
```

Key configuration sections:
- **Database**: PostgreSQL connection settings
- **Redis**: Cache and rate limiting
- **Services**: Individual service configuration
- **Observability**: Tracing, metrics, profiling
- **Security**: API keys, webhook signing

## 🌐 API Usage

### Ingest Events

```bash
curl -X POST http://localhost:8080/v1/events \
  -H "Authorization: Bearer your-api-key" \
  -H "Content-Type: application/json" \
  -d '{
    "topic": "user.created",
    "data": {
      "user_id": "12345",
      "email": "user@example.com"
    }
  }'
```

### WebSocket Streaming

```javascript
const ws = new WebSocket('ws://localhost:8082/v1/stream?token=your-api-key&topic=user.*');
ws.onmessage = (event) => {
  console.log('Event received:', JSON.parse(event.data));
};
```

### Management APIs

```bash
# List tenants
curl -H "Authorization: Bearer admin-key" http://localhost:8081/v1/admin/tenants

# Create webhook endpoint
curl -X POST http://localhost:8081/v1/endpoints \
  -H "Authorization: Bearer your-api-key" \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://your-app.com/webhook",
    "topics": ["user.*", "order.created"]
  }'
```

## 🎯 CLI Usage

```bash
# Build CLI
make build-cli

# Tenant management
./bin/relayx-cli tenant list
./bin/relayx-cli tenant create --name "My App"

# API key management  
./bin/relayx-cli apikey create --tenant-id <id> --name "Production Key"

# Event management
./bin/relayx-cli event send --topic "test.event" --data '{"test": true}'

# Delivery monitoring
./bin/relayx-cli delivery list --status failed
```

## 📊 Monitoring

RelayX includes comprehensive observability:

### Metrics (Prometheus)
- Business metrics: events ingested, delivery success rates
- Infrastructure metrics: database performance, HTTP response times
- Access at: http://localhost:9090

### Tracing (Jaeger)
- Distributed tracing across all services
- Request correlation and performance analysis
- Access at: http://localhost:16686

### Dashboards (Grafana)
- Pre-configured dashboards for monitoring
- Access at: http://localhost:3000 (admin/admin)

### Profiling
- Go pprof endpoints for performance debugging
- Memory, CPU, and goroutine profiling

## 🧪 Testing

```bash
# Unit tests
make test

# Integration tests
./scripts/test.sh integration

# Load testing
make load-test
```

## 🚢 Deployment

### Docker

```bash
# Build image
make docker-build

# Deploy with docker-compose
docker-compose -f docker-compose.prod.yml up -d
```

### Cloud Run (GCP)

```bash
# Build and deploy
gcloud builds submit --tag gcr.io/PROJECT/relayx
gcloud run deploy --image gcr.io/PROJECT/relayx
```

## 🤝 Contributing

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Add tests
5. Run `make check` to verify code quality
6. Submit a pull request

## 📄 License

[Add your license here]

## 🆘 Support

- Create an issue for bugs or feature requests
- Check existing issues for known problems
- Contribute to documentation and examples