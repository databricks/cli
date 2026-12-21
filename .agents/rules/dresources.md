---
description: Rules for implementing resources in bundle/direct/dresources
paths:
  - "bundle/direct/dresources/**/*.go"
---

**RULE: Before implementing or modifying a resource, read `bundle/direct/dresources/README.md`.** It covers constraints, field classification, update mask rules, partial failures (DoCreate need not be idempotent, DoUpdate must be, and must continue from any state a create leaves), async patterns, testing requirements, and state compatibility.
