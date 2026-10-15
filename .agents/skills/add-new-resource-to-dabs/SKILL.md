---
name: Add or review a direct-engine resource
description: Guidance for adding a new resource to the direct-engine or reviewing an existing one
---

# Add or Review a Direct-Engine Resource

This skill guides you through adding a new resource to the direct-engine (`bundle/direct/dresources/`) or reviewing an existing one.

## Before you start

- Canonical implementation guidance lives in `bundle/direct/dresources/README.md` (contributor-facing behavior and policy).
- This skill provides execution checklists and cross-references to authoritative docs — do not duplicate information from READMEs here.

## Overview

Adding a direct-engine resource involves:

1. **Probing the live API** — understanding what the backend actually does (before coding)
2. **Implementing the adapter** — `DoCreate`, `DoRead`, `DoDelete`, `DoUpdate`, state mapping, grants/permissions
3. **Configuring resource policy** — `resources.yml` / `resources.generated.yml` (recreate/ignore/update rules)
4. **Testing** — testserver stubs, acceptance tests, drift detection
5. **Guardrails** — user-facing prompts for destructive operations

## Modes

### Mode 1: Adding a new resource

Follow these steps in order:

1. **Probe the live API** — see `docs/exploration.md` (links below)
2. **Implement the adapter** in `bundle/direct/dresources/<resource>.go` per `bundle/direct/dresources/README.md`
3. **Configure policy** in `bundle/config/resources/<resource>.go` and `resources.yml`
4. **Add testserver stubs** in `libs/testserver/handlers.go`
5. **Write acceptance tests** under `acceptance/bundle/resources/<resource>/`
6. **Wire guardrails** (delete confirmation, recreate confirmation) in `bundle/phases/`

### Mode 2: Reviewing an existing resource

When reviewing a PR that adds or modifies a direct-engine resource:

- Check that the adapter follows patterns in `bundle/direct/dresources/README.md`
- Verify `ForceSendFields` uses the `utils.FilterFields[T](...)` pattern (see `.agents/rules/direct-resource-force-send-fields.md`)
- Confirm `resources.yml` entries have clear `reason:` comments for `recreate_on_changes` / `ignore_remote_changes`
- Verify testserver stubs match real API behavior (call the live API with `--profile tmp --debug` if unsure)
- Check that acceptance tests cover happy path, async lifecycle, drift detection, and error cases
- Ensure guardrails surface high-impact changes to the user (see `acceptance/bundle/deployment/README.md`)

## Exploration & Probing Docs

Before implementing, probe the live API to surface assumptions your code will bake in:

📖 **Read next:** `docs/exploration.md`

This guide covers:
- Verifying missing-resource error mapping
- Async lifecycle detection (and which wait pattern to use)
- API field echo-back behavior (for state construction)
- Grants / permissions securable type mapping
- Documentation vs SDK vs CLI naming consistency

## Key Policy Docs

All linked from canonical sources:

- `bundle/direct/dresources/README.md` — adapter implementation contract, field classification, update strategies, async patterns, testing requirements
- `bundle/direct/dresources/resources.yml` — resource policy (recreate, ignore, backend defaults)
- `acceptance/bundle/deployment/README.md` — guardrail expectations (delete/recreate confirmation)
- `acceptance/bundle/invariant/README.md` — high-level acceptance test structure
- `.agents/rules/direct-resource-force-send-fields.md` — ForceSendFields pattern in adapters
