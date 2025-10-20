# Redis Module Variables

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

variable "redis_tier" {
  description = "Redis tier (BASIC or STANDARD_HA)"
  type        = string
  default     = "STANDARD_HA"
  
  validation {
    condition     = contains(["BASIC", "STANDARD_HA"], var.redis_tier)
    error_message = "Redis tier must be either BASIC or STANDARD_HA."
  }
}

variable "redis_memory_size" {
  description = "Redis memory size in GB"
  type        = number
  default     = 2
  
  validation {
    condition     = var.redis_memory_size >= 1 && var.redis_memory_size <= 300
    error_message = "Redis memory size must be between 1 and 300 GB."
  }
}

variable "redis_reserved_ip_range" {
  description = "Reserved IP range for Redis instance"
  type        = string
  default     = ""
}

variable "enable_auth" {
  description = "Enable Redis authentication"
  type        = bool
  default     = true
}

variable "enable_tls" {
  description = "Enable TLS encryption for Redis"
  type        = bool
  default     = true
}

variable "enable_backup_replica" {
  description = "Create a backup Redis instance in another region"
  type        = bool
  default     = false
}

variable "backup_region" {
  description = "Region for backup Redis instance"
  type        = string
  default     = ""
}

variable "enable_monitoring" {
  description = "Enable monitoring alerts for Redis"
  type        = bool
  default     = true
}

variable "notification_channels" {
  description = "List of notification channel IDs for alerts"
  type        = list(string)
  default     = []
}

variable "connection_threshold" {
  description = "Threshold for Redis connection count alerts"
  type        = number
  default     = 1000
}