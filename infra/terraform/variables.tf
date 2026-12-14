variable "region" {
  type    = string
  default = "us-east-1"
}

variable "name" {
  description = "Prefix for every resource name."
  type        = string
  default     = "skygrid"
}

variable "operator_cidr" {
  description = "The operator's public IP as a /32. Only this address reaches the ALB, the coordinators' and recovery metrics ports and the ops service."
  type        = string
}

variable "shard_db_count" {
  description = "Shard Postgres tasks to run (1..4). Config shards beyond this point at the metadata server, so a smoke deploy needs only two databases."
  type        = number
  default     = 4
  validation {
    condition     = var.shard_db_count >= 1 && var.shard_db_count <= 4
    error_message = "shard_db_count must be 1..4."
  }
}

variable "coordinator_count" {
  type    = number
  default = 2
}

variable "image_tag" {
  type    = string
  default = "latest"
}

variable "lab_role_name" {
  description = "Existing IAM role used as task and execution role (Learner Lab cannot create roles)."
  type        = string
  default     = "LabRole"
}

variable "db_ips" {
  description = "Private IPs of the database tasks, written by deploy.sh stage 1 into generated.auto.tfvars. Keys: metadata, shard0..shard3."
  type        = map(string)
  default     = {}
}

variable "coordinator_env" {
  description = "Extra SKYGRID_* environment for the coordinators (e.g. SKYGRID_COORDINATOR_MAX_ATTEMPTS)."
  type        = map(string)
  default     = {}
}
