# RelayX Terraform Outputs

# Networking Outputs
output "vpc_network_name" {
  description = "Name of the VPC network"
  value       = module.networking.network_name
}

output "private_subnet_name" {
  description = "Name of the private subnet"
  value       = module.networking.private_subnet_name
}

output "vpc_connector_name" {
  description = "Name of the VPC connector for Cloud Run"
  value       = google_vpc_access_connector.relayx_connector.name
}

# Database Outputs
output "database_connection_name" {
  description = "Cloud SQL instance connection name"
  value       = module.database.database_connection_name
}

output "database_private_ip" {
  description = "Private IP address of the database"
  value       = module.database.database_private_ip
  sensitive   = true
}

output "database_name" {
  description = "Name of the database"
  value       = module.database.database_name
}

# Redis Outputs
output "redis_host" {
  description = "Redis instance host"
  value       = module.redis.redis_host
  sensitive   = true
}

output "redis_port" {
  description = "Redis instance port"
  value       = module.redis.redis_port
}

# Service Account Outputs
output "service_account_emails" {
  description = "Email addresses of the Cloud Run service accounts"
  value = {
    for name, sa in google_service_account.cloud_run_accounts : 
    name => sa.email
  }
}

# Secret Manager Outputs
output "secret_names" {
  description = "Names of the created secrets"
  value = {
    for name, secret in google_secret_manager_secret.app_secrets : 
    name => secret.secret_id
  }
}

# Cloud Build Outputs
output "cloud_build_trigger_id" {
  description = "ID of the Cloud Build trigger"
  value       = google_cloudbuild_trigger.relayx_build.trigger_id
}

# Storage Outputs
output "artifacts_bucket_name" {
  description = "Name of the artifacts storage bucket"
  value       = google_storage_bucket.relayx_artifacts.name
}

# Monitoring Outputs
output "monitoring_dashboard_url" {
  description = "URL to the monitoring dashboard"
  value       = module.monitoring.dashboard_url
}

output "notification_channels" {
  description = "List of notification channel names"
  value       = module.monitoring.notification_channels
}

# Cloud Scheduler Outputs
output "scheduler_job_names" {
  description = "Names of the Cloud Scheduler jobs"
  value = [
    google_cloud_scheduler_job.cleanup_events.name,
    google_cloud_scheduler_job.export_metrics.name,
  ]
}

# Connection Information
output "connection_info" {
  description = "Connection information for services"
  value = {
    database_url = "postgres://${module.database.database_user}:${module.database.database_password}@${module.database.database_private_ip}:5432/${module.database.database_name}?sslmode=require"
    redis_url    = "redis://${module.redis.redis_host}:${module.redis.redis_port}/0"
  }
  sensitive = true
}

# Deployment Instructions
output "deployment_instructions" {
  description = "Instructions for deploying RelayX"
  value = <<-EOT
    RelayX infrastructure has been created successfully!
    
    Next steps:
    1. Build and push the Docker image:
       gcloud builds submit --tag gcr.io/${var.project_id}/relayx:latest
    
    2. Deploy the Cloud Run services:
       cd deployments/cloudrun
       ./deploy.sh ${var.environment} ${var.project_id}
    
    3. Set up monitoring and alerting by visiting:
       ${module.monitoring.dashboard_url}
    
    4. Create your first tenant using the CLI:
       ./bin/relayx-cli tenant create --name "My First Tenant"
    
    Important URLs:
    - Monitoring Dashboard: ${module.monitoring.dashboard_url}
    - Cloud Build Triggers: https://console.cloud.google.com/cloud-build/triggers?project=${var.project_id}
    - Cloud Run Services: https://console.cloud.google.com/run?project=${var.project_id}
    - Secret Manager: https://console.cloud.google.com/security/secret-manager?project=${var.project_id}
  EOT
}

# Environment Summary
output "environment_summary" {
  description = "Summary of the deployed environment"
  value = {
    project_id          = var.project_id
    environment         = var.environment
    region              = var.region
    database_tier       = var.database_tier
    redis_tier          = var.redis_tier
    vpc_connector       = google_vpc_access_connector.relayx_connector.name
    artifacts_bucket    = google_storage_bucket.relayx_artifacts.name
    service_accounts    = length(google_service_account.cloud_run_accounts)
    secrets_created     = length(google_secret_manager_secret.app_secrets)
    monitoring_enabled  = var.enable_monitoring
    scheduled_jobs      = var.enable_scheduled_jobs
  }
}