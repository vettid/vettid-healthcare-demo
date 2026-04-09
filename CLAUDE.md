# CLAUDE.md

## Project Overview

VettID Healthcare Demo — a side-by-side comparison of three approaches to patient record lookup (MRN lookup by a support agent):

- **Scenario A**: .env static credentials (traditional bad practice)
- **Scenario B**: AWS IAM Role with RDS IAM token auth (15-min tokens, current best practice)
- **Scenario C**: VettID Org Vault (JIT credential, per-operator attribution, zero standing privileges, HIPAA-compliant audit)

The demo runs at `demo.vettid.dev/healthcare/` and exercises the real VettID org vault infrastructure (deployed on a separate Nitro Enclave instance).

## Repository Structure

```
service/          # Go demo service ("HealthCorp" backend)
frontend/         # Vanilla HTML/CSS/JS demo UI
seed/             # Synthetic patient data (SQL)
cdk/              # Demo-specific CDK infrastructure (RDS, ECS, CloudFront, enclave)
scripts/          # Deployment and provisioning scripts
```

## Build Commands

```bash
# Demo service
cd service && go build -o ../bin/healthcorp-service .

# Run locally
cd service && go run . --dev-mode

# Run tests
cd service && go test -v ./...
```

## Key Architecture

- Demo service manages per-operator NATS connections to the org vault
- Each operator (alice@healthcorp.dev, bob@healthcorp.dev, etc.) has their own X25519 connection
- Scenario C queries go: demo service → NATS → org vault enclave → DB bridge → PostgreSQL
- Credentials never leave the enclave in plaintext
- Audit events stream via NATS for the live audit log panel

## Domain

- Demo UI + API: `demo.vettid.dev/healthcare/`
- Operator emails: `@healthcorp.dev`

## Important: Always Use Scripts

Check `scripts/` before running individual AWS/infrastructure commands.
