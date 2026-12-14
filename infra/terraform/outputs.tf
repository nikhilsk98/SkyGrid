output "alb_dns" {
  value = local.app_ready ? aws_lb.main[0].dns_name : ""
}
output "cluster" {
  value = aws_ecs_cluster.main.name
}
output "subnets" {
  value = aws_subnet.public[*].id
}
output "security_groups" {
  value = {
    alb         = aws_security_group.alb.id
    coordinator = aws_security_group.coordinator.id
    recovery    = aws_security_group.recovery.id
    tools       = aws_security_group.tools.id
    db          = aws_security_group.db.id
  }
}
output "ecr" {
  value = local.ecr
}
output "db_services" {
  value = [for k in local.db_names : aws_ecs_service.db[k].name]
}
output "log_group" {
  value = aws_cloudwatch_log_group.main.name
}
