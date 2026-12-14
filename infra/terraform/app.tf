# Application tier. Created only once deploy.sh has written the database IPs
# (stage 2), because Cloud Map / Service Connect are unavailable in the lab
# account and the DSNs must carry literal private IPs.

locals {
  app_ready = length(var.db_ips) > 0
  app_count = local.app_ready ? 1 : 0
  ecr       = { for k, r in aws_ecr_repository.app : k => r.repository_url }

  dsn = { for k, ip in var.db_ips : k => "postgres://skygrid:${random_password.db.result}@${ip}:5432/skygrid?sslmode=disable" }
  # Config always lists four shards; shards without their own task point at
  # the metadata server, which never receives routed traffic (seed -shards N).
  shard_dsn = [for i in range(4) : lookup(local.dsn, "shard${i}", lookup(local.dsn, "metadata", ""))]

  db_env = concat(
    [{ name = "SKYGRID_METADATA_DSN", value = lookup(local.dsn, "metadata", "") }],
    [for i in range(4) : { name = "SKYGRID_SHARD_${i}_DSN", value = local.shard_dsn[i] }],
  )

  log_options = {
    awslogs-group  = aws_cloudwatch_log_group.main.name
    awslogs-region = var.region
  }
  arm64 = {
    operating_system_family = "LINUX"
    cpu_architecture        = "ARM64"
  }
}

# ---- coordinator ----

resource "aws_ecs_task_definition" "coordinator" {
  count                    = local.app_count
  family                   = "${var.name}-coordinator"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 512
  memory                   = 1024
  execution_role_arn       = data.aws_iam_role.lab.arn
  task_role_arn            = data.aws_iam_role.lab.arn
  runtime_platform {
    operating_system_family = local.arm64.operating_system_family
    cpu_architecture        = local.arm64.cpu_architecture
  }
  container_definitions = jsonencode([{
    name      = "coordinator"
    image     = "${local.ecr["coordinator"]}:${var.image_tag}"
    essential = true
    environment = concat(local.db_env,
      [{ name = "SKYGRID_COORDINATOR_ID", value = "auto" }],
      [for k, v in var.coordinator_env : { name = k, value = v }],
    )
    portMappings     = [{ containerPort = 8080, protocol = "tcp" }]
    logConfiguration = { logDriver = "awslogs", options = merge(local.log_options, { awslogs-stream-prefix = "coordinator" }) }
  }])
}

resource "aws_lb" "main" {
  count              = local.app_count
  name               = "${var.name}-alb"
  load_balancer_type = "application"
  security_groups    = [aws_security_group.alb.id]
  subnets            = aws_subnet.public[*].id
}

resource "aws_lb_target_group" "coordinator" {
  count                = local.app_count
  name                 = "${var.name}-coord"
  port                 = 8080
  protocol             = "HTTP"
  target_type          = "ip"
  vpc_id               = aws_vpc.main.id
  deregistration_delay = 5
  health_check {
    path                = "/health"
    interval            = 5
    timeout             = 3
    healthy_threshold   = 2
    unhealthy_threshold = 2
    matcher             = "200"
  }
}

resource "aws_lb_listener" "http" {
  count             = local.app_count
  load_balancer_arn = aws_lb.main[0].arn
  port              = 80
  protocol          = "HTTP"
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.coordinator[0].arn
  }
}

resource "aws_ecs_service" "coordinator" {
  count           = local.app_count
  name            = "${var.name}-coordinator"
  cluster         = aws_ecs_cluster.main.id
  task_definition = aws_ecs_task_definition.coordinator[0].arn
  desired_count   = var.coordinator_count
  launch_type     = "FARGATE"
  network_configuration {
    subnets          = [aws_subnet.public[0].id]
    security_groups  = [aws_security_group.coordinator.id]
    assign_public_ip = true
  }
  load_balancer {
    target_group_arn = aws_lb_target_group.coordinator[0].arn
    container_name   = "coordinator"
    container_port   = 8080
  }
  health_check_grace_period_seconds = 10
  # Experiments change the count with `aws ecs update-service`.
  lifecycle {
    ignore_changes = [desired_count]
  }
  depends_on = [aws_lb_listener.http]
}

# ---- recovery ----

resource "aws_ecs_task_definition" "recovery" {
  count                    = local.app_count
  family                   = "${var.name}-recovery"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 256
  memory                   = 512
  execution_role_arn       = data.aws_iam_role.lab.arn
  task_role_arn            = data.aws_iam_role.lab.arn
  runtime_platform {
    operating_system_family = local.arm64.operating_system_family
    cpu_architecture        = local.arm64.cpu_architecture
  }
  container_definitions = jsonencode([{
    name             = "recovery"
    image            = "${local.ecr["recovery"]}:${var.image_tag}"
    essential        = true
    command          = ["-metrics-addr", ":9101"]
    environment      = local.db_env
    portMappings     = [{ containerPort = 9101, protocol = "tcp" }]
    logConfiguration = { logDriver = "awslogs", options = merge(local.log_options, { awslogs-stream-prefix = "recovery" }) }
  }])
}

resource "aws_ecs_service" "recovery" {
  count           = local.app_count
  name            = "${var.name}-recovery"
  cluster         = aws_ecs_cluster.main.id
  task_definition = aws_ecs_task_definition.recovery[0].arn
  desired_count   = 1
  launch_type     = "FARGATE"
  network_configuration {
    subnets          = [aws_subnet.public[0].id]
    security_groups  = [aws_security_group.recovery.id]
    assign_public_ip = true
  }
}

# ---- ops (migrate / reset / seed / check) ----
# One task definition serves both the long-running ops API (service below)
# and one-off `aws ecs run-task` calls that override the command, e.g.
# ["migrate"] or ["check"].

resource "aws_ecs_task_definition" "ops" {
  count                    = local.app_count
  family                   = "${var.name}-ops"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 256
  memory                   = 512
  execution_role_arn       = data.aws_iam_role.lab.arn
  task_role_arn            = data.aws_iam_role.lab.arn
  runtime_platform {
    operating_system_family = local.arm64.operating_system_family
    cpu_architecture        = local.arm64.cpu_architecture
  }
  container_definitions = jsonencode([{
    name             = "ops"
    image            = "${local.ecr["ops"]}:${var.image_tag}"
    essential        = true
    command          = ["serve", "-addr", ":9102"]
    environment      = local.db_env
    portMappings     = [{ containerPort = 9102, protocol = "tcp" }]
    logConfiguration = { logDriver = "awslogs", options = merge(local.log_options, { awslogs-stream-prefix = "ops" }) }
  }])
}

resource "aws_ecs_service" "ops" {
  count           = local.app_count
  name            = "${var.name}-ops"
  cluster         = aws_ecs_cluster.main.id
  task_definition = aws_ecs_task_definition.ops[0].arn
  desired_count   = 1
  launch_type     = "FARGATE"
  network_configuration {
    subnets          = [aws_subnet.public[0].id]
    security_groups  = [aws_security_group.tools.id]
    assign_public_ip = true
  }
}
