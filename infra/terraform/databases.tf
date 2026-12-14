# Postgres as Fargate tasks (no RDS): one metadata DB and up to four shards.
# Storage is the task's ephemeral disk, so data lives only as long as the task.

locals {
  db_names = concat(["metadata"], [for i in range(var.shard_db_count) : "shard${i}"])
  pg_image = "public.ecr.aws/docker/library/postgres:16-alpine"
}

resource "aws_ecs_task_definition" "db" {
  for_each                 = toset(local.db_names)
  family                   = "${var.name}-${each.key}"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 512
  memory                   = 1024
  execution_role_arn       = data.aws_iam_role.lab.arn
  task_role_arn            = data.aws_iam_role.lab.arn
  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "ARM64"
  }
  container_definitions = jsonencode([{
    name      = "postgres"
    image     = local.pg_image
    essential = true
    command   = ["postgres", "-c", "max_prepared_transactions=100", "-c", "max_connections=200"]
    environment = [
      { name = "POSTGRES_USER", value = "skygrid" },
      { name = "POSTGRES_PASSWORD", value = random_password.db.result },
      { name = "POSTGRES_DB", value = "skygrid" },
    ]
    portMappings = [{ containerPort = 5432, protocol = "tcp" }]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        awslogs-group         = aws_cloudwatch_log_group.main.name
        awslogs-region        = var.region
        awslogs-stream-prefix = each.key
      }
    }
  }])
}

resource "aws_ecs_service" "db" {
  for_each        = toset(local.db_names)
  name            = "${var.name}-${each.key}"
  cluster         = aws_ecs_cluster.main.id
  task_definition = aws_ecs_task_definition.db[each.key].arn
  desired_count   = 1
  launch_type     = "FARGATE"
  # Stop the old task before starting a new one: two Postgres tasks for one
  # shard would split its data.
  deployment_minimum_healthy_percent = 0
  deployment_maximum_percent         = 100
  network_configuration {
    subnets          = [aws_subnet.public[0].id]
    security_groups  = [aws_security_group.db.id]
    assign_public_ip = true # image pull without NAT; the SG blocks inbound
  }
}
