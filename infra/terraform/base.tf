data "aws_caller_identity" "current" {}

# Learner Lab forbids iam:CreateRole; every task uses the existing LabRole.
data "aws_iam_role" "lab" {
  name = var.lab_role_name
}

resource "aws_ecr_repository" "app" {
  for_each             = toset(["coordinator", "recovery", "ops"])
  name                 = "${var.name}-${each.key}"
  force_delete         = true
  image_tag_mutability = "MUTABLE"
}

resource "aws_ecs_cluster" "main" {
  name = var.name
}

resource "aws_cloudwatch_log_group" "main" {
  name              = "/${var.name}"
  retention_in_days = 1
}

# The results bucket is created and removed by deploy.sh / destroy.sh with the
# AWS CLI: the lab's service control policy denies the object-lock read the
# Terraform provider performs on every bucket refresh.

resource "random_password" "db" {
  length  = 24
  special = false
}
