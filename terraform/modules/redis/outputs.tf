# Redis Module Outputs

output "redis_instance_id" {
  description = "The ID of the Redis instance"
  value       = google_redis_instance.relayx_redis.id
}

output "redis_host" {
  description = "The IP address of the Redis instance"
  value       = google_redis_instance.relayx_redis.host
}

output "redis_port" {
  description = "The port of the Redis instance"
  value       = google_redis_instance.relayx_redis.port
}

output "redis_memory_size_gb" {
  description = "The memory size of the Redis instance in GB"
  value       = google_redis_instance.relayx_redis.memory_size_gb
}

output "redis_current_location_id" {
  description = "The current zone where the Redis instance is located"
  value       = google_redis_instance.relayx_redis.current_location_id
}

output "redis_persistence_iam_identity" {
  description = "The service account used for persistence operations"
  value       = google_redis_instance.relayx_redis.persistence_iam_identity
}

output "redis_auth_string" {
  description = "The auth string for Redis instance"
  value       = google_redis_instance.relayx_redis.auth_string
  sensitive   = true
}

output "redis_server_ca_certs" {
  description = "List of server CA certificates for Redis instance"
  value       = google_redis_instance.relayx_redis.server_ca_certs
  sensitive   = true
}

output "backup_redis_host" {
  description = "The IP address of the backup Redis instance"
  value       = var.enable_backup_replica ? google_redis_instance.relayx_redis_backup[0].host : null
}

output "backup_redis_port" {
  description = "The port of the backup Redis instance"
  value       = var.enable_backup_replica ? google_redis_instance.relayx_redis_backup[0].port : null
}