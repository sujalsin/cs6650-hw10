output "leader_cluster_name" {
  description = "ECS cluster name for the leader service"
  value       = module.leader_ecs.cluster_name
}

output "leader_service_name" {
  description = "ECS service name for the leader"
  value       = module.leader_ecs.service_name
}

output "alb_dns_name" {
  description = "Public DNS name of the Application Load Balancer"
  value       = aws_lb.app.dns_name
}

output "follower_service_names" {
  description = "ECS service names for each follower"
  value       = [for k, mod in module.follower_ecs : mod.service_name]
}