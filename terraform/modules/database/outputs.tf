# Database Module Outputs

output "database_instance_name" {
  description = "The name of the Cloud SQL instance"
  value       = google_sql_database_instance.relayx_db.name
}

output "database_connection_name" {
  description = "The connection name of the Cloud SQL instance"
  value       = google_sql_database_instance.relayx_db.connection_name
}

output "database_private_ip" {
  description = "The private IP address of the Cloud SQL instance"
  value       = google_sql_database_instance.relayx_db.private_ip_address
}

output "database_name" {
  description = "The name of the database"
  value       = google_sql_database.relayx_database.name
}

output "database_user" {
  description = "The database user name"
  value       = google_sql_user.relayx_user.name
}

output "database_password" {
  description = "The database password"
  value       = random_password.db_password.result
  sensitive   = true
}

output "read_replica_connection_name" {
  description = "The connection name of the read replica (if created)"
  value       = var.create_read_replica ? google_sql_database_instance.relayx_read_replica[0].connection_name : null
}

output "read_replica_private_ip" {
  description = "The private IP address of the read replica (if created)"
  value       = var.create_read_replica ? google_sql_database_instance.relayx_read_replica[0].private_ip_address : null
}

output "pgbouncer_private_ip" {
  description = "The private IP address of the PgBouncer instance (if created)"
  value       = var.enable_connection_pooler ? google_compute_instance.pgbouncer[0].network_interface[0].network_ip : null
}