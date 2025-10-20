# Networking Module Outputs

output "network_id" {
  description = "The ID of the VPC network"
  value       = google_compute_network.relayx_vpc.id
}

output "network_name" {
  description = "The name of the VPC network"
  value       = google_compute_network.relayx_vpc.name
}

output "network_self_link" {
  description = "The self-link of the VPC network"
  value       = google_compute_network.relayx_vpc.self_link
}

output "private_subnet_id" {
  description = "The ID of the private subnet"
  value       = google_compute_subnetwork.private_subnet.id
}

output "private_subnet_name" {
  description = "The name of the private subnet"
  value       = google_compute_subnetwork.private_subnet.name
}

output "private_subnet_cidr" {
  description = "The CIDR range of the private subnet"
  value       = google_compute_subnetwork.private_subnet.ip_cidr_range
}

output "router_name" {
  description = "The name of the Cloud Router"
  value       = google_compute_router.relayx_router.name
}

output "nat_name" {
  description = "The name of the Cloud NAT"
  value       = google_compute_router_nat.relayx_nat.name
}