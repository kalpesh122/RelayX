# RelayX Terraform Variables

variable "project_id" {
  description = "The GCP project ID"
  type        = string
}

variable "region" {
  description = "The GCP region for resources"
  type        = string
  default     = "us-central1"
}

variable "environment" {
  description = "Environment name (dev, staging, prod)"
  type        = string
  validation {
    condition     = contains(["dev", "staging", "prod"], var.environment)
    error_message = "Environment must be dev, staging, or prod."
  }
}

# Database Configuration
variable "database_tier" {
  description = "Cloud SQL database tier"
  type        = string
  default     = "db-custom-2-7680"
}

variable "database_disk_size" {
  description = "Database disk size in GB"
  type        = number
  default     = 100
}

variable "database_backup_config" {
  description = "Database backup configuration"
  type = object({
    enabled                        = bool
    start_time                     = string
    location                       = string
    point_in_time_recovery_enabled = bool
    transaction_log_retention_days = number
    retained_backups              = number
  })
  default = {
    enabled                        = true
    start_time                     = "02:00"
    location                       = "us"
    point_in_time_recovery_enabled = true
    transaction_log_retention_days = 7
    retained_backups              = 7
  }
}

# Redis Configuration
variable "redis_tier" {
  description = "Redis tier (BASIC or STANDARD_HA)"
  type        = string
  default     = "STANDARD_HA"
}

variable "redis_memory_size" {
  description = "Redis memory size in GB"
  type        = number
  default     = 2
}

# Application Secrets
variable "api_key_secret" {
  description = "Secret key for API key signing"
  type        = string
  sensitive   = true
}

variable "webhook_secret" {
  description = "Secret key for webhook signing"
  type        = string
  sensitive   = true
}

# GitHub Configuration for Cloud Build
variable "github_owner" {
  description = "GitHub repository owner"
  type        = string
}

variable "github_repo" {
  description = "GitHub repository name"
  type        = string
}

# Application Configuration
variable "api_base_url" {
  description = "Base URL for the RelayX API"
  type        = string
}

# Networking Configuration
variable "vpc_cidr" {
  description = "CIDR block for VPC"
  type        = string
  default     = "10.0.0.0/16"
}

variable "private_subnet_cidr" {
  description = "CIDR block for private subnet"
  type        = string
  default     = "10.0.1.0/24"
}

# Monitoring Configuration
variable "notification_email" {
  description = "Email address for alerts and notifications"
  type        = string
  default     = ""
}

variable "slack_webhook_url" {
  description = "Slack webhook URL for notifications"
  type        = string
  default     = ""
  sensitive   = true
}

# Cloud Run Configuration
variable "cloud_run_config" {
  description = "Cloud Run service configuration"
  type = object({
    api = object({
      min_scale = number
      max_scale = number
      cpu       = string
      memory    = string
    })
    scheduler = object({
      min_scale = number
      max_scale = number
      cpu       = string
      memory    = string
    })
    delivery = object({
      min_scale = number
      max_scale = number
      cpu       = string
      memory    = string
    })
    websocket = object({
      min_scale = number
      max_scale = number
      cpu       = string
      memory    = string
    })
  })
  default = {
    api = {
      min_scale = 1
      max_scale = 100
      cpu       = "2"
      memory    = "2Gi"
    }
    scheduler = {
      min_scale = 2
      max_scale = 20
      cpu       = "2"
      memory    = "2Gi"
    }
    delivery = {
      min_scale = 3
      max_scale = 100
      cpu       = "2"
      memory    = "2Gi"
    }
    websocket = {
      min_scale = 2
      max_scale = 50
      cpu       = "2"
      memory    = "2Gi"
    }
  }
}

# Cost Management
variable "budget_amount" {
  description = "Monthly budget amount for the project"
  type        = number
  default     = 500
}

variable "budget_alert_thresholds" {
  description = "Budget alert thresholds (percentages)"
  type        = list(number)
  default     = [50, 75, 90, 100]
}

# Security Configuration
variable "allowed_ingress_cidrs" {
  description = "CIDR blocks allowed for ingress traffic"
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "enable_private_google_access" {
  description = "Enable Private Google Access for the VPC"
  type        = bool
  default     = true
}

# Backup and Disaster Recovery
variable "backup_retention_days" {
  description = "Number of days to retain backups"
  type        = number
  default     = 30
}

variable "enable_cross_region_backup" {
  description = "Enable cross-region backup for disaster recovery"
  type        = bool
  default     = true
}

# Feature Flags
variable "enable_monitoring" {
  description = "Enable monitoring and alerting"
  type        = bool
  default     = true
}

variable "enable_logging" {
  description = "Enable centralized logging"
  type        = bool
  default     = true
}

variable "enable_tracing" {
  description = "Enable distributed tracing"
  type        = bool
  default     = true
}

variable "enable_scheduled_jobs" {
  description = "Enable Cloud Scheduler jobs"
  type        = bool
  default     = true
}