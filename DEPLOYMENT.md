# VettID Healthcare Demo — Deployment Guide

End-to-end deployment notes for the demo. Run from the repo root.

## Prerequisites

| Tool | Why | Install |
|------|-----|---------|
| AWS CLI v2 | All AWS operations | `dnf install -y awscli` |
| AWS credentials | Authenticated to the demo account | `aws configure` (or `AWS_PROFILE=`) |
| Node.js 20+ | CDK build | `dnf install -y nodejs npm` |
| Go 1.25+ | Demo service build | https://go.dev/dl/ |
| Docker | Demo service image build | `dnf install -y docker` + `systemctl start docker` |
| `gh` CLI | Optional — repo management | `dnf install -y gh` |
| `nsc` 2.12+ | NATS account provisioning (Phase A) | `curl -L https://raw.githubusercontent.com/nats-io/nsc/main/install.sh \| sh` then add `~/.nsc/bin` to PATH |
| `jq` | Used by deploy scripts | `dnf install -y jq` |
| `vettid-dev` checkout | Source for the org vault EIF | `git clone https://github.com/vettid/vettid-dev.git ../vettid-dev` |

Set the AWS region (default `us-east-1`):

```bash
export AWS_REGION=us-east-1
```

If `vettid-dev` is checked out somewhere other than `../vettid-dev`, set:

```bash
export VETTID_DEV_DIR=/path/to/vettid-dev
```

---

## Architecture overview

```
┌──────────────────────────────────────────────────────────────┐
│  demo.vettid.dev  (CloudFront → S3 + ALB)                   │
└──────────────────────────────────────────────────────────────┘
                              │
                ┌─────────────┴─────────────┐
                │  HealthCorp Demo Service  │  ECS Fargate
                │  (Go, three scenarios)    │
                └─────────┬─────────────────┘
                          │
        ┌─────────────────┼─────────────────────┐
        │                 │                     │
        ▼                 ▼                     ▼
   Direct DB        IAM Token Auth        Per-Operator NATS
   (Scenario A)     (Scenario B)          (Scenario C, E2E encrypted)
        │                 │                     │
        ▼                 ▼                     ▼
   ┌───────────────────────────┐    ┌────────────────────────┐
   │  RDS PostgreSQL           │    │  Demo NATS server      │  t4g.micro
   │  (synthetic patients)     │    │  (separate from prod)  │
   └───────────────────────────┘    └─────────┬──────────────┘
                  ▲                            │
                  │ ephemeral pgx connection   │
                  │                            ▼
   ┌──────────────┴──────────┐    ┌────────────────────────┐
   │  Parent process         │◄───┤  Demo Nitro Enclave    │  m5.xlarge
   │  (DB query bridge       │    │  org-vault-manager     │
   │   on localhost:5433)    │    │  (separate from prod)  │
   └─────────────────────────┘    └────────────────────────┘
                  │                            │
                  ▼                            ▼
            DynamoDB                      orgAudit table
            orgAudit                      (audit events)
```

The demo NATS server, RDS instance, and Nitro enclave instance all live in a
dedicated VPC, completely isolated from production VettID infrastructure.

---

## Deploy steps (one-time)

### 1. CDK deploy

Provisions VPC, RDS, DynamoDB, NATS instance, Nitro enclave instance, ECS,
S3, CloudFront, Secrets Manager secrets, and ECR.

```bash
cd cdk
npm install
npm run build
npx cdk deploy --require-approval never --outputs-file cdk-outputs.json
cd ..
```

Wait for completion (~10 min). On success, `cdk/cdk-outputs.json` will contain:
- `RDSEndpoint`, `RDSResourceId`
- `EnclaveInstanceId`, `NATSInstanceId`, `NATSInstancePrivateIP`
- `BuildStagingBucket`
- `VsockSecretArn`, `DemoServiceNATSCredsArn`
- `ServiceURL`, `DemoURL`, `FrontendBucket`
- `AuditTableName`

### 2. Provision NATS accounts

Generates operator → account → user JWTs via `nsc`, writes the NATS server
config with a memory resolver, and uploads credentials to:
- The NATS instance (server config) via SSM
- The demo enclave instance (org vault user creds) via SSM
- AWS Secrets Manager (demo service NATS creds)

```bash
./scripts/provision-nats.sh
```

The script is idempotent — re-running it skips existing operator/accounts/users.

Generated credentials are saved locally in `.nats-keys/` (gitignored).
**Treat `.nats-keys/` as secret material** — these contain Ed25519 nkey seeds.

### 3. Build and run the org vault EIF

Tarballs the enclave source, uploads to the build staging S3 bucket, and
runs `deploy-org-enclave.sh` on the Nitro instance via SSM. The instance
fetches the vsock secret from Secrets Manager, builds the Docker image,
converts it to an EIF with `nitro-cli build-enclave`, and starts the enclave.

```bash
./scripts/deploy.sh
```

This step also builds the demo service Docker image, pushes it to ECR, and
forces an ECS deployment. Takes ~15 min total.

Verify the enclave is running:

```bash
ENCLAVE_ID=$(jq -r .VettIDHealthcareDemo.EnclaveInstanceId cdk/cdk-outputs.json)
aws ssm send-command \
  --instance-ids $ENCLAVE_ID \
  --document-name AWS-RunShellScript \
  --parameters 'commands=["nitro-cli describe-enclaves"]' \
  --query 'Command.CommandId' --output text
```

### 4. Seed the patient database

Connects to RDS via the master credentials in Secrets Manager and runs
`seed/patients.sql`. Creates `patients` table, `healthcorp_admin` user
(password from .env.demo), and `healthcorp_iam` user (RDS IAM auth).

> **Note:** This script assumes the host running it has network access to
> the private RDS endpoint. If you're running from outside the demo VPC,
> SSH/SSM into the demo enclave instance and run from there, or set up an
> ALB Studio session.

```bash
./scripts/seed-db.sh
```

20 synthetic patient records will be inserted, including `MRN-12345`
(Patricia Morrison) used in the demo defaults.

### 5. Provision the database credential into the org vault

Calls the demo service's `/api/admin/provision` endpoint, which forwards a
`credential.store` message to the org vault. The DB credential is stored
encrypted in vault storage and never leaves the enclave again.

```bash
./scripts/provision-credential.sh
```

After this, the org vault has `healthcorp-db-primary` available for proxy
queries by authorized operators.

### 6. Invite the demo operators

Each command creates a real X25519 connection to the org vault. The demo
service generates the operator's keypair, performs ECDH with the vault's
public key, derives the connection key via HKDF, and stores it in memory.

```bash
./scripts/invite-operator.sh alice billing
./scripts/invite-operator.sh bob physician
./scripts/invite-operator.sh carol admin
./scripts/invite-operator.sh mallory contractor
```

### 7. Open the demo

```bash
jq -r .VettIDHealthcareDemo.DemoURL cdk/cdk-outputs.json
```

Open the URL in a browser. You should see the three scenarios, breach
simulator, live audit log, and Patient View panels.

---

## Verification checklist

After all 7 steps:

- [ ] **Demo loads** at the CloudFront URL
- [ ] **Scenario A lookup** for MRN-12345 returns Patricia Morrison's record
  (and shows `.env` credentials in the metadata panel — deliberately exposed)
- [ ] **Scenario B lookup** returns the same record, metadata shows IAM token
  + role-level attribution (`role:healthcorp_iam`)
- [ ] **Scenario C lookup** with operator alice + purpose `billing_inquiry`
  returns the same record, metadata shows per-operator attribution
- [ ] **Live audit log** populates with the Scenario C event within 2 seconds
- [ ] **Patient View** for MRN-12345 shows the lookup events filtered by
  resource_id
- [ ] **DynamoDB orgAudit** contains the event:
  ```bash
  aws dynamodb query --table-name orgAudit \
    --key-condition-expression "org_vault_id = :v" \
    --expression-attribute-values '{":v":{"S":"healthcorp-demo"}}'
  ```
- [ ] **NATS payload is encrypted** — subscribe to the org vault subject
  and verify the bytes are ciphertext, not plaintext JSON:
  ```bash
  nats --creds .nats-keys/demo-service.creds \
    --server nats://NATS_PRIVATE_IP:4222 \
    sub "OrgSpace.healthcorp-demo.>" --raw
  ```
- [ ] **Revoke a connection** — disconnect mallory in the admin panel and
  verify her subsequent queries fail

---

## Common operations

### Update the demo service after a code change

```bash
# Build, push, and force ECS redeploy
cd service
docker build -t healthcorp-demo-service:latest .
SERVICE_REPO_URI=$(jq -r .VettIDHealthcareDemo.ServiceRepoUri ../cdk/cdk-outputs.json)
ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)
aws ecr get-login-password --region $AWS_REGION | \
  docker login --username AWS --password-stdin "${ACCOUNT_ID}.dkr.ecr.${AWS_REGION}.amazonaws.com"
docker tag healthcorp-demo-service:latest "$SERVICE_REPO_URI:latest"
docker push "$SERVICE_REPO_URI:latest"

CLUSTER=$(aws ecs list-clusters --query 'clusterArns[?contains(@, `Demo`)] | [0]' --output text)
SERVICE=$(aws ecs list-services --cluster "$CLUSTER" --query 'serviceArns[0]' --output text)
aws ecs update-service --cluster "$CLUSTER" --service "$SERVICE" --force-new-deployment
```

### Update the frontend

```bash
FRONTEND_BUCKET=$(jq -r .VettIDHealthcareDemo.FrontendBucket cdk/cdk-outputs.json)
aws s3 sync frontend/ "s3://$FRONTEND_BUCKET/" --delete
DIST_ID=$(aws cloudfront list-distributions \
  --query "DistributionList.Items[?contains(Comment, 'Demo')].Id | [0]" --output text)
aws cloudfront create-invalidation --distribution-id "$DIST_ID" --paths "/*"
```

### Rebuild the org vault EIF after enclave code changes

Re-run only the EIF deploy step (skips CDK):

```bash
ENCLAVE_ID=$(jq -r .VettIDHealthcareDemo.EnclaveInstanceId cdk/cdk-outputs.json)
STAGING=$(jq -r .VettIDHealthcareDemo.BuildStagingBucket cdk/cdk-outputs.json)
$VETTID_DEV_DIR/enclave/scripts/deploy-org-enclave.sh \
  --instance-id "$ENCLAVE_ID" \
  --staging-bucket "$STAGING"
```

### Tail org vault enclave logs

```bash
ENCLAVE_ID=$(jq -r .VettIDHealthcareDemo.EnclaveInstanceId cdk/cdk-outputs.json)
aws ssm start-session --target "$ENCLAVE_ID"
# Then on the instance:
sudo nitro-cli describe-enclaves
sudo nitro-cli console --enclave-id $(sudo nitro-cli describe-enclaves | jq -r '.[0].EnclaveID')
```

(Console only works if the enclave was started with `--debug-mode`. The
default deploy script uses production mode for accurate PCR values.)

### Tail demo service logs

```bash
aws logs tail /ecs/healthcorp-demo --follow --region $AWS_REGION
```

### Run tests locally

```bash
# Demo service
cd service && go test -v ./...

# Org vault (in vettid-dev checkout)
cd $VETTID_DEV_DIR/enclave/org-vault-manager && go test -v ./...
```

---

## Troubleshooting

### `nsc: command not found`
Add `~/.nsc/bin` (or wherever the installer put it) to your PATH:
```bash
echo 'export PATH="$HOME/.nsc/bin:$PATH"' >> ~/.bashrc
source ~/.bashrc
```

### `provision-nats.sh` fails with "operator already exists"
The script is idempotent — this should be skipped automatically. If it
fails harder, blow away `.nats-keys/` and re-run (this regenerates ALL
credentials, so you'll need to re-provision the org vault and re-invite
operators after).

### Demo service can't reach NATS
Check the security group: NATS instance SG must allow port 4222 from the
ECS task SG. The CDK does this automatically, but if you've manually
modified things:
```bash
NATS_SG=$(aws ec2 describe-security-groups --filters "Name=group-name,Values=*DemoNATS*" --query 'SecurityGroups[0].GroupId' --output text)
aws ec2 describe-security-groups --group-ids $NATS_SG --query 'SecurityGroups[0].IpPermissions'
```

### Org vault enclave fails to start
Check the parent process logs on the enclave instance — it logs vsock
handshake failures and EIF launch errors:
```bash
aws ssm send-command --instance-ids $ENCLAVE_ID \
  --document-name AWS-RunShellScript \
  --parameters 'commands=["journalctl -u nitro-enclaves-allocator -n 50"]'
```

Common causes:
- vsock secret mismatch (re-run `deploy-org-enclave.sh` to refresh)
- Allocator memory too low (check `/etc/nitro_enclaves/allocator.yaml`)
- Another enclave already running (the deploy script terminates existing
  enclaves before starting the new one)

### Scenario C lookup returns "operator not connected"
The demo service holds operator connections in memory. If the ECS task
restarts, all operators must be re-invited:
```bash
for op in alice bob carol mallory; do
  ./scripts/invite-operator.sh $op $(jq -r ".[] | select(.email==\"$op@healthcorp.dev\") | .role" /dev/null)
done
```

(For production this would be persisted; the demo simplification is in-memory.)

### Audit events appear in NATS but not DynamoDB
Check that the parent process has the orgAudit table name in its config:
```bash
aws ssm send-command --instance-ids $ENCLAVE_ID \
  --document-name AWS-RunShellScript \
  --parameters 'commands=["cat /etc/vettid/parent-config.yaml"]'
```

Should contain `org_audit_table: orgAudit`. If missing, the user-data
ran but didn't write the file — re-run the deploy CDK + reboot the
instance.

---

## Teardown

```bash
cd cdk
npx cdk destroy --force
```

This deletes:
- VPC, RDS instance, ECS service, NATS instance, enclave instance
- DynamoDB orgAudit table (PITR backups retained per AWS policy)
- S3 buckets (frontend, build staging — emptied automatically)
- Secrets Manager secrets (vsock + NATS creds)

It does **not** delete:
- The ECR repository's pushed images (deleted with the stack via `emptyOnDelete`)
- Local `.nats-keys/` directory — delete manually if you want a fresh start
- CloudWatch log groups (manually delete `/ecs/healthcorp-demo`)
- KMS keys (left in pending deletion for 7 days)

---

## Quick reference: deploy from scratch

```bash
export AWS_REGION=us-east-1
export VETTID_DEV_DIR=../vettid-dev

cd cdk && npm install && npm run build && npx cdk deploy --require-approval never --outputs-file cdk-outputs.json && cd ..
./scripts/provision-nats.sh
./scripts/deploy.sh                   # builds + deploys EIF, demo service, frontend
./scripts/seed-db.sh
./scripts/provision-credential.sh
./scripts/invite-operator.sh alice billing
./scripts/invite-operator.sh bob physician
./scripts/invite-operator.sh carol admin
./scripts/invite-operator.sh mallory contractor

jq -r .VettIDHealthcareDemo.DemoURL cdk/cdk-outputs.json
```

Open the URL and click "Look Up All Three" with operator alice, MRN-12345,
purpose `billing_inquiry`. Watch the live audit log populate.

---

## File reference

| Path | Purpose |
|------|---------|
| `cdk/lib/demo-stack.ts` | All AWS infrastructure |
| `cdk/cdk-outputs.json` | Generated after first deploy — used by all scripts |
| `service/main.go` | HTTP API entry point |
| `service/scenario_*.go` | Three lookup implementations |
| `service/connections.go` | Per-operator NATS connection manager |
| `service/connection_crypto.go` | E2EE helpers (HKDF + XChaCha20-Poly1305) |
| `frontend/index.html` | Demo UI layout |
| `frontend/js/audit.js` | Live audit polling + Patient View |
| `seed/patients.sql` | 20 synthetic patient records |
| `scripts/deploy.sh` | Top-level deployment orchestration |
| `scripts/provision-nats.sh` | NATS operator/account/user JWT provisioning |
| `.nats-keys/` | Generated NATS credentials (gitignored, secret) |
| `../vettid-dev/enclave/org-vault-manager/` | Org vault source (built into the EIF) |
| `../vettid-dev/enclave/scripts/deploy-org-enclave.sh` | EIF build via SSM |

---

## Security notes

- **vsock secret** is 64 hex chars (32 bytes), generated by CDK at deploy
  time, stored in Secrets Manager (`vettid/demo-org-vsock-secret`), and
  baked into the EIF during build. Removed from the build context after
  the Docker build.
- **NATS credentials** use signed JWTs (operator → account → user) via
  `nsc`. Stored locally in `.nats-keys/` (gitignored) and distributed to
  the enclave instance + Secrets Manager. Treat the seeds as secret.
- **DB credentials** for the patient database live ONLY in the org vault's
  encrypted storage (after `provision-credential.sh`). They never appear
  in NATS messages, environment variables, or DynamoDB.
- **Operator connection keys** are derived per-operator from X25519 ECDH +
  HKDF. The demo service holds them in memory only; restart loses them.
  Re-invite operators after any service restart.
- **NATS message bodies** are XChaCha20-Poly1305 encrypted at the
  application layer. Even with full NATS server access, an attacker can't
  read query payloads or responses.
- **Audit attribution** is cryptographic — every credential proxy operation
  is tied to a specific operator's connection_id, which the org vault has
  bound to the operator's email/role at invitation time.
