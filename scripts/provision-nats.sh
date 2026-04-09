#!/bin/bash
# Provision the demo NATS server with operator/account/user credentials.
#
# Generates:
#   - One operator (DemoOperator)
#   - Two accounts: OrgVault, DemoService
#   - Two users: org-vault-user, demo-service-user
#   - Cross-account import/export so DemoService can talk to OrgVault namespace
#
# Outputs:
#   - .nats-keys/org-vault.creds   → uploaded to demo enclave instance
#   - .nats-keys/demo-service.creds → stored in Secrets Manager for ECS
#   - NATS server config with memory resolver → uploaded to NATS instance
#
# Requires: nsc (https://github.com/nats-io/nsc), aws cli, jq

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

REGION="${AWS_REGION:-us-east-1}"
STACK_NAME="VettIDHealthcareDemo"
ORG_VAULT_ID="${ORG_VAULT_ID:-healthcorp-demo}"

if [ ! -f cdk/cdk-outputs.json ]; then
  echo "Error: cdk/cdk-outputs.json not found. Run ./scripts/deploy.sh first."
  exit 1
fi

NATS_INSTANCE_ID=$(jq -r ".$STACK_NAME.NATSInstanceId" cdk/cdk-outputs.json)
NATS_PRIVATE_IP=$(jq -r ".$STACK_NAME.NATSInstancePrivateIP" cdk/cdk-outputs.json)
DEMO_SERVICE_CREDS_ARN=$(jq -r ".$STACK_NAME.DemoServiceNATSCredsArn" cdk/cdk-outputs.json)

if [ -z "$NATS_INSTANCE_ID" ] || [ "$NATS_INSTANCE_ID" = "null" ]; then
  echo "Error: NATSInstanceId not found in CDK outputs"
  exit 1
fi

# Use isolated nsc data dir so we don't pollute the user's nsc store
KEY_DIR="$REPO_ROOT/.nats-keys"
mkdir -p "$KEY_DIR"
chmod 700 "$KEY_DIR"

NSC_DATA="$KEY_DIR/nsc-store"
NSC_KEYSTORE="$KEY_DIR/nsc-keys"
mkdir -p "$NSC_DATA" "$NSC_KEYSTORE"

# Direct nsc to use our isolated dirs (env vars)
export NSC_HOME="$KEY_DIR/.nsc-home"
mkdir -p "$NSC_HOME"
export NKEYS_PATH="$NSC_KEYSTORE"

NSC="nsc --data-dir $NSC_DATA"

if ! command -v nsc >/dev/null 2>&1; then
  echo "Error: nsc CLI not installed."
  echo "Install: curl -L https://raw.githubusercontent.com/nats-io/nsc/main/install.sh | sh"
  exit 1
fi

# Detect existing operator (idempotent re-runs)
if ! $NSC list operators 2>/dev/null | grep -q DemoOperator; then
  echo "==> 1/7: Creating operator DemoOperator"
  $NSC add operator --name DemoOperator --sys --generate-signing-key
  $NSC edit operator --service-url "nats://${NATS_PRIVATE_IP}:4222"
else
  echo "==> 1/7: Operator DemoOperator already exists, skipping"
fi

# Select the operator for subsequent commands
$NSC env --operator DemoOperator >/dev/null

# Create accounts
for ACCOUNT in OrgVault DemoService; do
  if ! $NSC list accounts 2>/dev/null | grep -q "$ACCOUNT"; then
    echo "==> 2/7: Creating account $ACCOUNT"
    $NSC add account --name "$ACCOUNT"
  else
    echo "==> 2/7: Account $ACCOUNT already exists, skipping"
  fi
done

# OrgVault user — full publish/subscribe on its own namespace
echo "==> 3/7: Creating users"
$NSC env --account OrgVault >/dev/null
if ! $NSC list users 2>/dev/null | grep -q org-vault-user; then
  $NSC add user --account OrgVault --name org-vault-user \
    --allow-pub "OrgSpace.${ORG_VAULT_ID}.>" \
    --allow-pub "OrgAudit.${ORG_VAULT_ID}.event" \
    --allow-pub "_INBOX.>" \
    --allow-sub "OrgSpace.${ORG_VAULT_ID}.>" \
    --allow-sub "_INBOX.>"
fi

$NSC env --account DemoService >/dev/null
if ! $NSC list users 2>/dev/null | grep -q demo-service-user; then
  $NSC add user --account DemoService --name demo-service-user \
    --allow-pub "OrgSpace.${ORG_VAULT_ID}.>" \
    --allow-pub "_INBOX.>" \
    --allow-sub "OrgAudit.${ORG_VAULT_ID}.event" \
    --allow-sub "_INBOX.>"
fi

# Cross-account import/export so DemoService can talk to OrgVault namespace
echo "==> 4/7: Configuring cross-account exports/imports"
$NSC env --account OrgVault >/dev/null
$NSC add export --account OrgVault --subject "OrgSpace.${ORG_VAULT_ID}.>" --service 2>/dev/null || true
$NSC add export --account OrgVault --subject "OrgAudit.${ORG_VAULT_ID}.event" 2>/dev/null || true

ORG_VAULT_PUBKEY=$($NSC describe account --name OrgVault --field sub 2>/dev/null | tr -d '"')

$NSC env --account DemoService >/dev/null
$NSC add import --account DemoService --src-account "$ORG_VAULT_PUBKEY" \
  --remote-subject "OrgSpace.${ORG_VAULT_ID}.>" --service 2>/dev/null || true
$NSC add import --account DemoService --src-account "$ORG_VAULT_PUBKEY" \
  --remote-subject "OrgAudit.${ORG_VAULT_ID}.event" 2>/dev/null || true

# Generate NATS server config with memory resolver
echo "==> 5/7: Generating NATS server config"
$NSC generate config --mem-resolver --config-file "$KEY_DIR/nats-resolver.conf"

cat > "$KEY_DIR/nats-server.conf" <<EOF
host: 0.0.0.0
port: 4222
log_file: /var/log/nats/nats.log
$(cat "$KEY_DIR/nats-resolver.conf")
EOF

# Export creds files
echo "==> 6/7: Exporting user credentials"
$NSC generate creds --account OrgVault --name org-vault-user > "$KEY_DIR/org-vault.creds"
$NSC generate creds --account DemoService --name demo-service-user > "$KEY_DIR/demo-service.creds"
chmod 600 "$KEY_DIR"/*.creds

# Upload demo service creds to Secrets Manager
echo "==> 7/7: Uploading credentials to AWS"
aws secretsmanager put-secret-value \
  --secret-id "$DEMO_SERVICE_CREDS_ARN" \
  --secret-string "$(cat "$KEY_DIR/demo-service.creds")" \
  --region "$REGION" >/dev/null

# Upload NATS server config to the NATS instance via SSM
NATS_CONFIG_B64=$(base64 -w0 < "$KEY_DIR/nats-server.conf")

aws ssm send-command \
  --instance-ids "$NATS_INSTANCE_ID" \
  --document-name AWS-RunShellScript \
  --comment "Install NATS server config and restart" \
  --parameters "commands=[
    \"echo '$NATS_CONFIG_B64' | base64 -d > /etc/nats/nats-server.conf\",
    \"chown nats:nats /etc/nats/nats-server.conf\",
    \"chmod 600 /etc/nats/nats-server.conf\",
    \"systemctl restart nats-server\",
    \"sleep 2\",
    \"systemctl status nats-server --no-pager\"
  ]" \
  --region "$REGION" >/dev/null

# Upload org vault creds to the demo enclave instance via SSM
ENCLAVE_INSTANCE_ID=$(jq -r ".$STACK_NAME.EnclaveInstanceId" cdk/cdk-outputs.json)
ORG_VAULT_CREDS_B64=$(base64 -w0 < "$KEY_DIR/org-vault.creds")

aws ssm send-command \
  --instance-ids "$ENCLAVE_INSTANCE_ID" \
  --document-name AWS-RunShellScript \
  --comment "Install org vault NATS credentials" \
  --parameters "commands=[
    \"mkdir -p /etc/vettid\",
    \"echo '$ORG_VAULT_CREDS_B64' | base64 -d > /etc/vettid/org-vault.creds\",
    \"chmod 600 /etc/vettid/org-vault.creds\"
  ]" \
  --region "$REGION" >/dev/null

echo
echo "==> NATS provisioning complete"
echo "    NATS endpoint:        nats://${NATS_PRIVATE_IP}:4222"
echo "    Org vault creds:      $KEY_DIR/org-vault.creds (uploaded to enclave)"
echo "    Demo service creds:   $KEY_DIR/demo-service.creds (uploaded to Secrets Manager)"
echo
echo "Next steps:"
echo "  ./scripts/deploy.sh                  # Build and run the org vault EIF"
echo "  ./scripts/seed-db.sh                 # Seed RDS with patient data"
echo "  ./scripts/provision-credential.sh    # Store DB credential in org vault"
echo "  ./scripts/invite-operator.sh alice billing"
