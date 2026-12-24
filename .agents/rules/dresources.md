---
description: Rules for implementing resources in bundle/direct/dresources
paths:
  - "bundle/direct/dresources/**/*.go"
---

**RULE: Before implementing or modifying a resource, read `bundle/direct/dresources/README.md`.** It covers constraints, field classification, update mask rules, partial progress (report each step with `dresources.Progress`; once the framework recorded a new resource, an update the next plan schedules for it must be idempotent and continue from any state a create or its wait leaves), async patterns, testing requirements, and state compatibility.
