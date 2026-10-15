# Deployment guardrail acceptance tests

This directory is for acceptance tests that validate deploy-time guardrails for high-impact changes.

Use tests here to verify user-facing safety behavior, including:
- Confirmation prompts for destructive operations on non-ephemeral resources.
- Confirmation prompts when delete-and-recreate behavior can cause downtime or expensive rebuilds.
- Stable messaging that explains risk and required user action before continuing.

Typical implementation path:
- Guardrail behavior is implemented in deployment flow code (for example `bundle/phases/deploy.go`).
- Tests in this directory assert the expected CLI behavior for guarded operations.

When adding a new direct-only resource with high-impact deletion/recreate semantics, add or update a test here to ensure guardrails remain enforced.
