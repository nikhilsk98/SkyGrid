# SkyGrid on AWS (ECS Fargate, ARM64)

Terraform plus scripts for the experiment deployment in an AWS Learner Lab
account. Owner: Nikhil.

## What gets created

| Piece | Details |
|---|---|
| Network | VPC `10.42.0.0/16`, 2 public subnets in 2 AZs, internet gateway. **No NAT gateway, no VPC endpoints.** Tasks get public IPs to pull images; security groups admit nothing from the internet except the operator's `/32`. |
| Databases | Postgres 16 (`public.ecr.aws/docker/library/postgres:16-alpine`) as Fargate services: `metadata` + `shard0..3`, 0.5 vCPU / 1 GB, ephemeral storage, `max_prepared_transactions=100`, `max_connections=200`. SG: 5432 only from the coordinator, recovery and tools SGs. |
| Coordinators | Fargate service behind an ALB (HTTP 80, health check `/health`, deregistration delay 5 s), 0.5 vCPU / 1 GB, `coordinator_count` replicas. `SKYGRID_COORDINATOR_ID=auto` gives each replica an ID derived from its host name. |
| Recovery | One Fargate task, 0.25 vCPU / 0.5 GB, metrics on 9101 (operator only). |
| Ops | `cmd/ops` as a service on 9102 (operator only): `POST /migrate`, `POST /reset`, `POST /seed?shards=N&placement=P`, `GET /check`. The same task definition can run one-off with `aws ecs run-task --overrides` (command `["migrate"]`, `["check"]`). |
| Images | ECR repos `skygrid-coordinator`, `skygrid-recovery`, `skygrid-ops`; built with `docker buildx --platform linux/arm64`. |
| Other | CloudWatch log group `/skygrid` (1-day retention); results bucket (created and removed by the scripts, see below). |

Not used, on purpose: RDS, ElastiCache, NAT, Cloud Map / Service Connect
(denied in the lab), IAM resources (`LabRole` is read with a data source and
used as task and execution role).

## Scripts

| Script | Does |
|---|---|
| `scripts/deploy.sh` | Stage 1: bucket, network, ECR, cluster, logs, DB services (`-target`). Builds and pushes arm64 images. Reads the DB tasks' private IPs into `terraform/generated.auto.tfvars` (gitignored). Stage 2: application tier. Migrates through ops, waits for the ALB. Writes `infra/state/{alb_url,ops_url}`. Env: `SHARD_DB_COUNT`, `COORDINATOR_COUNT`, `IMAGE_TAG`, `OPERATOR_CIDR`, `SKIP_BUILD`. |
| `scripts/targets.sh [once]` | Writes `deploy/prometheus/targets/aws.json` from the coordinators' and recovery's public IPs (every 15 s, or once). The local Prometheus (`make obs-up`) scrapes them. |
| `scripts/destroy.sh` | `terraform destroy` (3 tries), deletes ECR repos and the results bucket, then runs `leftovers.sh`. |
| `scripts/leftovers.sh` | Lists any SkyGrid resource still in the account; exit 1 if anything is left. |
| `scripts/cost_estimate.sh [minutes]` | Estimated spend: Fargate ARM vCPU-h and GB-h, ALB hour + 1 LCU, public IPv4 at $0.005/h each, logs. |

Typical session:

```bash
aws sts get-caller-identity             # credentials alive?
trap infra/scripts/destroy.sh EXIT      # always tear down
infra/scripts/deploy.sh                 # ~5 min
TARGET=aws experiments/e2/run.sh        # ...
```

## Lab-specific notes

- The lab's service control policy denies `s3:GetBucketObjectLockConfiguration`,
  which the Terraform AWS provider reads on every bucket refresh, so the
  results bucket is managed with the AWS CLI in `deploy.sh` / `destroy.sh`.
- Database task IPs are literal private IPs (no service discovery). If a
  database task is replaced, rerun `deploy.sh` (it rewrites the IPs and
  updates the task definitions).
- `shard_db_count < 4` (smoke deploys only) points the unused config shards at
  the metadata server. Only use it with `seed -shards 1`, and do not trust the
  checker there: the aliased shards show the same rows several times.
- State is local (`terraform/terraform.tfstate`, gitignored).
