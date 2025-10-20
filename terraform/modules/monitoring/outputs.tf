# Monitoring Module Outputs

output "email_notification_channel" {
  description = "Email notification channel name"
  value       = var.notification_email != "" ? google_monitoring_notification_channel.email[0].name : null
}

output "slack_notification_channel" {
  description = "Slack notification channel name"
  value       = var.slack_webhook_url != "" ? google_monitoring_notification_channel.slack[0].name : null
}

output "dashboard_url" {
  description = "URL to the RelayX monitoring dashboard"
  value       = "https://console.cloud.google.com/monitoring/dashboards/custom/${basename(google_monitoring_dashboard.relayx_dashboard.id)}?project=${var.project_id}"
}

output "notification_channels" {
  description = "List of all notification channel names"
  value = compact([
    var.notification_email != "" ? google_monitoring_notification_channel.email[0].name : "",
    var.slack_webhook_url != "" ? google_monitoring_notification_channel.slack[0].name : "",
  ])
}

output "alert_policies" {
  description = "List of created alert policy names"
  value = concat(
    [for policy in google_monitoring_alert_policy.cloud_run_availability : policy.name],
    [
      google_monitoring_alert_policy.high_error_rate.name,
      google_monitoring_alert_policy.high_latency.name,
      google_monitoring_alert_policy.database_cpu.name,
      google_monitoring_alert_policy.database_connections.name,
    ]
  )
}

output "log_based_metrics" {
  description = "List of created log-based metrics"
  value = [
    google_logging_metric.failed_webhook_deliveries.name,
  ]
}