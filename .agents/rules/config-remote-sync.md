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
databricks bundle config-remote-sync --save -o json --select-ids <type>:<id>[,<type>:<id>...]
```

to write that change back into the bundle's YAML. It batches every resource edited since the last run into one `--select-ids`. The user has no terminal and never sees the exit code or the text output. Stderr reaches them only as the details of a failure: one whose `error` is `AlreadyPrinted`, or a non-zero exit. Everything else the UI tells them comes from the JSON payload and the files the command saved. Fixing the YAML by hand in the editor is a last resort, never the recovery path a change relies on.

## The JSON payload is the contract

**RULE: In JSON mode the command exits 0 for every outcome it reports; `status` carries it.** `WriteResult` in `bundle/configsync/output.go` builds the payload. Only a usage error, the Windows check and a payload that cannot be encoded exit non-zero.

| `status` | Meaning | Saved |
| --- | --- | --- |
| `success` | every remote change that would otherwise be lost was written | the files in `files` |
| `partial` | some remote changes were left unapplied; `skippedChanges` names each resource with a `reason` | the files in `files`, with the changes that were written |
| `skipped` | nothing to sync against or into: no selector matched a deployed resource (`errorCode: NO_MATCHING_SELECTOR`), or the config has no such target (`TARGET_NOT_IN_CONFIG`): renamed or removed since the last deploy, or never there | nothing |
| `failed` | `error` says why. `errorCode` is set when the sync itself failed, such as `DETECT_CHANGES_FAILED`, `YAML_APPLY_FAILED` or `SAVE_FAILED`, and absent for an unclassified failure, such as a malformed selector or a fatal build error. `error` is `AlreadyPrinted` when the diagnostics are on stderr | nothing, except files written before a `SAVE_FAILED` |

- `status` covers the whole run. With several selectors, a consumer reads each resource's outcome from `changes` and `skippedChanges` by resource key. A selector that matches nothing is skipped quietly while another one matches.
- In a run that did not fail, `changes[<resource key>][<field path>]` lists every detected change with its `operation`: `add`, `remove`, `replace`, or `skip` with a `reason` saying why that field was left unapplied.
- **RULE: A consumer reads `changes` as well as `status`.** A field can be `skip` in a `success` run when leaving it loses no remote edit, such as a library path a failed build left local: it needs no warning.
- **RULE: Never leave a remote change unwritten without saying so in the payload.** A field edit the sync found but cannot write is `skip` with a reason, and its resource goes in `skippedChanges` so the run is `partial`. When the sync cannot tell which fields changed, such as when it cannot read a cluster policy, the resource goes in `skippedChanges` alone. A message on stderr or in the log does not reach the user.
- Reasons are an open set: the UI maps the ones it knows and shows a generic message for the rest. It also reads the `permissions_` prefix of a `skippedChanges` reason as a skip of the permissions alone, `unapplied_changes` as a skip of the fields `changes` marks `skip` (unless one of their reasons starts with `the bundle build failed`: a library path a failed build left local looks like a remote edit), and any other reason there, `config_only_fields` included, as the whole resource left unchanged, so its recovery covers the whole resource rather than the fields `changes` lists. Renaming or repurposing an existing `status`, `errorCode` or `reason` value, `AlreadyPrinted` or that start of a field's reason breaks the UI.

## YAML edits

**RULE: Change only what a remote change writes.** Every other value must decode the same, and comments, merge keys (`<<:`), variable references (`${var.*}`, `${resources.*}`) and key order stay as they were. Anchors and aliases keep sharing what they shared: when a change removes the value an anchor is on, the anchor moves to an alias that is left. Running the sync again on its own output writes nothing new.

- Data corruption is an untouched value that decodes differently: a plain `yes` that becomes a boolean, a multi-line string that loses a blank line, a value lost from a node an alias shares. It is a bug at any size. A formatting change, such as quoting style or indentation that decodes to the same value, is smaller, but keep it to the nodes the edit writes.
- A change the editor cannot write without touching other values, such as one under a variable reference or through a node an anchor shares, is skipped with a reason, never written into the shared node.

**RULE: Do not handle an apply failure by dropping the failed operation and saving the rest.** The edits to a file depend on each other: a remove or add shifts the sequence indices later edits use, and an edit to an anchored node reaches every alias. A failed apply fails the run with `YAML_APPLY_FAILED` and saves nothing. Keep it that way unless a reviewed change shows that saving the rest is safe for the failing case.

## Tests and reviews

- Cover a change to the payload or to what gets saved with an acceptance test that runs the command as the UI does (`--save -o json --select-ids`), and assert both the payload and the saved YAML (`diff.py` of the file before and after). Extend the test that already covers the case: `variable_reference_parent` covers a `partial` run with fields left under variable references and its repeated sync, `multiline_flow_scalars` a `success` and a run with nothing to sync, `missing_cluster_policy` a resource left unchanged, `json_status_selectors` `skipped` and `failed` selectors, and `TestWriteResultReportsAFailedYAMLEditInThePayload` in `bundle/configsync/output_test.go` how the payload reports a failed apply. No test covers the command classifying that failure as `YAML_APPLY_FAILED` or returning before it saves.
- **RULE: Before calling a behavior a regression, run the same case on the base and on the head.** A defect both show is pre-existing: report it apart from the change under review, and keep the case in a test so it is not reported again.
- **RULE: When a change fixes the behavior a test's `Badness` describes, update or remove that `Badness` in the same PR.**
- Before proposing a follow-up, look for an open PR or issue that already covers it.
