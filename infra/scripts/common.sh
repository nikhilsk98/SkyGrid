# Shared helpers for the infra scripts. Source it; do not run it.
# shellcheck shell=bash
set -euo pipefail
INFRA_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck disable=SC2034
REPO_DIR="$(cd "$INFRA_DIR/.." && pwd)"
TF_DIR="$INFRA_DIR/terraform"
STATE_DIR="$INFRA_DIR/state"          # gitignored: run logs, session times
mkdir -p "$STATE_DIR"
export AWS_REGION="${AWS_REGION:-us-east-1}"
export AWS_DEFAULT_REGION="$AWS_REGION" AWS_PAGER=""
NAME="${NAME:-skygrid}"
CLUSTER="$NAME"

log() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*" >&2; }

# check_creds: fail unless the current credentials work. Never prints them.
check_creds() {
  aws sts get-caller-identity --query Account --output text >/dev/null 2>&1 || {
    log "AWS credentials are missing or expired: refresh the lab session"; return 1; }
}

# minutes_left: Learner Lab credentials last about 4 hours from the time the
# credentials file was written. CREDS_HOURS overrides the lifetime.
minutes_left() {
  local f="${AWS_SHARED_CREDENTIALS_FILE:-$HOME/.aws/credentials}" hours="${CREDS_HOURS:-4}"
  local mtime now
  mtime=$(stat -f %m "$f" 2>/dev/null || stat -c %Y "$f")
  now=$(date +%s)
  echo $(( (mtime + hours*3600 - now) / 60 ))
}

tf() { terraform -chdir="$TF_DIR" "$@"; }

operator_cidr() {
  if [[ -n "${OPERATOR_CIDR:-}" ]]; then echo "$OPERATOR_CIDR"; return; fi
  echo "$(curl -fsS https://checkip.amazonaws.com | tr -d '[:space:]')/32"
}

# task_ips SERVICE FIELD: FIELD is private or public. One IP per line.
task_ips() {
  local svc="$1" field="$2" arns
  arns=$(aws ecs list-tasks --cluster "$CLUSTER" --service-name "$svc" --desired-status RUNNING --query 'taskArns' --output text 2>/dev/null || true)
  [[ -z "$arns" || "$arns" == "None" ]] && return 0
  if [[ "$field" == private ]]; then
    aws ecs describe-tasks --cluster "$CLUSTER" --tasks $arns \
      --query "tasks[?lastStatus=='RUNNING'].attachments[].details[?name=='privateIPv4Address'].value[]" --output text | tr '\t' '\n'
  else
    local enis
    enis=$(aws ecs describe-tasks --cluster "$CLUSTER" --tasks $arns \
      --query "tasks[?lastStatus=='RUNNING'].attachments[].details[?name=='networkInterfaceId'].value[]" --output text)
    [[ -z "$enis" ]] && return 0
    aws ec2 describe-network-interfaces --network-interface-ids $enis \
      --query 'NetworkInterfaces[].Association.PublicIp' --output text | tr '\t' '\n'
  fi
}
