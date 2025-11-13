# Region to deploy into
variable "aws_region" {
  type    = string
  default = "us-west-2"
}

# ECR & ECS settings
variable "ecr_repository_name" {
  type    = string
  default = "ecr_service"
}

variable "service_name" {
  type    = string
  default = "CS6650L2"
}

variable "container_port" {
  type    = number
  default = 8080
}

# How long to keep logs
variable "log_retention_days" {
  type    = number
  default = 7
}

variable "follower_ids" {
  description = "Identifiers for follower services"
  type        = list(string)
  default     = ["follower1", "follower2", "follower3", "follower4"]
}

variable "replication_strategy" {
  description = "Default replication strategy for the leader (strong|fast|quorum)"
  type        = string
  default     = "quorum"
}
