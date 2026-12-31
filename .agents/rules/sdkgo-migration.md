---
description: Look up a difference between the legacy and the modular Go SDK in libs/sdkgo/KNOWN_DIFFERENCES.md before you report, fix or test it
paths:
  - "libs/sdkgo/**"
  - "acceptance/sdkgo/**"
  - "cmd/workspace/**"
  - "cmd/account/**"
  - "internal/cligen/**"
---

# The modular Go SDK migration

Generated commands move from the classic Go SDK to the modular one (`github.com/databricks/sdk-go`), which `DATABRICKS_CLI_GO_SDK=modular` selects. `libs/sdkgo/KNOWN_DIFFERENCES.md` lists each known way in which a command differs between the two, in an Open and an Accepted table.

**RULE: Before you report, fix or test a difference between the legacy and the modular Go SDK, look it up in `libs/sdkgo/KNOWN_DIFFERENCES.md`.**

- A difference in Accepted is settled: don't report it as a finding, don't propose a fix and don't reopen it. Only the migration's owner reopens one.
- A difference that isn't in either table is new: add it to Open under the file's next ID, with a case under `acceptance/sdkgo/<group>/`.
- A PR that changes the output of an accepted difference says so in its description.
