---
description: How to handle ForceSendFields in direct resource adapters
globs: bundle/direct/dresources/*.go
paths:
  - "bundle/direct/dresources/*.go"
---

# How to handle ForceSendFields in direct resource adapters

Treat `ForceSendFields` as SDK marshalling metadata, not business state.

## Rules

- When copying data between SDK structs, preserve `ForceSendFields` via `utils.FilterFields[T](...)` for the target type.
- When converting between related request types, use `utils.FilterFields[T](fields, excluded...)` to drop fields that are unsupported, output-only, or intentionally ignored for that API.
- When building a small request manually for a read, delete, or targeted patch/update call, set `ForceSendFields` to `nil` unless a field must be forced explicitly.
- Use an explicit `ForceSendFields` list only for API-specific zero-value behavior that must always be serialized, such as `false` or `0`.
- Do not copy `ForceSendFields` blindly between different SDK structs; always filter it to the exact target type first.

## Quick heuristic

- `utils.FilterFields[T](fields)`: preserve zero-value intent while reshaping state or requests.
- `utils.FilterFields[T](fields, ...)`: preserve intent, but strip invalid or undesired fields for this operation.
- `nil`: this request is assembled directly and is not carrying forward prior force-send intent.
