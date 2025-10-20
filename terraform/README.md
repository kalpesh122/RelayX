# RelayX Terraform Infrastructure

This directory contains the complete Infrastructure as Code (IaC) setup for RelayX using Terraform.

## 🏗️ Architecture Overview

The Terraform configuration provisions:

- **VPC Network**: Private networking with NAT gateway
- **Cloud SQL**: PostgreSQL database with high availability
- **Memorystore**: Redis for caching and rate limiting
- **Cloud Run**: Microservices for API, Scheduler, Delivery, WebSocket
- **Secret Manager**: Secure storage for application secrets
- **Cloud Build**: CI/CD pipeline with automated deployments
- **Monitoring**: Comprehensive alerting and dashboards
- **Storage**: Artifact storage and backups

## 📁 Directory Structure

```
terraform/
├── main.tf                    # Main configuration
├── variables.tf               # Input variables
├── outputs.tf                 # Output values
├── modules/                   # Reusable modules
│   ├── networking/           # VPC, subnets, firewall
│   ├── database/             # Cloud SQL configuration
│   ├── redis/                # Memorystore Redis
│   └── monitoring/           # Alerts and dashboards
└── environments/             # Environment-specific configs
    ├── dev/
    ├── staging/
    └── prod/
```

## 🚀 Quick Start

### Prerequisites

1. **Install Terraform** (>= 1.0):
   ```bash
   # macOS
   brew install terraform
   
   # Linux
   wget https://releases.hashicorp.com/terraform/1.5.0/terraform_1.5.0_linux_amd64.zip
   unzip terraform_1.5.0_linux_amd64.zip
   sudo mv terraform /usr/local/bin/
   ```

2. **Install Google Cloud SDK**:
   ```bash
   # macOS
   brew install google-cloud-sdk
   
   # Linux
   curl https://sdk.cloud.google.com | bash
   ```

3. **Authenticate with GCP**:
   ```bash
   gcloud auth login
   gcloud auth application-default login
   ```

### Environment Setup

1. **Choose your environment** (dev, staging, or prod):
   ```bash
   cd terraform/environments/dev  # or staging/prod
   ```

2. **Create terraform.tfvars** from the example:
   ```bash
   cp terraform.tfvars.example terraform.tfvars
   ```

3. **Edit terraform.tfvars** with your values:
   ```bash
   vim terraform.tfvars
   ```

   Key variables to set:
   - `project_id`: Your GCP project ID
   - `api_key_secret`: Strong secret for API key signing
   - `webhook_secret`: Strong secret for webhook signing
   - `github_owner` / `github_repo`: For CI/CD setup
   - `notification_email`: For alerts

### Deployment

1. **Initialize Terraform**:
   ```bash
   terraform init -backend-config="bucket=your-terraform-state-bucket"
   ```

2. **Plan the deployment**:
   ```bash
   terraform plan -var-file="terraform.tfvars"
   ```

3. **Apply the configuration**:
   ```bash
   terraform apply -var-file="terraform.tfvars"
   ```

4. **Note the outputs** for next steps:
   ```bash
   terraform output
   ```

## 🔧 Configuration

### Environment Variables

Key variables you must configure:

| Variable | Description | Example |
|----------|-------------|---------|
| `project_id` | GCP Project ID | `relayx-prod-12345` |
| `region` | GCP Region | `us-central1` |
| `environment` | Environment name | `prod` |
| `api_key_secret` | API key signing secret | `strong-32-char-secret` |
| `webhook_secret` | Webhook signing secret | `strong-32-char-secret` |
| `notification_email` | Alert email | `alerts@company.com` |

### Database Configuration

```hcl
database_tier = "db-custom-4-15360"  # 4 vCPUs, 15GB RAM
database_disk_size = 500             # 500GB SSD

database_backup_config = {
  enabled                        = true
  start_time                     = "02:00"
  point_in_time_recovery_enabled = true
  retained_backups              = 30
}
```

### Redis Configuration

```hcl
redis_tier        = "STANDARD_HA"  # High Availability
redis_memory_size = 8              # 8GB memory
```

### Cloud Run Configuration

```hcl
cloud_run_config = {
  api = {
    min_scale = 2
    max_scale = 100
    cpu       = "2"
    memory    = "2Gi"
  }
  # ... other services
}
```

## 🔒 Security

### Secrets Management

The configuration creates the following secrets in Secret Manager:
- `relayx-database-url`: Database connection string
- `relayx-redis-url`: Redis connection string
- `relayx-api-key-secret`: API key signing secret
- `relayx-webhook-secret`: Webhook signing secret

### IAM Configuration

Service accounts are created for each Cloud Run service with minimal permissions:
- Secret Manager access for application secrets
- Cloud SQL client access
- Cloud Trace and Monitoring permissions

### Network Security

- Private VPC with no external IPs for databases
- Cloud NAT for outbound internet access
- Firewall rules limiting internal access
- Private Google Access enabled

## 📊 Monitoring

### Alerts Created

- **Service Availability**: Alert when services are down
- **High Error Rate**: Alert on 5xx errors > 10/min
- **High Latency**: Alert when P95 latency > 2s
- **Database CPU**: Alert when CPU > 80%
- **Database Connections**: Alert when connections > 150
- **Redis Memory**: Alert when memory usage > 80%

### Dashboard

A comprehensive Grafana-style dashboard is created showing:
- API request rates and latency
- Event ingestion metrics
- Webhook delivery success rates
- Database and Redis performance
- Error rates and service health

### Budget Alerts

Budget monitoring with configurable thresholds (default: 50%, 75%, 90%, 100%).

## 🔄 CI/CD Pipeline

The Terraform configuration sets up a Cloud Build trigger that:

1. **Builds** the Docker image on git push
2. **Tests** the application
3. **Scans** for security vulnerabilities
4. **Migrates** the database
5. **Deploys** to Cloud Run services
6. **Validates** deployment with smoke tests

## 🌍 Multi-Environment

### Environment Differences

| Feature | Dev | Staging | Prod |
|---------|-----|---------|------|
| Database Tier | `db-custom-1-3840` | `db-custom-2-7680` | `db-custom-4-15360` |
| Redis Tier | `BASIC` | `STANDARD_HA` | `STANDARD_HA` |
| Min Replicas | 0 | 1 | 2+ |
| Backup Retention | 7 days | 14 days | 30 days |
| Budget | $100 | $300 | $1000 |

### State Management

Use separate Terraform state for each environment:

```bash
# Dev
terraform init -backend-config="prefix=relayx/dev/terraform/state"

# Staging  
terraform init -backend-config="prefix=relayx/staging/terraform/state"

# Prod
terraform init -backend-config="prefix=relayx/prod/terraform/state"
```

## 🛠️ Operations

### Scaling

Adjust Cloud Run scaling in `terraform.tfvars`:

```hcl
cloud_run_config = {
  api = {
    min_scale = 5    # Increase for higher baseline
    max_scale = 200  # Increase for higher peak capacity
    cpu       = "4"  # Scale up CPU
    memory    = "4Gi" # Scale up memory
  }
}
```

### Database Scaling

Scale database vertically:

```hcl
database_tier = "db-custom-8-30720"  # 8 vCPUs, 30GB RAM
```

### Backup and Recovery

- **Database**: Automatic backups with point-in-time recovery
- **Cross-region**: Optional cross-region backup replication
- **Redis**: Automatic persistence with AOF
- **Application**: Artifacts stored in Cloud Storage

### Monitoring and Debugging

1. **View metrics**: Use the created dashboard URL from outputs
2. **Check logs**: `gcloud logging read "resource.type=cloud_run_revision"`
3. **Trace requests**: View in Cloud Trace console
4. **Debug**: Enable pprof endpoints (disabled by default in prod)

## 🚨 Troubleshooting

### Common Issues

1. **Permission denied**:
   ```bash
   # Ensure you have the right roles
   gcloud projects add-iam-policy-binding PROJECT_ID \
     --member="user:your-email@domain.com" \
     --role="roles/editor"
   ```

2. **API not enabled**:
   ```bash
   # Enable required APIs
   gcloud services enable compute.googleapis.com
   gcloud services enable run.googleapis.com
   gcloud services enable sqladmin.googleapis.com
   ```

3. **Terraform state conflicts**:
   ```bash
   # Force unlock if needed
   terraform force-unlock LOCK_ID
   ```

### Validation

After deployment, validate:

```bash
# Check Cloud Run services
gcloud run services list --region=us-central1

# Check database
gcloud sql instances list

# Check Redis
gcloud redis instances list --region=us-central1

# Test API health
curl https://your-api-url/health
```

## 🔄 Updates and Maintenance

### Updating Infrastructure

1. Modify `terraform.tfvars` or `.tf` files
2. Plan changes: `terraform plan -var-file="terraform.tfvars"`
3. Apply changes: `terraform apply -var-file="terraform.tfvars"`

### Destroying Infrastructure

⚠️ **WARNING**: This will destroy all resources and data!

```bash
terraform destroy -var-file="terraform.tfvars"
```

## 📞 Support

- **Documentation**: See main README.md
- **Issues**: Create GitHub issues
- **Monitoring**: Check the dashboard and alerts
- **Logs**: Use Cloud Logging for debugging