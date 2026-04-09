#!/bin/bash
# Invite an operator to the org vault
# Usage: ./scripts/invite-operator.sh <name> <role>
# Example: ./scripts/invite-operator.sh alice billing

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

NAME="${1:-}"
ROLE="${2:-}"

if [ -z "$NAME" ] || [ -z "$ROLE" ]; then
  echo "Usage: $0 <name> <role>"
  echo "  name:  alice, bob, carol, mallory"
  echo "  role:  billing, physician, admin, contractor"
  exit 1
fi

EMAIL="${NAME}@healthcorp.dev"
STACK_NAME="VettIDHealthcareDemo"

if [ ! -f cdk/cdk-outputs.json ]; then
  echo "Error: cdk/cdk-outputs.json not found. Run ./scripts/deploy.sh first."
  exit 1
fi

DEMO_URL=$(jq -r ".$STACK_NAME.DemoURL" cdk/cdk-outputs.json)

echo "==> Inviting operator: $EMAIL ($ROLE)"

curl -fsSL -X POST "${DEMO_URL}api/admin/invite" \
  -H "Content-Type: application/json" \
  -d "{\"operator_email\": \"$EMAIL\", \"operator_role\": \"$ROLE\"}"

echo
echo "==> Operator invitation complete"
