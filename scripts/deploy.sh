#!/bin/bash
# Full demo deployment: CDK + service image + frontend
# Usage: ./scripts/deploy.sh

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

REGION="${AWS_REGION:-us-east-1}"
STACK_NAME="VettIDHealthcareDemo"

echo "==> 1/5: Deploying CDK stack ($STACK_NAME)"
cd cdk
npm install --silent
npm run build
npx cdk deploy --require-approval never --outputs-file cdk-outputs.json
cd ..

# Extract outputs
RDS_ENDPOINT=$(jq -r ".$STACK_NAME.RDSEndpoint" cdk/cdk-outputs.json)
SERVICE_REPO_URI=$(jq -r ".$STACK_NAME.ServiceRepoUri" cdk/cdk-outputs.json)
FRONTEND_BUCKET=$(jq -r ".$STACK_NAME.FrontendBucket" cdk/cdk-outputs.json)
DEMO_URL=$(jq -r ".$STACK_NAME.DemoURL" cdk/cdk-outputs.json)

echo "    RDS endpoint: $RDS_ENDPOINT"
echo "    Demo URL:     $DEMO_URL"

echo "==> 2/5: Building and pushing demo service image"
ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)
aws ecr get-login-password --region "$REGION" | docker login --username AWS --password-stdin "${ACCOUNT_ID}.dkr.ecr.${REGION}.amazonaws.com"

cd service
docker build -t healthcorp-demo-service:latest .
docker tag healthcorp-demo-service:latest "$SERVICE_REPO_URI:latest"
docker push "$SERVICE_REPO_URI:latest"
cd ..

echo "==> 3/5: Forcing ECS service redeployment"
aws ecs update-service \
  --cluster "$(aws ecs list-clusters --query 'clusterArns[?contains(@, `Demo`)] | [0]' --output text)" \
  --service "$(aws ecs list-services --cluster "$(aws ecs list-clusters --query 'clusterArns[?contains(@, `Demo`)] | [0]' --output text)" --query 'serviceArns[0]' --output text)" \
  --force-new-deployment \
  --region "$REGION" >/dev/null

echo "==> 3.5/5: Building and deploying org vault EIF on enclave instance"
ENCLAVE_INSTANCE_ID=$(jq -r ".$STACK_NAME.EnclaveInstanceId" cdk/cdk-outputs.json)
STAGING_BUCKET=$(jq -r ".$STACK_NAME.BuildStagingBucket" cdk/cdk-outputs.json)
VETTID_DEV_DIR="${VETTID_DEV_DIR:-../vettid-dev}"

if [ ! -d "$VETTID_DEV_DIR/enclave/scripts" ]; then
    echo "ERROR: vettid-dev not found at $VETTID_DEV_DIR"
    echo "Set VETTID_DEV_DIR to the path of vettid-dev checkout"
    exit 1
fi

"$VETTID_DEV_DIR/enclave/scripts/deploy-org-enclave.sh" \
    --instance-id "$ENCLAVE_INSTANCE_ID" \
    --staging-bucket "$STAGING_BUCKET"

echo "==> 4/5: Uploading frontend to S3"
aws s3 sync frontend/ "s3://$FRONTEND_BUCKET/" \
  --delete \
  --cache-control "no-cache, must-revalidate" \
  --include "*.html" \
  --include "*.js" \
  --include "*.css"

echo "==> 5/5: Invalidating CloudFront cache"
DIST_ID=$(aws cloudfront list-distributions --query "DistributionList.Items[?contains(Comment, 'Demo') || contains(Aliases.Items[0], 'demo')].Id | [0]" --output text)
if [ -n "$DIST_ID" ] && [ "$DIST_ID" != "None" ]; then
  aws cloudfront create-invalidation --distribution-id "$DIST_ID" --paths "/*" >/dev/null
fi

echo
echo "==> Deployment complete"
echo "    Demo URL: $DEMO_URL"
echo
echo "Next steps:"
echo "  1. Seed the database:        ./scripts/seed-db.sh"
echo "  2. Register the org vault:   ./scripts/register-org-vault.sh"
echo "  3. Provision DB credential:  ./scripts/provision-credential.sh"
echo "  4. Invite operators:         ./scripts/invite-operator.sh alice billing"
