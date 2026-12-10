---
description: Rules for config-remote-sync, which writes edits made in the workspace UI back to bundle YAML
paths:
  - "bundle/configsync/**"
  - "cmd/bundle/config_remote_sync.go"
  - "acceptance/bundle/config-remote-sync/**"
---

# config-remote-sync

`bundle config-remote-sync` is hidden because its only caller is DABs in the Workspace. After a user edits a deployed job or pipeline in the workspace UI, the remote resource has already changed, and the UI runs

```sh
databricks bundle config-remote-sync --save -o json --select-ids <type>:<id>
```

to write that change back into the bundle's YAML. The user has no terminal: they never see stderr, the text output or the exit code. Everything the UI tells them comes from the JSON payload and the files the command saved. Fixing the YAML by hand in the editor is a last resort, never the recovery path a change relies on.

## The JSON payload is the contract

**RULE: In JSON mode the command exits 0 for every outcome; `status` carries it.** `WriteResult` in `bundle/configsync/output.go` builds the payload.

| `status` | Meaning | Saved |
| --- | --- | --- |
| `success` | every remote change that would otherwise be lost was written | the files in `files` |
| `partial` | some remote changes were left unapplied; `skippedChanges` names each resource with a `reason` | the files in `files`, with the changes that were written |
| `skipped` | nothing to sync against or into: no selector matched a deployed resource, or the target is gone since the last deploy (`errorCode: TARGET_NOT_IN_CONFIG`) | nothing |
| `failed` | `error` says why, and `errorCode` classifies it, such as `YAML_APPLY_FAILED`. No `errorCode` means the config did not load; its diagnostics went to stderr | nothing when the YAML could not be generated |

- `changes[<resource key>][<field path>]` lists every detected change with its `operation`: `add`, `remove`, `replace`, or `skip` with a `reason` saying why that field was left unapplied.
- **RULE: A consumer reads `changes` as well as `status`.** A field can be `skip` in a `success` run when leaving it loses no remote edit, such as a library path a failed build left local.
- **RULE: Never leave a remote change unwritten without saying so in the payload.** Mark the field `skip` with a reason, and add its resource to `skippedChanges` so the run is `partial`. A message on stderr or in the log does not reach the user.
- Reasons are an open set: the UI maps the ones it knows and shows a generic message for the rest. Adding a reason is safe. Renaming or repurposing an existing `status`, `errorCode` or `reason` value breaks the UI.

## YAML edits

**RULE: Change only what a remote change writes.** Every other value must decode the same, and comments, anchors and aliases, merge keys (`<<:`), variable references (`${var.*}`, `${resources.*}`) and key order stay as they were. Running the sync again on its own output writes nothing new.

- Data corruption is an untouched value that decodes differently: a plain `yes` that becomes a boolean, a multi-line string that loses a blank line, a value lost from a node an alias shares. It is a bug at any size. A formatting change, such as quoting style or indentation that decodes to the same value, is smaller, but keep it to the nodes the edit writes.
- A change the editor cannot write without touching other values, such as one under a variable reference or through a node an anchor shares, is skipped with a reason, never written into the shared node.

**RULE: Do not handle an apply failure by dropping the failed operation and saving the rest.** The edits to a file depend on each other: a remove or add shifts the sequence indices later edits use, and an edit to an anchored node reaches every alias. A failed apply fails the run with `YAML_APPLY_FAILED` and saves nothing. Keep it that way unless a reviewed change shows that saving the rest is safe for the failing case.

## Tests and reviews

- Cover a change to the payload or to what gets saved with an acceptance test that runs the command as the UI does (`--save -o json --select-ids`), and assert both the payload (`jq '{status, changes, skippedChanges}'`) and the saved YAML (`diff.py` of the file before and after). `ui_contract` covers `success`, `partial` and a repeated sync; `json_status_selectors` covers `skipped`, and `TestWriteResultJSONContract` in `bundle/configsync/output_test.go` a `YAML_APPLY_FAILED` failure.
- **RULE: Before calling a behavior a regression, run the same case on the base and on the head.** A defect both show is pre-existing: report it apart from the change under review, and keep the case in a test so it is not reported again.
- **RULE: When a change fixes the behavior a test's `Badness` describes, update or remove that `Badness` in the same PR.**
- Before proposing a follow-up, look for an open PR or issue that already covers it.
