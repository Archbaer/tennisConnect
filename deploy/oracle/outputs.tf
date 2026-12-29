output "public_ip" {
  description = "Public IPv4 of the VM (use as DEPLOY_HOST and in the DNS A record)"
  value       = oci_core_instance.api.public_ip
}

output "ssh_command" {
  description = "SSH into the host"
  value       = "ssh -i ~/.ssh/tennis-oracle ubuntu@${oci_core_instance.api.public_ip}"
}
