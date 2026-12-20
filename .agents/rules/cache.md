---
description: libs/cache is shared across concurrent CLI processes and releases; changes must stay isolated and preserve cross-version invariants
paths:
  - "libs/cache/**"
---

# Changing libs/cache

`libs/cache` is shared by multiple CLI commands, concurrent processes, and multiple installed CLI releases on the same machine. A casual change to its API, key derivation, envelope, or filesystem steps can break cross-release reuse or introduce multi-process races that single-process tests will not catch.

**RULE: Do not change `libs/cache` API, layout, or behavior inside a feature PR that consumes it.** Express the feature using the existing `Open` / `Key` / `Get` / `Put` / `GetOrCompute` API. If `libs/cache` genuinely needs a change, land it in its own PR first with the spec and regression tests below. A PR that changes both `libs/cache` and a feature consuming the new behavior must be split.

**Review severity:** a PR that breaks this RULE or leaves `libs/cache/v2/README.md` out of sync with the code is a blocking finding, not a nit.

## Preserving cross-version compatibility

- **On-disk Format 1 (`v1/`) is shared across releases.** Additive envelope fields must be ignored by older readers. A breaking format change must use a new epoch directory (`v2/`) rather than mutating `v1/`.
- **Key and type-fingerprint stability.** `TestKeys` pins a golden entry key hash; changing key derivation or `internal/typefp`'s descriptor grammar silently orphans every user's existing cache entries on upgrade. Only change them deliberately, bump `typefp`'s `domain`, and update `libs/cache/v2/README.md`.
- **Fail-open and zero goroutines.** Data-path calls (`Get`, `Put`, `GetOrCompute`) must never return cache errors, spawn goroutines, or touch disk when `DATABRICKS_CACHE_ENABLED` is false. Reads and sweeps must never create `databricks-cli-cache/` or `v1/` (including when `.sweep` is written during a concurrent `os.RemoveAll`).
- **Transient open races.** Never latch `initFailed` or log warnings on transient concurrent-removal errors (`fs.ErrNotExist`, `errChanged`, or `MkdirAll`'s concurrent `EEXIST` race). Keep a clear comment on each transient case explaining why it can happen.

## Required verification

Whenever you change `libs/cache/v2`, update `libs/cache/v2/README.md`, add targeted regression tests in `cache_test.go` / `typefp_test.go`, and run:

```sh
go test -race -count=1 -cover ./libs/cache/v2/...
DATABRICKS_CACHE_ENABLED=false go test -race -count=1 ./libs/cache/v2/...
```

Confirm `internal/typefp` stays at 100% statement coverage, `libs/cache/v2` stays clean under `-race`, and `TestInterop_RealMultiProcessStress` passes with zero warnings.
