#!/bin/bash
# Provision the HealthCorp database credential into the org vault
# Usage: ./scripts/provision-credential.sh

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

REGION="${AWS_REGION:-us-east-1}"
STACK_NAME="VettIDHealthcareDemo"

if [ ! -f cdk/cdk-outputs.json ]; then
  echo "Error: cdk/cdk-outputs.json not found. Run ./scripts/deploy.sh first."
  exit 1
fi

# Get the demo service URL (where the admin API lives)
DEMO_URL=$(jq -r ".$STACK_NAME.DemoURL" cdk/cdk-outputs.json)
RDS_ENDPOINT=$(jq -r ".$STACK_NAME.RDSEndpoint" cdk/cdk-outputs.json)

# Fetch RDS master credentials
RDS_SECRET_ARN=$(aws rds describe-db-instances \
  --query "DBInstances[?Endpoint.Address=='$RDS_ENDPOINT'].MasterUserSecret.SecretArn" \
  --output text \
  --region "$REGION")
SECRET_JSON=$(aws secretsmanager get-secret-value --secret-id "$RDS_SECRET_ARN" --query SecretString --output text --region "$REGION")
DB_USER=$(echo "$SECRET_JSON" | jq -r .username)
DB_PASS=$(echo "$SECRET_JSON" | jq -r .password)

echo "==> Provisioning healthcorp-db-primary credential into org vault"

curl -fsSL -X POST "${DEMO_URL}api/admin/provision" \
  -H "Content-Type: application/json" \
  -d @- <<EOF
{
  "credential_id": "healthcorp-db-primary",
  "label": "HealthCorp Patient Database (Primary)",
  "db_host": "$RDS_ENDPOINT",
  "db_port": 5432,
  "db_name": "healthcorp",
  "db_user": "$DB_USER",
  "db_password": "$DB_PASS",
  "db_ssl_mode": "require",
  "access_policy": {
    "allowed_roles": ["billing", "physician", "admin"],
    "allowed_operations": ["query"],
    "require_purpose": true,
    "max_query_rate": 100
  }
}
EOF

echo
echo "==> Credential provisioned"
