# RelayX Terraform Configuration
# This creates the complete GCP infrastructure for RelayX

terraform {
  required_version = ">= 1.0"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 5.0"
    }
    google-beta = {
      source  = "hashicorp/google-beta"
      version = "~> 5.0"
    }
  }
  
  # Configure remote state - uncomment and configure for production
  # backend "gcs" {
  #   bucket = "your-terraform-state-bucket"
  #   prefix = "relayx/terraform/state"
  # }
}

# Configure providers
provider "google" {
  project = var.project_id
  region  = var.region
}

provider "google-beta" {
  project = var.project_id
  region  = var.region
}

# Local values for common configurations
locals {
  common_labels = {
    application = "relayx"
    environment = var.environment
    managed_by  = "terraform"
  }
}

# Enable required GCP APIs
resource "google_project_service" "apis" {
  for_each = toset([
    "compute.googleapis.com",
    "run.googleapis.com",
    "sql-component.googleapis.com",
    "sqladmin.googleapis.com", 
    "redis.googleapis.com",
    "secretmanager.googleapis.com",
    "cloudresourcemanager.googleapis.com",
    "iam.googleapis.com",
    "cloudtrace.googleapis.com",
    "monitoring.googleapis.com",
    "logging.googleapis.com",
    "cloudbuild.googleapis.com",
    "containerregistry.googleapis.com",
    "vpcaccess.googleapis.com"
  ])

  project = var.project_id
  service = each.value

  disable_dependent_services = true
}

# VPC Network
module "networking" {
  source = "./modules/networking"
  
  project_id  = var.project_id
  region      = var.region
  environment = var.environment
  
  labels = local.common_labels
  
  depends_on = [google_project_service.apis]
}

# Cloud SQL Database
module "database" {
  source = "./modules/database"
  
  project_id  = var.project_id
  region      = var.region
  environment = var.environment
  
  network_id = module.networking.network_id
  
  database_tier          = var.database_tier
  database_disk_size     = var.database_disk_size
  database_backup_config = var.database_backup_config
  
  labels = local.common_labels
  
  depends_on = [google_project_service.apis]
}

# Redis (Memorystore)
module "redis" {
  source = "./modules/redis"
  
  project_id  = var.project_id
  region      = var.region
  environment = var.environment
  
  network_id = module.networking.network_id
  
  redis_tier         = var.redis_tier
  redis_memory_size  = var.redis_memory_size
  
  labels = local.common_labels
  
  depends_on = [google_project_service.apis]
}

# Monitoring and Observability
module "monitoring" {
  source = "./modules/monitoring"
  
  project_id  = var.project_id
  region      = var.region
  environment = var.environment
  
  labels = local.common_labels
  
  depends_on = [google_project_service.apis]
}

# VPC Connector for Cloud Run
resource "google_vpc_access_connector" "relayx_connector" {
  name          = "relayx-connector-${var.environment}"
  region        = var.region
  network       = module.networking.network_name
  ip_cidr_range = "10.8.0.0/28"
  min_instances = 2
  max_instances = 10

  depends_on = [google_project_service.apis]
}

# Service Accounts for Cloud Run services
resource "google_service_account" "cloud_run_accounts" {
  for_each = toset(["api", "scheduler", "delivery", "websocket"])
  
  account_id   = "relayx-${each.key}"
  display_name = "RelayX ${title(each.key)} Service Account"
  description  = "Service account for RelayX ${each.key} Cloud Run service"
}

# IAM bindings for service accounts
resource "google_project_iam_binding" "cloud_trace_agent" {
  project = var.project_id
  role    = "roles/cloudtrace.agent"
  
  members = [
    for sa in google_service_account.cloud_run_accounts : 
    "serviceAccount:${sa.email}"
  ]
}

resource "google_project_iam_binding" "monitoring_metric_writer" {
  project = var.project_id
  role    = "roles/monitoring.metricWriter"
  
  members = [
    for sa in google_service_account.cloud_run_accounts : 
    "serviceAccount:${sa.email}"
  ]
}

resource "google_project_iam_binding" "cloud_sql_client" {
  project = var.project_id
  role    = "roles/cloudsql.client"
  
  members = [
    for sa in google_service_account.cloud_run_accounts : 
    "serviceAccount:${sa.email}"
  ]
}

# Secrets for application configuration
resource "google_secret_manager_secret" "app_secrets" {
  for_each = toset([
    "relayx-database-url",
    "relayx-redis-url", 
    "relayx-api-key-secret",
    "relayx-webhook-secret"
  ])
  
  secret_id = each.key
  
  labels = local.common_labels
  
  replication {
    auto {}
  }
}

# Secret versions with initial values
resource "google_secret_manager_secret_version" "database_url" {
  secret = google_secret_manager_secret.app_secrets["relayx-database-url"].id
  secret_data = "postgres://${module.database.database_user}:${module.database.database_password}@${module.database.database_private_ip}:5432/${module.database.database_name}?sslmode=require"
}

resource "google_secret_manager_secret_version" "redis_url" {
  secret = google_secret_manager_secret.app_secrets["relayx-redis-url"].id
  secret_data = "redis://${module.redis.redis_host}:${module.redis.redis_port}/0"
}

resource "google_secret_manager_secret_version" "api_key_secret" {
  secret = google_secret_manager_secret.app_secrets["relayx-api-key-secret"].id
  secret_data = var.api_key_secret
}

resource "google_secret_manager_secret_version" "webhook_secret" {
  secret = google_secret_manager_secret.app_secrets["relayx-webhook-secret"].id
  secret_data = var.webhook_secret
}

# IAM bindings for secret access
resource "google_secret_manager_secret_iam_binding" "secret_access" {
  for_each = google_secret_manager_secret.app_secrets
  
  secret_id = each.value.secret_id
  role      = "roles/secretmanager.secretAccessor"
  
  members = [
    for sa in google_service_account.cloud_run_accounts : 
    "serviceAccount:${sa.email}"
  ]
}

# Cloud Build trigger for CI/CD
resource "google_cloudbuild_trigger" "relayx_build" {
  name        = "relayx-${var.environment}"
  description = "Build and deploy RelayX ${var.environment}"
  
  github {
    owner = var.github_owner
    name  = var.github_repo
    push {
      branch = var.environment == "prod" ? "^main$" : "^${var.environment}$"
    }
  }
  
  filename = "cloudbuild.yaml"
  
  substitutions = {
    _ENVIRONMENT = var.environment
    _REGION      = var.region
  }
  
  depends_on = [google_project_service.apis]
}

# Cloud Storage bucket for artifacts and backups
resource "google_storage_bucket" "relayx_artifacts" {
  name     = "relayx-artifacts-${var.project_id}-${var.environment}"
  location = var.region
  
  labels = local.common_labels
  
  uniform_bucket_level_access = true
  
  versioning {
    enabled = true
  }
  
  lifecycle_rule {
    condition {
      age = 90
    }
    action {
      type = "Delete"
    }
  }
}

# Cloud Scheduler jobs for maintenance tasks
resource "google_cloud_scheduler_job" "cleanup_events" {
  name             = "relayx-cleanup-events-${var.environment}"
  description      = "Clean up old events and delivery attempts"
  schedule         = "0 2 * * *" # Daily at 2 AM
  time_zone        = "UTC"
  attempt_deadline = "320s"
  
  http_target {
    http_method = "POST"
    uri         = "${var.api_base_url}/admin/cleanup"
    
    oidc_token {
      service_account_email = google_service_account.cloud_run_accounts["api"].email
    }
  }
  
  retry_config {
    retry_count = 3
  }
}

# Cloud Scheduler job for metrics export
resource "google_cloud_scheduler_job" "export_metrics" {
  name             = "relayx-export-metrics-${var.environment}"
  description      = "Export metrics and generate reports"
  schedule         = "0 1 * * 1" # Weekly on Monday at 1 AM
  time_zone        = "UTC"
  attempt_deadline = "600s"
  
  http_target {
    http_method = "POST"
    uri         = "${var.api_base_url}/admin/metrics/export"
    
    oidc_token {
      service_account_email = google_service_account.cloud_run_accounts["api"].email
    }
  }
  
  retry_config {
    retry_count = 2
  }
}