# Wire together four focused modules: network, ecr, logging, ecs.

locals {
  follower_ports = {
    follower1 = 8081
    follower2 = 8082
    follower3 = 8083
    follower4 = 8084
  }
}

module "network" {
  source               = "./modules/network"
  service_name         = var.service_name
  container_port       = var.container_port
  alb_additional_ports = values(local.follower_ports)
}

module "ecr" {
  source          = "./modules/ecr"
  repository_name = var.ecr_repository_name
}

module "logging" {
  source            = "./modules/logging"
  service_name      = var.service_name
  retention_in_days = var.log_retention_days
}

# Reuse an existing IAM role for ECS tasks
data "aws_iam_role" "lab_role" {
  name = "LabRole"
}

locals {
  follower_ids = var.follower_ids
}

resource "aws_lb" "app" {
  name               = "${var.service_name}-alb"
  internal           = false
  load_balancer_type = "application"
  security_groups    = [module.network.alb_security_group_id]
  subnets            = module.network.subnet_ids

  enable_deletion_protection = false
}

resource "aws_lb_target_group" "leader" {
  name        = "${var.service_name}-leader-tg"
  port        = var.container_port
  protocol    = "HTTP"
  target_type = "ip"
  vpc_id      = module.network.vpc_id

  health_check {
    path                = "/health"
    protocol            = "HTTP"
    matcher             = "200"
    interval            = 30
    timeout             = 5
    healthy_threshold   = 2
    unhealthy_threshold = 2
  }
}

resource "aws_lb_listener" "leader" {
  load_balancer_arn = aws_lb.app.arn
  port              = 80
  protocol          = "HTTP"

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.leader.arn
  }
}

resource "aws_lb_target_group" "followers" {
  for_each = local.follower_ports

  name        = "${var.service_name}-${each.key}-tg"
  port        = var.container_port
  protocol    = "HTTP"
  target_type = "ip"
  vpc_id      = module.network.vpc_id

  health_check {
    path                = "/health"
    protocol            = "HTTP"
    matcher             = "200"
    interval            = 30
    timeout             = 5
    healthy_threshold   = 2
    unhealthy_threshold = 2
  }
}

resource "aws_lb_listener" "followers" {
  for_each = local.follower_ports

  load_balancer_arn = aws_lb.app.arn
  port              = each.value
  protocol          = "HTTP"

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.followers[each.key].arn
  }
}

module "leader_ecs" {
  source             = "./modules/ecs"
  service_name       = "${var.service_name}-leader"
  container_name     = "leader"
  image              = "${module.ecr.repository_url}:latest"
  container_port     = var.container_port
  subnet_ids         = module.network.subnet_ids
  security_group_ids = [module.network.ecs_security_group_id]
  execution_role_arn = data.aws_iam_role.lab_role.arn
  task_role_arn      = data.aws_iam_role.lab_role.arn
  log_group_name     = module.logging.log_group_name
  ecs_count          = 1
  region             = var.aws_region
  assign_public_ip   = true
  target_group_arn   = aws_lb_target_group.leader.arn
  container_command = concat([
    "--role", "leader",
    "--listen", ":${var.container_port}",
    "--strategy", var.replication_strategy,
    ], length(local.follower_ports) > 0 ? [
    "--peers",
    join(",", [for id, port in local.follower_ports : "http://${aws_lb.app.dns_name}:${port}"]),
  ] : [])
}

module "follower_ecs" {
  for_each = local.follower_ports

  source             = "./modules/ecs"
  service_name       = "${var.service_name}-${each.key}"
  container_name     = each.key
  image              = "${module.ecr.repository_url}:latest"
  container_port     = var.container_port
  subnet_ids         = module.network.subnet_ids
  security_group_ids = [module.network.ecs_security_group_id]
  execution_role_arn = data.aws_iam_role.lab_role.arn
  task_role_arn      = data.aws_iam_role.lab_role.arn
  log_group_name     = module.logging.log_group_name
  ecs_count          = 1
  region             = var.aws_region
  assign_public_ip   = true
  target_group_arn   = aws_lb_target_group.followers[each.key].arn
  container_command  = ["--role", "follower", "--listen", ":${var.container_port}", "--id", each.key]
}

// Build & push the Go app image into ECR
resource "docker_image" "app" {
  # Use the URL from the ecr module, and tag it "latest"
  name = "${module.ecr.repository_url}:latest"

  build {
    # relative path from terraform/ → src/
    context = "../src"
    # Dockerfile defaults to "Dockerfile" in that context
  }
}

resource "docker_registry_image" "app" {
  # this will push :latest → ECR
  name = docker_image.app.name
}
