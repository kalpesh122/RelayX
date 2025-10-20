# Redis Module for RelayX

# Redis instance (Memorystore)
resource "google_redis_instance" "relayx_redis" {
  name           = "relayx-redis-${var.environment}"
  tier           = var.redis_tier
  memory_size_gb = var.redis_memory_size
  region         = var.region
  
  location_id             = "${var.region}-a"
  alternative_location_id = var.redis_tier == "STANDARD_HA" ? "${var.region}-b" : null
  
  authorized_network = var.network_id
  connect_mode       = "PRIVATE_SERVICE_ACCESS"
  
  redis_version     = "REDIS_7_0"
  display_name      = "RelayX Redis ${var.environment}"
  reserved_ip_range = var.redis_reserved_ip_range
  
  # Redis configuration
  redis_configs = {
    maxmemory-policy = "allkeys-lru"
    notify-keyspace-events = "Ex"
    timeout = "300"
  }
  
  # Maintenance policy
  maintenance_policy {
    weekly_maintenance_window {
      day = "SUNDAY"
      start_time {
        hours   = 2
        minutes = 0
        seconds = 0
        nanos   = 0
      }
    }
  }
  
  # Auth configuration
  auth_enabled = var.enable_auth
  transit_encryption_mode = var.enable_tls ? "SERVER_AUTHENTICATION" : "DISABLED"
  
  labels = var.labels
}

# Redis backup schedule (if supported in the region)
resource "google_redis_instance" "relayx_redis_backup" {
  count = var.enable_backup_replica ? 1 : 0
  
  name           = "relayx-redis-backup-${var.environment}"
  tier           = "BASIC"
  memory_size_gb = var.redis_memory_size
  region         = var.backup_region != "" ? var.backup_region : var.region
  
  location_id = var.backup_region != "" ? "${var.backup_region}-a" : "${var.region}-c"
  
  authorized_network = var.network_id
  connect_mode       = "PRIVATE_SERVICE_ACCESS"
  
  redis_version = "REDIS_7_0"
  display_name  = "RelayX Redis Backup ${var.environment}"
  
  redis_configs = {
    maxmemory-policy = "allkeys-lru"
  }
  
  labels = merge(var.labels, {
    role = "backup"
  })
}

# Cloud Monitoring alert policy for Redis memory usage
resource "google_monitoring_alert_policy" "redis_memory_usage" {
  count = var.enable_monitoring ? 1 : 0
  
  display_name = "RelayX Redis Memory Usage - ${var.environment}"
  combiner     = "OR"
  
  conditions {
    display_name = "Redis memory usage over 80%"
    
    condition_threshold {
      filter          = "resource.type=\"gce_instance\" AND metric.type=\"redis.googleapis.com/stats/memory/usage_ratio\""
      duration        = "300s"
      comparison      = "COMPARISON_GREATER_THAN"
      threshold_value = 0.8
      
      aggregations {
        alignment_period   = "300s"
        per_series_aligner = "ALIGN_MEAN"
      }
    }
  }
  
  notification_channels = var.notification_channels
  
  alert_strategy {
    auto_close = "1800s"
  }
}

# Cloud Monitoring alert policy for Redis connection count
resource "google_monitoring_alert_policy" "redis_connection_count" {
  count = var.enable_monitoring ? 1 : 0
  
  display_name = "RelayX Redis Connection Count - ${var.environment}"
  combiner     = "OR"
  
  conditions {
    display_name = "Redis connection count over threshold"
    
    condition_threshold {
      filter          = "resource.type=\"gce_instance\" AND metric.type=\"redis.googleapis.com/clients/connected\""
      duration        = "300s"
      comparison      = "COMPARISON_GREATER_THAN"
      threshold_value = var.connection_threshold
      
      aggregations {
        alignment_period   = "300s"
        per_series_aligner = "ALIGN_MEAN"
      }
    }
  }
  
  notification_channels = var.notification_channels
}