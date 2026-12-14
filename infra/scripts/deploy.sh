#!/usr/bin/env bash
# Two-stage deploy of SkyGrid to ECS Fargate (ARM64).
#   stage 1: S3 bucket (CLI), network, ECR, cluster, logs and the database services
#   images : build linux/arm64 images and push them to ECR
#   stage 2: read the database tasks' private IPs into generated.auto.tfvars,
#            then apply the application tier; run migrations through ops.
# Env: SHARD_DB_COUNT (4), COORDINATOR_COUNT (2), IMAGE_TAG (git short sha),
#      OPERATOR_CIDR (auto-detected), SKIP_BUILD=1 to reuse pushed images.
source "$(dirname "$0")/common.sh"
SHARD_DB_COUNT="${SHARD_DB_COUNT:-4}"
COORDINATOR_COUNT="${COORDINATOR_COUNT:-2}"
IMAGE_TAG="${IMAGE_TAG:-$(git -C "$REPO_DIR" rev-parse --short HEAD)}"

check_creds
left=$(minutes_left)
log "lab credentials: about $left minutes left"
if (( left < ${MIN_MINUTES:-40} )); then log "too little time left; not deploying"; exit 1; fi
# A new session starts unless one is still open (start without end).
if [[ ! -f "$STATE_DIR/session_start" || -f "$STATE_DIR/session_end" ]]; then
  date +%s > "$STATE_DIR/session_start"; rm -f "$STATE_DIR/session_end"
fi

CIDR=$(operator_cidr)
VARS=(-var "operator_cidr=$CIDR" -var "shard_db_count=$SHARD_DB_COUNT" -var "coordinator_count=$COORDINATOR_COUNT" -var "image_tag=$IMAGE_TAG")
tf init -input=false >/dev/null

if [[ ! -s "$STATE_DIR/bucket" ]]; then
  b="$NAME-results-$(aws sts get-caller-identity --query Account --output text)-$(date +%s)"
  aws s3api create-bucket --bucket "$b" >/dev/null && echo "$b" > "$STATE_DIR/bucket"
  log "created bucket $b"
fi

log "stage 1: base + databases"
rm -f "$TF_DIR/generated.auto.tfvars"
tf apply -input=false -auto-approve "${VARS[@]}" \
  -target=aws_vpc.main -target=aws_internet_gateway.main -target=aws_subnet.public \
  -target=aws_route_table.public -target=aws_route_table_association.public \
  -target=aws_security_group.db -target=aws_ecr_repository.app -target=aws_ecs_cluster.main \
-target=aws_cloudwatch_log_group.main -target=aws_ecs_service.db >/dev/null

if [[ "${SKIP_BUILD:-0}" != 1 ]]; then
  log "building and pushing linux/arm64 images ($IMAGE_TAG)"
  ACCOUNT=$(aws sts get-caller-identity --query Account --output text)
  REG="$ACCOUNT.dkr.ecr.$AWS_REGION.amazonaws.com"
  aws ecr get-login-password | docker login --username AWS --password-stdin "$REG" >/dev/null 2>&1
  for svc in coordinator recovery ops; do
    docker buildx build --platform linux/arm64 -f "$REPO_DIR/deploy/Dockerfile" --build-arg SERVICE=$svc \
      -t "$REG/$NAME-$svc:$IMAGE_TAG" --push "$REPO_DIR" >/dev/null
    log "  pushed $svc"
  done
fi

log "waiting for database tasks"
dbs=(metadata); for ((i=0; i<SHARD_DB_COUNT; i++)); do dbs+=("shard$i"); done
svcs=(); for d in "${dbs[@]}"; do svcs+=("$NAME-$d"); done
aws ecs wait services-stable --cluster "$CLUSTER" --services "${svcs[@]}"
{
  echo "# written by deploy.sh: private IPs of the database tasks"
  echo "db_ips = {"
  for d in "${dbs[@]}"; do
    ip=$(task_ips "$NAME-$d" private | head -1)
    [[ -n "$ip" ]] || { log "no IP for $d"; exit 1; }
    echo "  $d = \"$ip\""
  done
  echo "}"
} > "$TF_DIR/generated.auto.tfvars"
log "database IPs written"

log "stage 2: application tier"
tf apply -input=false -auto-approve "${VARS[@]}" >/dev/null
# The coordinators need the schema to start, so migrate through ops first;
# ECS keeps restarting coordinator tasks until then.
aws ecs wait services-stable --cluster "$CLUSTER" --services "$NAME-ops"
OPS_IP=$(task_ips "$NAME-ops" public | head -1)
echo "http://$OPS_IP:9102" > "$STATE_DIR/ops_url"
for _ in $(seq 1 30); do curl -fsS "http://$OPS_IP:9102/health" >/dev/null 2>&1 && break; sleep 2; done
log "migrate: $(curl -fsS -XPOST "http://$OPS_IP:9102/migrate" | tr -d '\n ' )"
aws ecs wait services-stable --cluster "$CLUSTER" --services "$NAME-recovery" "$NAME-coordinator"
ALB=$(tf output -raw alb_dns)
echo "http://$ALB" > "$STATE_DIR/alb_url"
for _ in $(seq 1 30); do curl -fsS "http://$ALB/health" >/dev/null 2>&1 && break; sleep 2; done
log "ALB health: $(curl -fsS "http://$ALB/health" || echo FAIL)"
"$(dirname "$0")/targets.sh" once
log "deploy complete: ALB http://$ALB  ops http://$OPS_IP:9102"
