output "target_group_arn" {
  description = "ARN of the ALB Target Group"
  value       = aws_lb_target_group.this.arn
}

output "dns_name" {
  description = "DNS name of the ALB"
  value       = aws_lb.this.dns_name
}