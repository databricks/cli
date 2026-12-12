---
description: Rules for implementing resources in bundle/direct/dresources
paths:
  - "bundle/direct/dresources/**/*.go"
  - "bundle/direct/dresources/configs/*.yml"
  - "bundle/direct/dresources/apitypes.yml"
---

**RULE: Before implementing or modifying a resource, read `bundle/direct/dresources/README.md`.** It covers constraints, field classification, update mask rules, async patterns, testing requirements, and state compatibility.

**RULE: Raise API shape and annotation gaps upstream for new resource types.** Small, commented YAML bridges may cover missing annotations while the upstream change is pending. Do not add composite list keys or engine changes to compensate for an API shape. Use `OverrideChangeDesc` as a last resort when YAML cannot express the needed logic; its comment must explain why and name any replaced rule. Follow the README's `OverrideChangeDesc` contract and preserve its maintenance exceptions.
