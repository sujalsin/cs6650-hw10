variable "service_name" {
  description = "Base name for ALB resources"
  type        = string
}

variable "container_port" {
  description = "Port the container listens on"
  type        = number
}

variable "vpc_id" {
  description = "ID of the VPC"
  type        = string
}

variable "subnet_ids" {
  description = "Subnet IDs for the ALB"
  type        = list(string)
}

variable "security_group_ids" {
  description = "Security Group IDs for the ALB"
  type        = list(string)
}