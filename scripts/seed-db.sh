#!/bin/bash
# Seed the demo RDS instance with synthetic patient data
# Usage: ./scripts/seed-db.sh

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

REGION="${AWS_REGION:-us-east-1}"
STACK_NAME="VettIDHealthcareDemo"

if [ ! -f cdk/cdk-outputs.json ]; then
  echo "Error: cdk/cdk-outputs.json not found. Run ./scripts/deploy.sh first."
  exit 1
fi

RDS_ENDPOINT=$(jq -r ".$STACK_NAME.RDSEndpoint" cdk/cdk-outputs.json)
RDS_SECRET_ARN=$(aws rds describe-db-instances \
  --query "DBInstances[?Endpoint.Address=='$RDS_ENDPOINT'].MasterUserSecret.SecretArn" \
  --output text \
  --region "$REGION")

if [ -z "$RDS_SECRET_ARN" ]; then
  echo "Error: Could not find RDS master secret"
  exit 1
fi

# Fetch master credentials from Secrets Manager
SECRET_JSON=$(aws secretsmanager get-secret-value --secret-id "$RDS_SECRET_ARN" --query SecretString --output text --region "$REGION")
DB_USER=$(echo "$SECRET_JSON" | jq -r .username)
DB_PASS=$(echo "$SECRET_JSON" | jq -r .password)

echo "==> Seeding patient database at $RDS_ENDPOINT"
echo "    Note: this script must run from a host with network access to the RDS instance"
echo "    (e.g., the demo enclave EC2 instance via SSM, or a bastion in the demo VPC)"

PGPASSWORD="$DB_PASS" psql \
  -h "$RDS_ENDPOINT" \
  -U "$DB_USER" \
  -d healthcorp \
  -f seed/patients.sql

echo "==> Patient database seeded"
