---
description: Rules for implementing resources in bundle/direct/dresources
globs: bundle/direct/dresources/**/*.go
paths:
  - "bundle/direct/dresources/**/*.go"
---

**RULE: Before implementing or modifying a resource, read `bundle/direct/dresources/README.md`.** It covers constraints, field classification, update mask rules, async patterns, testing requirements, and state compatibility.

**RULE: When adding a new resource type, follow `.agents/skills/author-new-resource/SKILL.md` and run its API readiness gate before writing code.** Raise API shape and annotation gaps upstream. The gate permits small, commented YAML bridges for missing annotations while the upstream change is pending; it does not permit composite list keys or engine changes to compensate for an API shape. Use `OverrideChangeDesc` only for a documented exception the resource contract allows, such as etag comparison.
