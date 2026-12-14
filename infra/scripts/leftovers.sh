#!/usr/bin/env bash
# Lists any SkyGrid resource still in the account. Exit 1 if anything is left.
source "$(dirname "$0")/common.sh"
check_creds
left=0
report() { if [[ -n "$2" && "$2" != "None" ]]; then log "LEFT: $1: $2"; left=1; fi; }
report "ECS cluster" "$(aws ecs describe-clusters --clusters "$CLUSTER" --query "clusters[?status=='ACTIVE'].clusterName" --output text)"
report "VPC" "$(aws ec2 describe-vpcs --filters Name=tag:Project,Values=skygrid --query 'Vpcs[].VpcId' --output text)"
report "load balancer" "$(aws elbv2 describe-load-balancers --query "LoadBalancers[?starts_with(LoadBalancerName, '$NAME')].LoadBalancerName" --output text)"
report "target group" "$(aws elbv2 describe-target-groups --query "TargetGroups[?starts_with(TargetGroupName, '$NAME')].TargetGroupName" --output text)"
report "ECR" "$(aws ecr describe-repositories --query "repositories[?starts_with(repositoryName, '$NAME')].repositoryName" --output text)"
report "S3" "$(aws s3api list-buckets --query "Buckets[?starts_with(Name, '$NAME-results')].Name" --output text)"
report "log group" "$(aws logs describe-log-groups --log-group-name-prefix "/$NAME" --query 'logGroups[].logGroupName' --output text)"
report "security group" "$(aws ec2 describe-security-groups --filters Name=tag:Project,Values=skygrid --query 'SecurityGroups[].GroupId' --output text)"
report "ENI" "$(aws ec2 describe-network-interfaces --filters Name=tag:Project,Values=skygrid --query 'NetworkInterfaces[].NetworkInterfaceId' --output text)"
report "Elastic IP" "$(aws ec2 describe-addresses --filters Name=tag:Project,Values=skygrid --query 'Addresses[].PublicIp' --output text)"
report "NAT gateway" "$(aws ec2 describe-nat-gateways --filter Name=tag:Project,Values=skygrid Name=state,Values=available,pending --query 'NatGateways[].NatGatewayId' --output text)"
if (( left )); then log "leftovers found"; exit 1; fi
log "no SkyGrid resources left"
