# Monitoring Module for RelayX

# Notification channels
resource "google_monitoring_notification_channel" "email" {
  count = var.notification_email != "" ? 1 : 0
  
  display_name = "RelayX Email Notifications - ${var.environment}"
  type         = "email"
  
  labels = {
    email_address = var.notification_email
  }
  
  enabled = true
}

resource "google_monitoring_notification_channel" "slack" {
  count = var.slack_webhook_url != "" ? 1 : 0
  
  display_name = "RelayX Slack Notifications - ${var.environment}"
  type         = "slack"
  
  labels = {
    url = var.slack_webhook_url
  }
  
  enabled = true
}

# Local notification channels list
locals {
  notification_channels = compact([
    var.notification_email != "" ? google_monitoring_notification_channel.email[0].name : "",
    var.slack_webhook_url != "" ? google_monitoring_notification_channel.slack[0].name : "",
  ])
}

# Cloud Run service availability alert
resource "google_monitoring_alert_policy" "cloud_run_availability" {
  for_each = toset(["api", "scheduler", "delivery", "websocket"])
  
  display_name = "RelayX ${title(each.key)} Service Availability - ${var.environment}"
  combiner     = "OR"
  
  conditions {
    display_name = "${title(each.key)} service down"
    
    condition_threshold {
      filter         = "resource.type=\"cloud_run_revision\" AND resource.label.service_name=\"relayx-${each.key}\" AND metric.type=\"run.googleapis.com/container/billable_instance_time\""
      duration       = "300s"
      comparison     = "COMPARISON_EQUAL"
      threshold_value = 0
      
      aggregations {
        alignment_period   = "300s"
        per_series_aligner = "ALIGN_RATE"
      }
    }
  }
  
  notification_channels = local.notification_channels
  
  alert_strategy {
    auto_close = "1800s"
  }
}

# High error rate alert
resource "google_monitoring_alert_policy" "high_error_rate" {
  display_name = "RelayX High Error Rate - ${var.environment}"
  combiner     = "OR"
  
  conditions {
    display_name = "High 5xx error rate"
    
    condition_threshold {
      filter         = "resource.type=\"cloud_run_revision\" AND metric.type=\"run.googleapis.com/request_count\" AND metric.label.response_code_class=\"5xx\""
      duration       = "300s"
      comparison     = "COMPARISON_GREATER_THAN"
      threshold_value = 10
      
      aggregations {
        alignment_period     = "300s"
        per_series_aligner   = "ALIGN_RATE"
        cross_series_reducer = "REDUCE_SUM"
      }
    }
  }
  
  notification_channels = local.notification_channels
}

# High response latency alert
resource "google_monitoring_alert_policy" "high_latency" {
  display_name = "RelayX High Response Latency - ${var.environment}"
  combiner     = "OR"
  
  conditions {
    display_name = "Response latency over 2 seconds"
    
    condition_threshold {
      filter         = "resource.type=\"cloud_run_revision\" AND metric.type=\"run.googleapis.com/request_latencies\""
      duration       = "600s"
      comparison     = "COMPARISON_GREATER_THAN"
      threshold_value = 2000
      
      aggregations {
        alignment_period     = "300s"
        per_series_aligner   = "ALIGN_DELTA"
        cross_series_reducer = "REDUCE_PERCENTILE_95"
      }
    }
  }
  
  notification_channels = local.notification_channels
}

# Database CPU utilization alert
resource "google_monitoring_alert_policy" "database_cpu" {
  display_name = "RelayX Database High CPU - ${var.environment}"
  combiner     = "OR"
  
  conditions {
    display_name = "Database CPU over 80%"
    
    condition_threshold {
      filter         = "resource.type=\"cloudsql_database\" AND metric.type=\"cloudsql.googleapis.com/database/cpu/utilization\""
      duration       = "600s"
      comparison     = "COMPARISON_GREATER_THAN"
      threshold_value = 0.8
      
      aggregations {
        alignment_period   = "300s"
        per_series_aligner = "ALIGN_MEAN"
      }
    }
  }
  
  notification_channels = local.notification_channels
}

# Database connection count alert
resource "google_monitoring_alert_policy" "database_connections" {
  display_name = "RelayX Database High Connection Count - ${var.environment}"
  combiner     = "OR"
  
  conditions {
    display_name = "Database connections over 150"
    
    condition_threshold {
      filter         = "resource.type=\"cloudsql_database\" AND metric.type=\"cloudsql.googleapis.com/database/postgresql/num_backends\""
      duration       = "300s"
      comparison     = "COMPARISON_GREATER_THAN"
      threshold_value = 150
      
      aggregations {
        alignment_period   = "300s"
        per_series_aligner = "ALIGN_MEAN"
      }
    }
  }
  
  notification_channels = local.notification_channels
}

# Custom dashboard
resource "google_monitoring_dashboard" "relayx_dashboard" {
  dashboard_json = jsonencode({
    displayName = "RelayX ${title(var.environment)} Dashboard"
    
    gridLayout = {
      widgets = [
        {
          title = "API Request Rate"
          xyChart = {
            dataSets = [
              {
                timeSeriesQuery = {
                  timeSeriesFilter = {
                    filter = "resource.type=\"cloud_run_revision\" AND resource.label.service_name=\"relayx-api\" AND metric.type=\"run.googleapis.com/request_count\""
                    aggregation = {
                      alignmentPeriod    = "60s"
                      perSeriesAligner   = "ALIGN_RATE"
                      crossSeriesReducer = "REDUCE_SUM"
                    }
                  }
                }
                plotType = "LINE"
              }
            ]
            timeshiftDuration = "0s"
            yAxis = {
              label = "Requests/sec"
              scale = "LINEAR"
            }
          }
        },
        {
          title = "Event Ingestion Rate"
          xyChart = {
            dataSets = [
              {
                timeSeriesQuery = {
                  timeSeriesFilter = {
                    filter = "resource.type=\"cloud_run_revision\" AND metric.type=\"custom.googleapis.com/relayx/events_ingested_total\""
                    aggregation = {
                      alignmentPeriod    = "60s"
                      perSeriesAligner   = "ALIGN_RATE"
                      crossSeriesReducer = "REDUCE_SUM"
                    }
                  }
                }
                plotType = "LINE"
              }
            ]
            yAxis = {
              label = "Events/sec"
              scale = "LINEAR"
            }
          }
        },
        {
          title = "Webhook Delivery Success Rate"
          xyChart = {
            dataSets = [
              {
                timeSeriesQuery = {
                  timeSeriesFilter = {
                    filter = "resource.type=\"cloud_run_revision\" AND metric.type=\"custom.googleapis.com/relayx/deliveries_success_total\""
                    aggregation = {
                      alignmentPeriod    = "300s"
                      perSeriesAligner   = "ALIGN_RATE"
                      crossSeriesReducer = "REDUCE_SUM"
                    }
                  }
                }
                plotType = "LINE"
              }
            ]
            yAxis = {
              label = "Success Rate"
              scale = "LINEAR"
            }
          }
        },
        {
          title = "Database Connections"
          xyChart = {
            dataSets = [
              {
                timeSeriesQuery = {
                  timeSeriesFilter = {
                    filter = "resource.type=\"cloudsql_database\" AND metric.type=\"cloudsql.googleapis.com/database/postgresql/num_backends\""
                    aggregation = {
                      alignmentPeriod  = "60s"
                      perSeriesAligner = "ALIGN_MEAN"
                    }
                  }
                }
                plotType = "LINE"
              }
            ]
            yAxis = {
              label = "Connections"
              scale = "LINEAR"
            }
          }
        }
      ]
    }
  })
}

# Log-based metrics
resource "google_logging_metric" "failed_webhook_deliveries" {
  name   = "relayx_failed_webhook_deliveries_${var.environment}"
  filter = "resource.type=\"cloud_run_revision\" AND resource.labels.service_name=\"relayx-delivery\" AND severity=\"ERROR\" AND jsonPayload.message=\"webhook delivery failed\""
  
  metric_descriptor {
    metric_kind = "DELTA"
    value_type  = "INT64"
    display_name = "RelayX Failed Webhook Deliveries"
  }
  
  label_extractors = {
    tenant_id = "EXTRACT(jsonPayload.tenant_id)"
    endpoint_id = "EXTRACT(jsonPayload.endpoint_id)"
  }
}

# Budget alerts
resource "google_billing_budget" "relayx_budget" {
  count = var.budget_amount > 0 ? 1 : 0
  
  billing_account = var.billing_account_id
  display_name    = "RelayX ${title(var.environment)} Budget"
  
  budget_filter {
    projects = ["projects/${var.project_id}"]
    services = []
  }
  
  amount {
    specified_amount {
      currency_code = "USD"
      units         = tostring(floor(var.budget_amount))
      nanos         = (var.budget_amount - floor(var.budget_amount)) * 1000000000
    }
  }
  
  dynamic "threshold_rules" {
    for_each = var.budget_alert_thresholds
    content {
      threshold_percent = threshold_rules.value / 100
      spend_basis       = "CURRENT_SPEND"
    }
  }
  
  all_updates_rule {
    monitoring_notification_channels = local.notification_channels
    disable_default_iam_recipients   = true
  }
}