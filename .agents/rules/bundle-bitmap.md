---
description: How bundle config fields map to bundle bitmap bits, and how to rename one
paths:
  - "bundle/bitmap/**"
  - "cmd/bundle/bitmap/**"
  - "python/databricks/bundles/_bitmap/**"
  - "bundle/config/**/*.go"
---

# Bundle bitmap

Every bundle config field has one bit in the bundle bitmap (`bundle_deploy_event.bundle_bitmap`), at its position in `bundle/bitmap/schema.deflate`. Bitmaps already sent are decoded by position, so the schema is append-only. After adding a config field, run `./task generate-bitmap-schema`. On a merge conflict in `schema.deflate`, take main's version and rerun the task. CI fails if main's schema is not a prefix of the branch's.

**RULE: When renaming a released config field, tag the new field `bitmap:"renamed_from=<old json name>"`.** Its path then replaces the old one in place and keeps its bit, so old and new CLIs count the field under one bit. Without the tag the new name gets a new bit and the old bit stops being set. Telemetry fields (`bundle.Telemetry`) do not support the tag; do not rename them once released.
