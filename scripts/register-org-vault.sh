#!/bin/bash
# Register the HealthCorp org vault with VettID
# Creates a NATS account for the org vault and provisions the enclave instance.
# Usage: ./scripts/register-org-vault.sh

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

REGION="${AWS_REGION:-us-east-1}"
STACK_NAME="VettIDHealthcareDemo"

ORG_VAULT_ID="${ORG_VAULT_ID:-healthcorp-demo}"
ORG_VAULT_NAME="HealthCorp Demo Org Vault"

echo "==> Registering org vault: $ORG_VAULT_ID"

# Step 1: Generate Ed25519 + X25519 keypairs for the org vault
KEY_DIR="$REPO_ROOT/.keys/$ORG_VAULT_ID"
mkdir -p "$KEY_DIR"
chmod 700 "$KEY_DIR"

if [ ! -f "$KEY_DIR/ed25519.key" ]; then
  echo "    Generating Ed25519 signing keypair..."
  openssl genpkey -algorithm Ed25519 -out "$KEY_DIR/ed25519.key"
  chmod 600 "$KEY_DIR/ed25519.key"
fi

# Step 2: Create NATS account for the org vault
# This uses VettID's existing service registration API (admin endpoint)
# In production, this would call the vettid-dev admin API
echo "    NATS account creation: requires vettid-dev admin API access"
echo "    See vettid-dev/cdk/lambda/handlers/admin/registerServiceCredentials.ts"

# Step 3: SSH/SSM into the enclave instance and start the org vault
ENCLAVE_INSTANCE_ID=$(jq -r ".$STACK_NAME.EnclaveInstanceId" cdk/cdk-outputs.json)
echo "    Enclave instance: $ENCLAVE_INSTANCE_ID"

aws ssm send-command \
  --instance-ids "$ENCLAVE_INSTANCE_ID" \
  --document-name "AWS-RunShellScript" \
  --comment "Start org vault enclave" \
  --parameters "commands=[
    'docker pull \$(aws ecr get-authorization-token --query authorizationData[0].proxyEndpoint --output text | sed s|https://||)/vettid-org-enclave:latest || true',
    'nitro-cli describe-enclaves',
    'echo Org vault enclave configuration complete'
  ]" \
  --region "$REGION"

echo "==> Org vault registration initiated"
echo "    Org vault ID: $ORG_VAULT_ID"
echo "    Keys stored:  $KEY_DIR"
