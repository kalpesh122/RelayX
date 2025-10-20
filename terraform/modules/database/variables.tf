# Database Module Variables

variable "project_id" {
  description = "The GCP project ID"
  type        = string
}

variable "region" {
  description = "The GCP region"
  type        = string
}

variable "environment" {
  description = "Environment name (dev, staging, prod)"
  type        = string
}

variable "labels" {
  description = "Labels to apply to resources"
  type        = map(string)
  default     = {}
}

variable "network_id" {
  description = "The VPC network ID"
  type        = string
}

variable "subnet_id" {
  description = "The subnet ID for PgBouncer instance"
  type        = string
  default     = ""
}

variable "database_name" {
  description = "Name of the database"
  type        = string
  default     = "relayx"
}

variable "database_user" {
  description = "Database user name"
  type        = string
  default     = "relayx_user"
}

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

variable "authorized_networks" {
  description = "List of authorized networks for database access"
  type = list(object({
    name = string
    cidr = string
  }))
  default = []
}

variable "create_read_replica" {
  description = "Create a read replica instance"
  type        = bool
  default     = false
}

variable "replica_tier" {
  description = "Cloud SQL read replica tier"
  type        = string
  default     = "db-custom-1-3840"
}

variable "enable_connection_pooler" {
  description = "Enable PgBouncer connection pooler"
  type        = bool
  default     = false
}