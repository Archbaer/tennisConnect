variable "region" {
  description = "OCI region. Home region is immutable; uk-london-1 matches docs/deploy.md"
  type        = string
  default     = "uk-london-1"
}

variable "tenancy_ocid" {
  description = "Tenancy OCID (also root compartment OCID; Console -> Profile -> Tenancy)"
  type        = string
}

variable "compartment_ocid" {
  description = "Compartment for resources; defaults to the tenancy root compartment"
  type        = string
  default     = null
}

variable "oci_config_profile" {
  description = "OCI config profile name. Empty = provider default. In Cloud Shell use the region name (e.g. uk-london-1) if auth fails"
  type        = string
  default     = ""
}

variable "availability_domain_number" {
  description = "Availability domain number (1..3); bump on 'Out of host capacity'"
  type        = number
  default     = 1
}

variable "ssh_public_key_path" {
  description = "Public key installed for the ubuntu user (private key becomes DEPLOY_SSH_KEY)"
  type        = string
  default     = "~/.ssh/tennis-oracle.pub"
}

variable "ssh_cidr" {
  description = "CIDR allowed to reach SSH port 22"
  type        = string
  default     = "0.0.0.0/0"
}

variable "shape" {
  description = "Instance shape (Always Free ARM)"
  type        = string
  default     = "VM.Standard.A1.Flex"
}

variable "ocpus" {
  description = "OCPUs for the A1 Flex instance (Always Free allows up to 4 total)"
  type        = number
  default     = 1
}

variable "memory_in_gbs" {
  description = "Memory for the A1 Flex instance (Always Free allows up to 24 GB total)"
  type        = number
  default     = 6
}

variable "boot_volume_gb" {
  description = "Boot volume size (Always Free block storage allows 200 GB total)"
  type        = number
  default     = 50
}
