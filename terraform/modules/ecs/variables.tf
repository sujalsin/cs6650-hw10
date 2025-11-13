variable "service_name" {
  type        = string
  description = "Base name for ECS resources"
}

variable "container_name" {
  type        = string
  description = "Logical container name"
  default     = null
}

variable "image" {
  type        = string
  description = "ECR image URI (with tag)"
}

variable "container_port" {
  type        = number
  description = "Port your app listens on"
}

variable "subnet_ids" {
  type        = list(string)
  description = "Subnets for FARGATE tasks"
}

variable "security_group_ids" {
  type        = list(string)
  description = "SGs for FARGATE tasks"
}

variable "assign_public_ip" {
  type        = bool
  description = "Assign public IP to tasks"
  default     = true
}

variable "execution_role_arn" {
  type        = string
  description = "ECS Task Execution Role ARN"
}

variable "task_role_arn" {
  type        = string
  description = "IAM Role ARN for app permissions"
}

variable "log_group_name" {
  type        = string
  description = "CloudWatch log group name"
}

variable "ecs_count" {
  type        = number
  default     = 1
  description = "Desired Fargate task count"
}

variable "region" {
  type        = string
  description = "AWS region (for awslogs driver)"
}

variable "container_command" {
  type        = list(string)
  description = "Optional override command arguments"
  default     = []
}

variable "environment" {
  type        = map(string)
  description = "Environment variables for the container"
  default     = {}
}

variable "target_group_arn" {
  type        = string
  description = "Attach service to this target group"
  default     = null
}

variable "cpu" {
  type        = string
  default     = "256"
  description = "vCPU units"
}

variable "memory" {
  type        = string
  default     = "512"
  description = "Memory (MiB)"
}
