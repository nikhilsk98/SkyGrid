#!/usr/bin/env bash
# Tears everything down: terraform destroy (ECR repos and the S3 bucket are
# force-deleted), then the leftover check. Safe to run more than once.
source "$(dirname "$0")/common.sh"
check_creds || { log "refresh the lab credentials, then run infra/scripts/destroy.sh and infra/scripts/leftovers.sh"; exit 1; }
tf init -input=false >/dev/null
CIDR="${OPERATOR_CIDR:-0.0.0.0/32}"
for attempt in 1 2 3; do
  if tf destroy -input=false -auto-approve -var "operator_cidr=$CIDR" >/dev/null; then break; fi
  log "destroy attempt $attempt failed; retrying in 20 s"; sleep 20
done
# ECR repos are force_delete; this catches any created outside Terraform.
for r in $(aws ecr describe-repositories --query "repositories[?starts_with(repositoryName, '$NAME-')].repositoryName" --output text 2>/dev/null); do
  aws ecr delete-repository --repository-name "$r" --force >/dev/null && log "deleted ECR repo $r"
done
for b in $(aws s3api list-buckets --query "Buckets[?starts_with(Name, '$NAME-results')].Name" --output text 2>/dev/null); do
  aws s3 rb "s3://$b" --force >/dev/null && log "deleted bucket $b"
done
rm -f "$STATE_DIR/bucket"
rm -f "$TF_DIR/generated.auto.tfvars" "$REPO_DIR/deploy/prometheus/targets/aws.json"
[[ -f "$STATE_DIR/session_start" ]] && date +%s > "$STATE_DIR/session_end"
"$(dirname "$0")/leftovers.sh"
