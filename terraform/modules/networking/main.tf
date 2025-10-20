# Networking Module for RelayX

# VPC Network
resource "google_compute_network" "relayx_vpc" {
  name                    = "relayx-vpc-${var.environment}"
  auto_create_subnetworks = false
  description             = "VPC network for RelayX ${var.environment}"
}

# Private subnet for database and Redis
resource "google_compute_subnetwork" "private_subnet" {
  name          = "relayx-private-${var.environment}"
  ip_cidr_range = var.private_subnet_cidr
  region        = var.region
  network       = google_compute_network.relayx_vpc.id
  description   = "Private subnet for RelayX database and Redis"

  private_ip_google_access = var.enable_private_google_access

  log_config {
    aggregation_interval = "INTERVAL_10_MIN"
    flow_sampling       = 0.5
    metadata           = "INCLUDE_ALL_METADATA"
  }
}

# Cloud Router for NAT
resource "google_compute_router" "relayx_router" {
  name    = "relayx-router-${var.environment}"
  region  = var.region
  network = google_compute_network.relayx_vpc.id

  bgp {
    asn = 64514
  }
}

# Cloud NAT for outbound internet access
resource "google_compute_router_nat" "relayx_nat" {
  name                               = "relayx-nat-${var.environment}"
  router                             = google_compute_router.relayx_router.name
  region                             = var.region
  nat_ip_allocate_option             = "AUTO_ONLY"
  source_subnetwork_ip_ranges_to_nat = "ALL_SUBNETWORKS_ALL_IP_RANGES"

  log_config {
    enable = true
    filter = "ERRORS_ONLY"
  }
}

# Firewall rule to allow health checks
resource "google_compute_firewall" "allow_health_checks" {
  name    = "relayx-allow-health-checks-${var.environment}"
  network = google_compute_network.relayx_vpc.name

  allow {
    protocol = "tcp"
    ports    = ["8080", "8081", "8082"]
  }

  source_ranges = [
    "130.211.0.0/22",  # Google Load Balancer health checks
    "35.191.0.0/16",   # Google Load Balancer health checks
  ]

  target_tags = ["relayx-service"]
}

# Firewall rule to allow internal communication
resource "google_compute_firewall" "allow_internal" {
  name    = "relayx-allow-internal-${var.environment}"
  network = google_compute_network.relayx_vpc.name

  allow {
    protocol = "tcp"
    ports    = ["5432", "6379", "8080", "8081", "8082", "2112"]
  }

  allow {
    protocol = "icmp"
  }

  source_ranges = [var.private_subnet_cidr]
  target_tags   = ["relayx-internal"]
}

# Firewall rule for SSH access (if needed for debugging)
resource "google_compute_firewall" "allow_ssh" {
  count = var.enable_ssh_access ? 1 : 0
  
  name    = "relayx-allow-ssh-${var.environment}"
  network = google_compute_network.relayx_vpc.name

  allow {
    protocol = "tcp"
    ports    = ["22"]
  }

  source_ranges = var.ssh_source_ranges
  target_tags   = ["relayx-ssh"]
}