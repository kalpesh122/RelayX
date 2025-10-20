# Database Module for RelayX

# Generate random password for database
resource "random_password" "db_password" {
  length  = 32
  special = true
}

# Cloud SQL PostgreSQL instance
resource "google_sql_database_instance" "relayx_db" {
  name             = "relayx-db-${var.environment}"
  database_version = "POSTGRES_15"
  region           = var.region
  
  deletion_protection = var.environment == "prod" ? true : false
  
  settings {
    tier              = var.database_tier
    availability_type = var.environment == "prod" ? "REGIONAL" : "ZONAL"
    disk_size         = var.database_disk_size
    disk_type         = "PD_SSD"
    disk_autoresize   = true
    
    # Backup configuration
    backup_configuration {
      enabled                        = var.database_backup_config.enabled
      start_time                     = var.database_backup_config.start_time
      location                       = var.database_backup_config.location
      point_in_time_recovery_enabled = var.database_backup_config.point_in_time_recovery_enabled
      transaction_log_retention_days = var.database_backup_config.transaction_log_retention_days
      
      backup_retention_settings {
        retained_backups = var.database_backup_config.retained_backups
        retention_unit   = "COUNT"
      }
    }
    
    # IP configuration for private networking
    ip_configuration {
      ipv4_enabled                                  = false
      private_network                               = var.network_id
      enable_private_path_for_google_cloud_services = true
      
      dynamic "authorized_networks" {
        for_each = var.authorized_networks
        content {
          name  = authorized_networks.value.name
          value = authorized_networks.value.cidr
        }
      }
    }
    
    # Database flags for performance
    database_flags {
      name  = "shared_preload_libraries"
      value = "pg_stat_statements"
    }
    
    database_flags {
      name  = "log_statement"
      value = "all"
    }
    
    database_flags {
      name  = "log_min_duration_statement"
      value = "1000"
    }
    
    database_flags {
      name  = "max_connections"
      value = "200"
    }
    
    database_flags {
      name  = "shared_buffers"
      value = var.environment == "prod" ? "2048MB" : "256MB"
    }
    
    database_flags {
      name  = "effective_cache_size"
      value = var.environment == "prod" ? "6GB" : "1GB"
    }
    
    # Maintenance window
    maintenance_window {
      day          = 7  # Sunday
      hour         = 2  # 2 AM
      update_track = "stable"
    }
    
    # Insights configuration
    insights_config {
      query_insights_enabled  = true
      query_string_length     = 1024
      record_application_tags = true
      record_client_address   = true
    }
  }
  
  depends_on = [google_service_networking_connection.private_vpc_connection]
}

# Private service networking for Cloud SQL
resource "google_compute_global_address" "private_ip_address" {
  name          = "relayx-private-ip-${var.environment}"
  purpose       = "VPC_PEERING"
  address_type  = "INTERNAL"
  prefix_length = 16
  network       = var.network_id
}

resource "google_service_networking_connection" "private_vpc_connection" {
  network                 = var.network_id
  service                 = "servicenetworking.googleapis.com"
  reserved_peering_ranges = [google_compute_global_address.private_ip_address.name]
}

# Database
resource "google_sql_database" "relayx_database" {
  name     = var.database_name
  instance = google_sql_database_instance.relayx_db.name
  
  depends_on = [google_sql_database_instance.relayx_db]
}

# Database user
resource "google_sql_user" "relayx_user" {
  name     = var.database_user
  instance = google_sql_database_instance.relayx_db.name
  password = random_password.db_password.result
  
  depends_on = [google_sql_database_instance.relayx_db]
}

# Read replica for production (optional)
resource "google_sql_database_instance" "relayx_read_replica" {
  count = var.create_read_replica ? 1 : 0
  
  name                 = "relayx-db-replica-${var.environment}"
  master_instance_name = google_sql_database_instance.relayx_db.name
  region               = var.region
  database_version     = "POSTGRES_15"
  
  replica_configuration {
    failover_target = false
  }
  
  settings {
    tier              = var.replica_tier
    availability_type = "ZONAL"
    disk_autoresize   = true
    
    ip_configuration {
      ipv4_enabled                                  = false
      private_network                               = var.network_id
      enable_private_path_for_google_cloud_services = true
    }
  }
  
  depends_on = [google_sql_database_instance.relayx_db]
}

# Database connection pooler (PgBouncer) - optional
resource "google_compute_instance" "pgbouncer" {
  count = var.enable_connection_pooler ? 1 : 0
  
  name         = "relayx-pgbouncer-${var.environment}"
  machine_type = "e2-micro"
  zone         = "${var.region}-a"
  
  boot_disk {
    initialize_params {
      image = "ubuntu-os-cloud/ubuntu-2004-lts"
      size  = 10
      type  = "pd-standard"
    }
  }
  
  network_interface {
    network    = var.network_id
    subnetwork = var.subnet_id
  }
  
  tags = ["relayx-pgbouncer", "relayx-internal"]
  
  metadata_startup_script = templatefile("${path.module}/pgbouncer-setup.sh", {
    db_host     = google_sql_database_instance.relayx_db.private_ip_address
    db_name     = var.database_name
    db_user     = var.database_user
    db_password = random_password.db_password.result
  })
  
  service_account {
    scopes = ["cloud-platform"]
  }
}