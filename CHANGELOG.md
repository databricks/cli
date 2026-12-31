# Version changelog

## Release v1.34.0 (2026-12-29)

### CLI

 * `account network-policies create-network-policy-rpc`, `get-network-policy-rpc`, `list-network-policies-rpc` and `update-network-policy-rpc` run on the modular Go SDK (`github.com/databricks/sdk-go`) with `DATABRICKS_CLI_GO_SDK=modular` since v1.33.0, which shipped them on `networking` v0.18.0, though its notes said they stayed on the classic SDK. ([#9277](https://github.com/databricks/cli/pull/9277), [#9283](https://github.com/databricks/cli/pull/9283))
 * `databricks apps dev-remote` now stops the Vite server after a bridge failure on Windows instead of waiting for it forever. ([#9215](https://github.com/databricks/cli/pull/9215), [#9491](https://github.com/databricks/cli/pull/9491))
 * `databricks auth profiles --skip-validate` now fills `auth_type` for a profile without one when its keys identify PAT, basic, OAuth M2M, Azure MSI or Azure client secret authentication. ([#9453](https://github.com/databricks/cli/pull/9453))
 * `databricks completion install` and `uninstall` now edit the file that a symlinked shell rc file (such as `~/.zshrc`) points to instead of replacing the link, and refuse a broken link. ([#9304](https://github.com/databricks/cli/pull/9304))
 * Support `DATABRICKS_CLI_GO_SDK=modular` for `experiments` commands except `update-issue` and the four permission commands. The classic Go SDK remains the default. ([#9391](https://github.com/databricks/cli/pull/9391))
 * Run `jobs list` on the modular Go SDK when `DATABRICKS_CLI_GO_SDK=modular`. ([#9361](https://github.com/databricks/cli/pull/9361))
 * `databricks labs show NAME` now fails with `not found: NAME` when no installed project matches, instead of printing nothing and exiting 0. ([#9327](https://github.com/databricks/cli/pull/9327))
 * With `DATABRICKS_CLI_GO_SDK=modular`, `--json` now warns `unknown field: <name>` and leaves out fields that the request sends in its query, as on the classic SDK. ([#8851](https://github.com/databricks/cli/pull/8851))
 * Run `postgres` commands on the modular Go SDK with `DATABRICKS_CLI_GO_SDK=modular`, except for `create-branch`, `create-role`, `generate-database-credential`, and all `update-*` commands. The classic SDK remains the default. ([#9397](https://github.com/databricks/cli/pull/9397))
 * Repeat a write that is safe to repeat, such as a workspace mkdirs or delete, when it fails with a 500, 502 or 504 error or a cut-off response. ([#8783](https://github.com/databricks/cli/pull/8783))
 * Fix device code logins ending hours early when the plaintext token cache holds the login under both the profile and the host key. A profile refresh now also updates the host key entry when it still holds the old refresh token, so a command that uses only the host no longer sends a refresh token that was already replaced. If a login made with an earlier version still ends early, run `databricks auth login` again. ([#8748](https://github.com/databricks/cli/pull/8748))
 * `databricks sandbox delete <name>` now refuses to delete a sandbox that the local cache maps to the name but that has been renamed since. ([#9307](https://github.com/databricks/cli/pull/9307))
 * Show the loading spinner for single-page lists displayed in the terminal pager, such as `cluster-policies list` with `DATABRICKS_CLI_GO_SDK=modular`. ([#9309](https://github.com/databricks/cli/pull/9309))
 * Fix `databricks ssh connect --base-environment` rejecting the resource ID of a Databricks-provided base environment. ([#9480](https://github.com/databricks/cli/pull/9480))
 * `databricks ssh connect` now warns when it reuses a running SSH server that was started with a different `--max-clients`, `--shutdown-delay` or `--server-timeout` than the one set, instead of silently ignoring the flag. ([#9373](https://github.com/databricks/cli/pull/9373))
 * `databricks sync` and `bundle deploy` no longer delete a remote file without uploading the new one when it changes between notebook and plain file without a new modification time. ([#9336](https://github.com/databricks/cli/pull/9336))
 * Support `DATABRICKS_CLI_GO_SDK=modular` (experimental) for the `connections`, `external-locations`, `metastores` and `storage-credentials` commands except `list` and `storage-credentials validate`, `online-tables get` and `delete`, and two `credentials` commands. ([#9363](https://github.com/databricks/cli/pull/9363), [#9585](https://github.com/databricks/cli/pull/9585))
 * Support `DATABRICKS_CLI_GO_SDK=modular` for `catalogs`, `functions`, `grants`, `model-versions`, `schemas`, `system-schemas`, `table-constraints`, `tables` and `workspace-bindings`. The `list` and `update` commands for catalogs and schemas and `tables list` still use the classic SDK. ([#9362](https://github.com/databricks/cli/pull/9362))
 * Run `databricks volumes` commands on the modular Go SDK when `DATABRICKS_CLI_GO_SDK=modular` is set. ([#9366](https://github.com/databricks/cli/pull/9366))
 * Print local paths with forward slashes on Windows in the `fs` errors the CLI reports itself, such as `no such directory` and `file already exists`. ([#7377](https://github.com/databricks/cli/pull/7377))

### AI Runtime

 * With `-o json`, `databricks air` commands now print a JSON error envelope when `databricks.yml` fails to load. ([#9482](https://github.com/databricks/cli/pull/9482))
 * Show status details in `air get` and run progress, with details on a separate line in interactive progress. ([#9120](https://github.com/databricks/cli/pull/9120))
 * Show multiple local workload configuration errors together in `databricks air run --dry-run`. ([#9575](https://github.com/databricks/cli/pull/9575))
 * Show the selected task's configured Unity Catalog image in `databricks air get` and AIR list details. ([#9577](https://github.com/databricks/cli/pull/9577))
 * Show the job run name in text and JSON output from `databricks air get`. ([#9271](https://github.com/databricks/cli/pull/9271))
 * Show a concise warning with the known cause when `databricks air images push` succeeds but cannot read the compressed image size. ([#9576](https://github.com/databricks/cli/pull/9576))
 * Fix blank error reasons in the `databricks air list` fallback warning. ([#9320](https://github.com/databricks/cli/pull/9320))
 * `databricks air run` launches faster: it reuses the cached user name for a credential for 30 minutes and scans a snapshot code source once for its local checks. ([#7963](https://github.com/databricks/cli/pull/7963), [#9317](https://github.com/databricks/cli/pull/9317))
 * Clarify `databricks air` help: strict Bash options and `--dry-run` validation of overrides in `air run`, detailed config field help, and default node selection in logs. ([#8880](https://github.com/databricks/cli/pull/8880), [#9272](https://github.com/databricks/cli/pull/9272), [#9322](https://github.com/databricks/cli/pull/9322), [#9420](https://github.com/databricks/cli/pull/9420))

### Bundles

 * Link Postgres branches, endpoints, roles, databases and snapshot schedules to their workspace pages in `bundle summary`, `bundle open`, `pipelines open` and `pipelines deploy`, and show `(URL unavailable)` when the lookup fails. ([#6567](https://github.com/databricks/cli/pull/6567))
 * Show the `lakeflow-pipelines` template in the `bundle init` selector and help output. ([#8739](https://github.com/databricks/cli/pull/8739))
 * A `bundle deploy` that was killed or failed partway no longer leaves stale state: the next deploy finishes interrupted creates and updates, and waits for resources left starting, failing if they ended in a failed state. ([#9182](https://github.com/databricks/cli/pull/9182), [#9516](https://github.com/databricks/cli/pull/9516), [#9534](https://github.com/databricks/cli/pull/9534))
 * `bundle plan` now resolves references to fields the backend sets at creation, such as `creator_user_name` or `created_time`, while the referenced resource is updated, instead of showing their dependents as updated or recreated. ([#9262](https://github.com/databricks/cli/pull/9262))
 * `bundle deployment migrate` with no Terraform state now reports it as an error diagnostic, and the automatic migration to the direct deployment engine prints its message without a `Notice:` prefix. ([#9312](https://github.com/databricks/cli/pull/9312))
 * `bundle deploy` now waits for a new or pending quality monitor to become active before changing it, so a change soon after creation no longer fails with `INVALID_STATE_TRANSITION`, and fails if the monitor ends in an error state. ([#9335](https://github.com/databricks/cli/pull/9335))
 * `bundle init` pickers now list the default first, so Enter picks it (serverless compute in `default-scala`), label the SQL warehouse picker correctly, and print long answers in full. ([#9346](https://github.com/databricks/cli/pull/9346), [#9364](https://github.com/databricks/cli/pull/9364))
 * Fix `bundle run` failing, or starting a second run when repeated, after the response to its run-now request was lost. ([#9427](https://github.com/databricks/cli/pull/9427))
 * Fix job task `whl` and `jar` libraries built on a resource reference, such as `${resources.volumes.v.volume_path}/lib.jar`, being made relative to the included file that declares them. ([#9438](https://github.com/databricks/cli/pull/9438))
 * Make `bundle validate`, `bundle plan` and `bundle deploy` faster on bundles with many resources. ([#9251](https://github.com/databricks/cli/pull/9251), [#9252](https://github.com/databricks/cli/pull/9252), [#9253](https://github.com/databricks/cli/pull/9253), [#9254](https://github.com/databricks/cli/pull/9254), [#9257](https://github.com/databricks/cli/pull/9257), [#9446](https://github.com/databricks/cli/pull/9446), [#9472](https://github.com/databricks/cli/pull/9472))
 * Warnings for list items whose variable resolves to the wrong type name each item's own index, instead of an index shifted by earlier such items. ([#9452](https://github.com/databricks/cli/pull/9452))
 * Reject `${variables.X.value}` and `${variables.X.default}` as a secret value when variable `X` has a default, as `${var.X}` already is, since the plaintext default would be deployed. ([#9545](https://github.com/databricks/cli/pull/9545))
 * `bundle deploy` now waits for an app, quality monitor or database instance of the same name that is still being deleted, such as right after `bundle destroy`, then creates it instead of failing. ([#9293](https://github.com/databricks/cli/pull/9293), [#9560](https://github.com/databricks/cli/pull/9560))
 * Fix `bundle plan` reporting an update on every deploy for single-node job clusters that use a cluster policy. ([#9595](https://github.com/databricks/cli/pull/9595))
 * `bundle deploy` now recovers when the create of an app, external location, job run or materialization set times out or loses its response after the backend applied it, instead of failing. ([#8776](https://github.com/databricks/cli/pull/8776), [#8781](https://github.com/databricks/cli/pull/8781), [#9524](https://github.com/databricks/cli/pull/9524))
 * `bundle deploy` no longer fails for an app whose `compute_min_instances` and `compute_max_instances` were set outside the bundle, and leaves them as they are when the config does not set them. ([#9352](https://github.com/databricks/cli/pull/9352))
 * Fix a panic when completing `--target` or `--environment` of any command, and `--resource` of `bundle generate dashboard` and `bundle generate genie-space`. ([#9500](https://github.com/databricks/cli/pull/9500))
 * Fix `bundle validate` failing with an internal error when a complex variable contains a timestamp, such as `created: 2020-01-02`; the value keeps the text as written. ([#9546](https://github.com/databricks/cli/pull/9546))
 * Fix `bundle deploy` and `bundle plan` panicking on a task `libraries` or environment `dependencies` key with no value. ([#9582](https://github.com/databricks/cli/pull/9582))
 * Add the `DATABRICKS_BUNDLE_ENGINE_PARALLELISM` environment variable to set how many resources `bundle plan`, `bundle deploy` and `bundle destroy` process at once (default 10, also when the variable is empty). ([#9463](https://github.com/databricks/cli/pull/9463))
 * `bundle deploy --plan` now requires `--force` for a saved plan that captured remote dashboard or Genie Agent edits, fails instead of overwriting a dashboard or Genie space edited after the plan was saved, and recreates a dashboard deleted remotely. ([#8272](https://github.com/databricks/cli/pull/8272), [#9356](https://github.com/databricks/cli/pull/9356))
 * Quote keys and strings that YAML would read as a number, bool or null (such as a job named `2024`) in the configuration that `bundle generate` and related commands write. ([#9564](https://github.com/databricks/cli/pull/9564))
 * Fix `bundle generate pipeline` for notebook or file libraries inside the pipeline's `root_path`: they now point into the downloaded `root_path` tree, and same-named files in different folders no longer clash. ([#9324](https://github.com/databricks/cli/pull/9324))
 * `bundle generate genie-space` now rejects `--existing-id` together with `--resource` instead of ignoring `--existing-id`. ([#9567](https://github.com/databricks/cli/pull/9567))
 * Fix `bundle deploy` deleting the uploaded libraries that deployed jobs still use before failing on a library file it can't read (a missing `code_source_path`, a directory, or a file removed after `bundle plan`); it now fails before deleting anything. ([#9558](https://github.com/databricks/cli/pull/9558))
 * Fix a failure to read the deploy lock, such as a timeout, being reported as `unlock called when lock is not held`. ([#7257](https://github.com/databricks/cli/pull/7257))
 * Don't update permissions or grants when `bundle deploy` finds that their resource's planned recreate is not needed. ([#9383](https://github.com/databricks/cli/pull/9383))
 * Stop canceling and restarting a continuous pipeline on every `bundle deploy` when its `channel`, `edition`, or `catalog` differs only in letter case from the backend's canonical value. ([#6747](https://github.com/databricks/cli/pull/6747))
 * A cluster policy that sets `data_security_mode` to `DATA_SECURITY_MODE_STANDARD`, `DATA_SECURITY_MODE_DEDICATED` or `DATA_SECURITY_MODE_AUTO` no longer causes an update on every deploy. ([#9357](https://github.com/databricks/cli/pull/9357))
 * Removing an element from a bundle-managed cluster policy now also removes the value it left on the bundle's jobs and clusters in the same deploy. ([#9357](https://github.com/databricks/cli/pull/9357))
 * `bundle plan -o json` now names the cluster policy behind each value skipped as `set_by_policy`, and whether a `fixed` or a `default` element supplies it, in a new `reason_details` field. ([#9350](https://github.com/databricks/cli/pull/9350))
 * Fix deleting a Postgres project (in `bundle destroy` or a deploy that removes it) failing with "Another operation on this project is pending" right after a deploy. ([#9337](https://github.com/databricks/cli/pull/9337))
 * Fix Python mutators failing the bundle when they update a dashboard, genie space or alert loaded from `file_path`. ([#9345](https://github.com/databricks/cli/pull/9345))
 * Fail `bundle plan` and `bundle deploy` when a reference resolves to a number that doesn't fit its integer field (such as `1.9` for `max_concurrent_runs`), instead of deploying a truncated value. ([#6922](https://github.com/databricks/cli/pull/6922))
 * Reject two different local files with the same name that `bundle deploy` would upload to the same remote path, such as `code_source_path` archives or wheels that differ in pip extras; before, one overwrote the other. ([#9435](https://github.com/databricks/cli/pull/9435))
 * `bundle plan --select` and `bundle deploy --select` now read only the selected resources and their dependencies instead of every resource in the bundle. ([#9392](https://github.com/databricks/cli/pull/9392))
 * `bundle plan --select` and `bundle deploy --select` now refuse to rename a catalog or schema while leaving out the resources that move with it, which could leave a later-removed volume behind in the workspace. ([#9431](https://github.com/databricks/cli/pull/9431))
 * Fix `bundle plan` showing an update of unchanged `permissions` and `grants` for a deployment state written by a CLI older than v0.281.0. ([#9526](https://github.com/databricks/cli/pull/9526))
 * Reject infinite and NaN numbers (`.inf`, `.nan`, `float("inf")`) in bundle configuration with an error at their location, instead of failing `bundle validate -o json`, `plan` and `deploy` without saying where. ([#9529](https://github.com/databricks/cli/pull/9529))
 * Print paths with forward slashes on Windows in bundle configuration, include, path translation and library upload error messages. ([#7377](https://github.com/databricks/cli/pull/7377))

### Dependency Updates

 * Update the Go SDK to [v0.217.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.217.0). ([#9585](https://github.com/databricks/cli/pull/9585))
 * Add `github.com/databricks/sdk-go/experiments` v0.18.0 for `experiments` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#9391](https://github.com/databricks/cli/pull/9391), [#9585](https://github.com/databricks/cli/pull/9585))
 * Update `github.com/databricks/sdk-go/networking` from v0.18.0 to v0.20.0 and `usagedashboards` from v0.12.0 to v0.13.0. CLI v1.33.0 shipped v0.18.0 and v0.12.0, though its notes named v0.16.0 and v0.11.0. ([#9277](https://github.com/databricks/cli/pull/9277), [#9283](https://github.com/databricks/cli/pull/9283), [#9585](https://github.com/databricks/cli/pull/9585))
 * Add `github.com/databricks/sdk-go/uc/connections` v0.17.0, `uc/externallocations` v0.13.0 and `uc/onlinetables` v0.12.0 for `DATABRICKS_CLI_GO_SDK=modular`. ([#9363](https://github.com/databricks/cli/pull/9363), [#9585](https://github.com/databricks/cli/pull/9585))
 * Add `github.com/databricks/sdk-go/uc/catalogs`, `uc/functions` and `uc/schemas` v0.14.0, `uc/grants`, `uc/registeredmodels`, `uc/systemschemas` and `uc/workspacebindings` v0.13.0, and `uc/tables` v0.18.0. ([#9362](https://github.com/databricks/cli/pull/9362), [#9585](https://github.com/databricks/cli/pull/9585))
 * Add `github.com/databricks/sdk-go/uc/volumes` v0.14.0 for `databricks volumes` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#9366](https://github.com/databricks/cli/pull/9366), [#9585](https://github.com/databricks/cli/pull/9585))


## Release v1.33.0 (2026-12-22)

### Notable Changes

 * `bundle deploy` now adopts existing grants the first time a `grants` block is added and revokes principals and privileges not in the configuration; revocations need approval or `--auto-approve`. A failed grants read (such as HTTP 403) now fails `bundle plan` and `bundle deploy`, and adding grants while renaming their parent is rejected. ([#7422](https://github.com/databricks/cli/pull/7422))
 * `bundle deploy` now leaves the ACLs of a secret scope without `permissions` in the config as they are, as it does for other resources: it keeps ACLs added outside the bundle, and removing a `permissions` block no longer revokes the ACLs it granted. ([#9036](https://github.com/databricks/cli/pull/9036))

### CLI

 * Fix `databricks account encryption-keys list` and `databricks account credentials list` failing with a nil pointer error in text output on a key without AWS key info, such as a Google Cloud key, or a credential without an STS role. ([#9144](https://github.com/databricks/cli/pull/9144))
 * `DATABRICKS_CLI_GO_SDK=modular` now also applies to the `account federation-policy`, `account network-connectivity` and `account service-principal-federation-policy` commands, except their update commands. ([#8863](https://github.com/databricks/cli/pull/8863))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`), as an experimental opt-in with `DATABRICKS_CLI_GO_SDK=modular`, for `account network-policies delete-network-policy-rpc` and the commands of `account published-app-integration`, `account service-principals-v2`, `account settings-v2`, `account usage-dashboards`, `account users-v2`, `account workspace-assignment` and `account workspace-network-configuration`. The other `account network-policies` commands stay on the classic SDK, since sdk-go's `networking` module doesn't hold the `managed_client_application` origin of an ingress rule. Unset or `legacy`, they use the classic SDK, and their output is unchanged; any other value makes them fail before sending a request. ([#8838](https://github.com/databricks/cli/pull/8838))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`), as an experimental opt-in with `DATABRICKS_CLI_GO_SDK=modular`, for the commands of `account access-control`, `account custom-app-integration`, `account endpoints`, `account groups-v2` and `account metastores`. With it, `account endpoints` commands send the configured workspace ID in an `X-Databricks-Workspace-Id` header. Unset or `legacy`, they use the classic SDK, and their output is unchanged. ([#8832](https://github.com/databricks/cli/pull/8832))
 * Fix `databricks account storage list` failing with a nil pointer error in text output on a storage configuration that has no root bucket. ([#9143](https://github.com/databricks/cli/pull/9143))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`) in the `agent-bricks`, `ai-functions`, `clean-room-asset-revisions`, `clean-room-task-runs` and `compute-migrations` commands with `DATABRICKS_CLI_GO_SDK=modular` (experimental). Unset or `legacy`, they keep the classic SDK and their output. On the modular SDK, `--json` of `ai-functions ai-classify`, `ai-decide`, `ai-extract` and `create-batch` sets the fields that the classic SDK rejects with `unsupported type: uint8`. ([#8864](https://github.com/databricks/cli/pull/8864))
 * `databricks apps start` and `databricks apps stop` with `-o json` and no app name in a project directory now treat an app already in the requested state as success, as they do when the app name is given. ([#9191](https://github.com/databricks/cli/pull/9191))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`) in `artifact-allowlists get` and `update` and the `generate-temporary-*-credentials` commands with `DATABRICKS_CLI_GO_SDK=modular` (experimental). Unset or `legacy`, they keep the classic SDK and their output. ([#8837](https://github.com/databricks/cli/pull/8837))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`), as an experimental opt-in with `DATABRICKS_CLI_GO_SDK=modular`, for the commands of `access-control`, `assume-group`, `current-user`, `groups-v2`, `permission-migration`, `permissions`, `service-principals-v2`, `users-v2` and `account o-auth-published-apps`. With it, `access-control check-policy` sends the query fields that `--json` sets. Unset or `legacy`, they use the classic SDK, and their output is unchanged. ([#8866](https://github.com/databricks/cli/pull/8866), [#8870](https://github.com/databricks/cli/pull/8870))
 * Experimental: with `DATABRICKS_CLI_GO_SDK=modular`, `jobs cancel-all-runs`, `create`, `delete`, `delete-run`, `export-run`, `reset` and `update`, `pipelines apply-environment`, `delete`, `list-graph-elements`, `list-pipeline-events` and `list-pipelines`, and `policy-compliance-for-jobs enforce-compliance`, `get-compliance` and `list-compliance` send their requests through the modular Go SDK (`github.com/databricks/sdk-go`). With it, `pipelines apply-environment` sends an empty JSON object as its request body, and `jobs create` and `reset` send a `git_source` whose `--json` leaves out `git_provider` without it. Unset or `legacy`, they use the classic SDK, and their output is unchanged. ([#8857](https://github.com/databricks/cli/pull/8857))
 * Fix a panic in bundle-aware `databricks labs` commands run inside a bundle, and in account-level labs commands run on a terminal with auth from the environment and no `login.json`. Account-level labs commands now fail before launch when an environment variable would override the account profile picked at the prompt. ([#9156](https://github.com/databricks/cli/pull/9156))
 * Fix a panic in `databricks labs` commands when `login.json` is malformed, or missing for a bundle-aware command run outside a bundle. ([#9119](https://github.com/databricks/cli/pull/9119))
 * Restore the `--parent-path` flag of `databricks lakeview create`, missing since v0.234.0. ([#9042](https://github.com/databricks/cli/pull/9042))
 * Fix `pipelines update --target` failing with "no such target" when run from a bundle directory. ([#9213](https://github.com/databricks/cli/pull/9213))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`) in the `consumer-fulfillments`, `consumer-installations`, `consumer-personalization-requests` and `consumer-providers` commands with `DATABRICKS_CLI_GO_SDK=modular` (experimental). With it, `consumer-personalization-requests create` sends `accepted_consumer_terms` without its `version` when `--json` doesn't set it. Unset or `legacy`, they keep the classic SDK and their output. ([#8850](https://github.com/databricks/cli/pull/8850), [#8952](https://github.com/databricks/cli/pull/8952))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`) in the `consumer-listings` and `provider-listings` commands with `DATABRICKS_CLI_GO_SDK=modular` (experimental). Unset or `legacy`, they keep the classic SDK and their output. ([#8850](https://github.com/databricks/cli/pull/8850), [#8955](https://github.com/databricks/cli/pull/8955))
 * Support `DATABRICKS_CLI_GO_SDK=modular` (experimental) in the `provider-exchange-filters`, `provider-exchanges`, `provider-files`, `provider-personalization-requests`, `provider-provider-analytics-dashboards` and `provider-providers` commands, which then send their requests through the modular Go SDK (`github.com/databricks/sdk-go`). With it, `provider-provider-analytics-dashboards create` sends `{}` as its body, `provider-files list` sends the `file_parent` that `--json` sets, and `provider-provider-analytics-dashboards get` leaves out the IDs that the response doesn't hold. Unset or `legacy`, they use the classic SDK, and their output is unchanged. ([#8856](https://github.com/databricks/cli/pull/8856))
 * Add the `pipelines describe` command to summarize a pipeline and its recent updates. ([#8873](https://github.com/databricks/cli/pull/8873))
 * `pipelines logs` now converts `--start-time` and `--end-time` values with a UTC offset, such as `2025-01-15T10:30:00+02:00`, to UTC; it used to drop the offset and filter events on the wrong time window. ([#9188](https://github.com/databricks/cli/pull/9188))
 * Add the `pipelines query` command to run SQL or preview a dataset on a SQL warehouse. ([#8873](https://github.com/databricks/cli/pull/8873))
 * `pipelines run --no-wait` no longer says the update completed successfully while it is still running, and `pipelines run -o json` prints only the run output as one JSON document instead of three. ([#9165](https://github.com/databricks/cli/pull/9165))
 * `cluster-policies create`, `get` and `list` on the modular Go SDK (`DATABRICKS_CLI_GO_SDK=modular`) now fail with `received HTML response instead of JSON` when a 2xx response body is HTML, whatever its `Content-Type`, as they do on the legacy SDK. ([#9017](https://github.com/databricks/cli/pull/9017), [#9001](https://github.com/databricks/cli/pull/9001))
 * A 2xx response whose body is neither HTML nor valid JSON now fails with the same decode error as the legacy commands, its bug-report prompt and request log included, in commands that run on the modular Go SDK (`DATABRICKS_CLI_GO_SDK=modular`), such as `cluster-policies` and `policy-families`. ([#8713](https://github.com/databricks/cli/pull/8713))
 * `cluster-policies get` with `DATABRICKS_CLI_GO_SDK=modular` now sends a policy ID that isn't valid UTF-8 in the query as its bytes, such as `%FF`, as the legacy SDK does, instead of replacing them with `%EF%BF%BD`. ([#9277](https://github.com/databricks/cli/pull/9277), [#9231](https://github.com/databricks/cli/pull/9231))
 * `--debug` with `DATABRICKS_DEBUG_HEADERS=true` now logs the request headers as the legacy commands log them, credential headers such as `Authorization` included, in commands that run on the modular Go SDK (`DATABRICKS_CLI_GO_SDK=modular`), such as `cluster-policies` and `policy-families`. ([#9097](https://github.com/databricks/cli/pull/9097), [#8713](https://github.com/databricks/cli/pull/8713))
 * `agent-bricks update-custom-llm --json` with `DATABRICKS_CLI_GO_SDK=modular` now rejects an `update_mask` that combines `*` with field paths, such as `"*,instructions"`, instead of replacing the whole custom LLM. ([#9082](https://github.com/databricks/cli/pull/9082))
 * `databricks ssh connect` no longer prints `Received termination signal, cleaning up...` when a session exits normally. ([#9051](https://github.com/databricks/cli/pull/9051))
 * Fix the SSH tunnel server failing on images with OpenSSH 10.4 or later, which print `sshd -T` keywords capitalized. ([#9112](https://github.com/databricks/cli/pull/9112))
 * `databricks sync --watch` and `databricks bundle sync --watch` no longer stop with "cannot store snapshot" when `.databricks` is deleted while they run. ([#9081](https://github.com/databricks/cli/pull/9081))
 * `sync` and `workspace import-dir` now report a workspace folder that has reached its item limit as that, instead of as `access denied: <path>`. ([#9133](https://github.com/databricks/cli/pull/9133))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`) in the `credentials-manager`, `lakeview-embedded`, `notification-destinations`, `policy-compliance-for-clusters`, `recipient-activation`, `recipient-federation-policies`, `resource-quotas`, `statement-execution-v2` and `workspace-settings-v2` commands with `DATABRICKS_CLI_GO_SDK=modular` (experimental). Unset or `legacy`, these commands keep the classic SDK and their output. ([#8865](https://github.com/databricks/cli/pull/8865))
 * `workspace import-dir` now skips a notebook whose name a workspace file or directory already holds, and other workspace uploads report it as `file already exists`, instead of failing with the raw API error. ([#9273](https://github.com/databricks/cli/pull/9273))

### AI Runtime

 * Add `databricks air init` to create the AI Runtime CLI quickstart in `python-quickstart/`. ([#8598](https://github.com/databricks/cli/pull/8598))
 * Clarify which accelerator types and counts the selected workspace supports in `air run` compute field help. ([#9270](https://github.com/databricks/cli/pull/9270))
 * The `databricks air ssh` hints (to reconnect, or to start a new session) now name the CLI the way it was invoked when it was run by a relative path (`./databricks`), so they print commands that run that same build. This applies when the shell passes the path as typed (POSIX shells, cmd.exe); a full path, such as PowerShell or `~` expansion passes, still prints `databricks`. `databricks air convert-to-dabs`'s next steps now quote a POSIX path and the `cd` directory when they need it, make a relative path absolute when they start with `cd`, and name the `databricks` on PATH as `databricks` when the shell passed its full path. ([#9050](https://github.com/databricks/cli/pull/9050))
 * `databricks air pools get` now opens an interactive table in a terminal, like `databricks air list`: the GPU Pools' summary above the workloads, links to each run and its MLflow run, `tab` to pick one GPU Pool, `i` and `L` for a job's details and logs, and `r` to reload. Piped output and `-o json` are unchanged. ([#9128](https://github.com/databricks/cli/pull/9128))
 * `databricks air pools get` now shows the running and queued workloads of each GPU Pool where the workload view is enabled, with the queued ones listed in the order the scheduler will try them. Without a pool ID it now shows every GPU Pool you can use, and `-o json` returns `{"pools": [...]}`, whether or not the view is enabled; a pool ID shows that pool with the same fields as before plus its workloads. `air pools` help now names the feature "GPU Pools". ([#8860](https://github.com/databricks/cli/pull/8860))
 * Clarify in `databricks air run` help that relative `code_source.root_path` values resolve from the workload YAML's directory. ([#9269](https://github.com/databricks/cli/pull/9269))
 * `databricks air ssh` no longer prints `Received termination signal, cleaning up...` when a session exits normally. ([#9051](https://github.com/databricks/cli/pull/9051))
 * `databricks air ssh` now shows the run's status while the run has not started, such as its wait for compute capacity, instead of `Waiting for the SSH server to start...`. Without a terminal, `databricks air ssh` prints each new wait status as its own line. ([#9052](https://github.com/databricks/cli/pull/9052))

### Bundles

 * Fix `${resources...}` references to resource keys that start with a digit, such as `00_my_job` or `123`; a resource with such a key and `permissions` or `grants` failed to plan with `cannot parse`, and references to it were left unresolved. Segments after the first may now be all digits, so text such as `${var.foo.1}` is now a reference. Keys that still cannot be referenced, those starting with `-` (`-job`) or ending with `_` or `-` (`0job_`, `job-`), are now rejected by `bundle validate`, `plan` and `deploy` when the resource has `permissions` or `grants`, is a catalog or schema that other bundle resources are in, or is a volume that a genie agent lists. ([#7970](https://github.com/databricks/cli/pull/7970))
 * `bundle validate` now reports a cycle in resource references or `lifecycle.depends_on`, and `bundle deploy` fails on it before uploading files. ([#7989](https://github.com/databricks/cli/pull/7989))
 * `bundle validate` now reports references to fields that the resource type does not have, such as `${resources.volumes.bar.non_existent}`; `bundle plan` and `bundle deploy` report them before uploading files, with a message that names the resource type and field instead of internal types. ([#8070](https://github.com/databricks/cli/pull/8070))
 * Fix bundle commands failing in a git submodule checkout with `expected "commondir" file in worktree git folder`. ([#8110](https://github.com/databricks/cli/pull/8110))
 * Reject resource keys containing `.` or `[` during validation instead of panicking in `bundle deploy` after files are uploaded. ([#8109](https://github.com/databricks/cli/pull/8109))
 * Fix `bundle validate`, `bundle sync` and `bundle deploy` failing with "permission denied" on a gitignored directory the user cannot read when no `sync.include` pattern can match files in it. `sync.exclude` now applies to every synced file, including files under a `sync.paths` entry that is a symlink or spelled in a different case, so the next deploy removes the matching files from the workspace. ([#8992](https://github.com/databricks/cli/pull/8992))
 * `bundle destroy`, `pipelines destroy` and `apps delete` no longer fail when a task source file or a prebuilt artifact file is missing locally. ([#9030](https://github.com/databricks/cli/pull/9030))
 * Allow a target to override a value set to a complex variable, such as `tasks: ${var.job_tasks}`; the override now merges into the variable's value instead of failing with `cannot merge string with sequence`. ([#9037](https://github.com/databricks/cli/pull/9037))
 * Keep a resource in the deployment state when a later step of its create or update fails, so the next `bundle deploy` finishes it instead of failing with "already exists" or "modified remotely": a dashboard whose publish fails, a catalog whose `isolation_mode` cannot be set, an app whose thumbnail upload fails (now an error instead of a warning), and Postgres projects, branches, endpoints, databases, roles, catalogs and synced tables whose create operation cannot be waited for. ([#9060](https://github.com/databricks/cli/pull/9060))
 * `bundle init` now renders a symlink to a directory in a template like a regular directory, instead of failing with "is a directory". ([#9093](https://github.com/databricks/cli/pull/9093))
 * Reject cluster policy permissions that name no principal in `bundle validate`, instead of failing deploy after the policy is created or `bundle plan` with a path parser error. Secret scope permissions with no principal now report `permission principal is required` at the entry. ([#9094](https://github.com/databricks/cli/pull/9094))
 * Report a cluster, cluster policy or job task library that sets no library type, such as `wheel:` for `whl:`, as a validation error at the entry instead of failing `bundle plan` with an unreadable path error or failing deploy; `bundle destroy` only warns. ([#9102](https://github.com/databricks/cli/pull/9102))
 * Assigning `[]` to app `user_api_scopes` or cluster `libraries` in Python bundles now clears scopes or uninstalls libraries on the next deploy, including values set outside the bundle, matching YAML `[]`. ([#9118](https://github.com/databricks/cli/pull/9118))
 * `bundle deploy` now reports a resource that was created or updated before a later step failed as `created <resource>, but <step> failed: ...` (or `updated ...`), rather than `cannot create <resource>` or `cannot update <resource>`. ([#9194](https://github.com/databricks/cli/pull/9194))
 * Warn about permission entries that are ignored: an entry without a `level` or a principal, a whole-entry reference to another permission, and the extra principals of an entry that names more than one (except for secret scopes and cluster policies). ([#9228](https://github.com/databricks/cli/pull/9228))
 * Report a cluster setting as drift when the cluster policy no longer supplies it, so the next deploy removes it; `bundle plan -o json` marks values the policy supplies with the reason `set_by_policy`. ([#9249](https://github.com/databricks/cli/pull/9249))
 * Fix `pipelines stop` reporting an app as stopped when stopping it failed. ([#9168](https://github.com/databricks/cli/pull/9168))
 * Upload the app thumbnail on the first deploy after `bundle deployment bind` or `bundle deployment migrate`. For an app with `thumbnail_path`, bind now plans that upload, so a non-interactive bind needs `--auto-approve`. ([#8924](https://github.com/databricks/cli/pull/8924))
 * Bundles without resources now get the top-level `permissions`, `run_as` and `presets.trigger_pause_status` checks; `bundle validate`, `deploy` and `destroy` now report these errors for such bundles. Before, an invalid permission level only failed late in deploy and was not checked by destroy. ([#9239](https://github.com/databricks/cli/pull/9239))
 * `bundle config-remote-sync` no longer writes a corrupted reference such as `${var.my_${var.tier}alog}` when a UI edit changes a value that mixes references and text, and one variable's value also appears inside another's. ([#9075](https://github.com/databricks/cli/pull/9075))
 * `bundle config-remote-sync` now writes UI edits to fields a target defines into that target, and leaves the resource unapplied with a reason when writing it would change other targets. ([#8989](https://github.com/databricks/cli/pull/8989))
 * Fix `bundle deploy` failing with "already exists" for a resource it created when the create request's response was lost or failed after the backend applied it. ([#8779](https://github.com/databricks/cli/pull/8779))
 * Fix deployment history losing a resource record, or turning off for a deploy, after one 5xx from the deployment history service. ([#8784](https://github.com/databricks/cli/pull/8784))
 * `bundle deploy` no longer updates, recreates or re-runs a resource whose reference to an updated resource resolves to the value already deployed, such as a job run watching a field that only the backend sets. The plan still shows the action; the deploy reports that it skipped it. ([#6914](https://github.com/databricks/cli/pull/6914), [#8439](https://github.com/databricks/cli/pull/8439))
 * Add `bundle generate job --config-only` to write the job configuration with its original source paths, without downloading files. ([#9206](https://github.com/databricks/cli/pull/9206))
 * Recreate and recompute all members of a materialization set when adding or removing `external_trigger: {}` on an existing member, including sets deployed by older CLI versions. Deployments with `--auto-approve` recreate the set without prompting. ([#8985](https://github.com/databricks/cli/pull/8985))
 * Warn when a pipeline `file` or `notebook` library path contains `**`: such a path matches exactly one directory level, like `*`. ([#9227](https://github.com/databricks/cli/pull/9227))
 * Fix `bundle deploy` failing, and failing again on every later deploy, when a cluster policy or database instance create got a 5xx. ([#8785](https://github.com/databricks/cli/pull/8785))
 * `bundle deploy --plan` keeps listing `python_wheel_wrapper` notebooks it did not regenerate in the deployment state, so a later deploy that restores the state from the workspace (for example from a fresh checkout) deletes them once their task no longer needs them. ([#8067](https://github.com/databricks/cli/pull/8067))
 * Report a clear error when a `${resources...}` reference points to a resource that is not in the bundle configuration, instead of an internal error or deleting the referenced resource during deploy. ([#7999](https://github.com/databricks/cli/pull/7999))
 * Reject `bundle run --pipeline-params` keys other than `full_refresh` when passed together with it; they were dropped from the run request without an error. ([#9136](https://github.com/databricks/cli/pull/9136))
 * `bundle deploy` and `bundle destroy` no longer update or delete a schema or volume at the bundle's recorded name when its `schema_id` or `volume_id` differs from the recorded one: deploy plans a create instead, and destroy only drops the bundle's entry from the state, with a warning, or fails if the resource has `lifecycle.prevent_destroy`. A schema or volume deleted and created again outside the bundle is therefore no longer taken for the bundle's: deploy fails on its name until it is bound again with `bundle deployment unbind` and `bundle deployment bind`. ([#8056](https://github.com/databricks/cli/pull/8056))
 * Fix references such as `${resources.apps.<app>.service_principal_client_id}` in secret scope permissions being sent literally as the ACL principal. ([#9036](https://github.com/databricks/cli/pull/9036))
 * The error for several targets marked `default: true` now lists them in sorted order. ([#9225](https://github.com/databricks/cli/pull/9225))
 * Make the capture of a catalog, schema or volume name as a resource reference deterministic when several bundle resources define the name: the first resource key in sorted order is used, and `bundle validate` warns about such names. ([#9263](https://github.com/databricks/cli/pull/9263))
 * `bundle deploy` and `bundle destroy` now report a workspace folder that has reached its item limit as that, with the API error, instead of as a permission problem. ([#9133](https://github.com/databricks/cli/pull/9133))
 * Warn about and ignore fields that only the CLI sets (such as `url` on a resource) when the bundle configuration sets them. A `thumbnail` key on an app is now this warning instead of an error. ([#8926](https://github.com/databricks/cli/pull/8926))
 * Add the `zero_ops_agents` resource type for managing ZeroOps agents in bundles. ([#8982](https://github.com/databricks/cli/pull/8982))
 * Apply development name prefixes and trigger pause presets to ZeroOps agents. ([#8983](https://github.com/databricks/cli/pull/8983))
 * Manage ZeroOps agent notification destinations with the `notifications` bundle field. ([#8984](https://github.com/databricks/cli/pull/8984))

### Dependency Updates

 * Update the Go SDK to [v0.213.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.213.0). ([#9082](https://github.com/databricks/cli/pull/9082))
 * Update the Go SDK to [v0.214.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.214.0). ([#9217](https://github.com/databricks/cli/pull/9217))
 * Update the Go SDK to [v0.215.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.215.0). ([#9277](https://github.com/databricks/cli/pull/9277))
 * Add `github.com/databricks/sdk-go/networking` v0.16.0 and `usagedashboards` v0.11.0, used by `account network-policies delete-network-policy-rpc` and the `account usage-dashboards` and `account workspace-network-configuration` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8838](https://github.com/databricks/cli/pull/8838))
 * Add `github.com/databricks/sdk-go/aifunctions` v0.19.0, `cleanrooms` v0.15.0, `computemigrations` v0.9.0 and `customllms` v0.11.0, used by the `agent-bricks`, `ai-functions`, `clean-room-asset-revisions`, `clean-room-task-runs` and `compute-migrations` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8864](https://github.com/databricks/cli/pull/8864), [#9241](https://github.com/databricks/cli/pull/9241), [#9288](https://github.com/databricks/cli/pull/9288))
 * Add `github.com/databricks/sdk-go/authentication` v0.12.0, used by the `account federation-policy` and `account service-principal-federation-policy` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8863](https://github.com/databricks/cli/pull/8863))
 * Add `github.com/databricks/sdk-go/accessmanagement` v0.15.0, `oauth` v0.15.0 and `scim` v0.12.0, used by the identity and permissions commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8866](https://github.com/databricks/cli/pull/8866), [#9241](https://github.com/databricks/cli/pull/9241), [#9288](https://github.com/databricks/cli/pull/9288))
 * Add `github.com/databricks/sdk-go/jobs` v0.28.0 and `pipelines` v0.24.0, used by the `jobs`, `pipelines` and `policy-compliance-for-jobs` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8857](https://github.com/databricks/cli/pull/8857), [#9288](https://github.com/databricks/cli/pull/9288))
 * Add `github.com/databricks/sdk-go/marketplaces` v0.13.0, used by the `consumer-fulfillments`, `consumer-installations`, `consumer-listings`, `consumer-personalization-requests`, `consumer-providers`, `provider-exchange-filters`, `provider-exchanges`, `provider-files`, `provider-listings`, `provider-personalization-requests`, `provider-provider-analytics-dashboards` and `provider-providers` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8850](https://github.com/databricks/cli/pull/8850), [#8856](https://github.com/databricks/cli/pull/8856), [#8955](https://github.com/databricks/cli/pull/8955), [#9241](https://github.com/databricks/cli/pull/9241), [#9288](https://github.com/databricks/cli/pull/9288))
 * Add `github.com/databricks/sdk-go/uc/artifactallowlists` v0.11.0 and `github.com/databricks/sdk-go/uc/credentials` v0.14.0, used by `artifact-allowlists get` and `update` and the `generate-temporary-*-credentials` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8837](https://github.com/databricks/cli/pull/8837), [#9288](https://github.com/databricks/cli/pull/9288))
 * Add `github.com/databricks/sdk-go/uc/metastores` v0.12.0, used by the `account metastores` commands with `DATABRICKS_CLI_GO_SDK=modular`. ([#8832](https://github.com/databricks/cli/pull/8832), [#9288](https://github.com/databricks/cli/pull/9288))
 * Add `github.com/databricks/sdk-go/clusters` v0.16.0, `lakeview` v0.14.0, `notificationdestinations` v0.13.0, `settings` v0.14.0, `sharing` v0.17.0, `statementexecution` v0.15.0 and `uc/resourcequotas` v0.12.0, used with `DATABRICKS_CLI_GO_SDK=modular`. ([#8865](https://github.com/databricks/cli/pull/8865), [#9241](https://github.com/databricks/cli/pull/9241), [#9288](https://github.com/databricks/cli/pull/9288))


## Release v1.32.0 (2026-12-17)

### Notable Changes

 * Reject resource keys containing `*` (`bundle destroy`, `bundle deployment unbind` and `bundle summary` only warn); such resources can't be referenced or have permissions. Renaming a deployed resource recreates it; to keep it, unbind it, rename the key and bind it again. ([#8601](https://github.com/databricks/cli/pull/8601))

### CLI

 * The usage telemetry of the automatic installation of Databricks AI tools now records the skills release a machine was on, the release it ended on, and the release the run checked against. ([#8876](https://github.com/databricks/cli/pull/8876))
 * `aitools` automatic updates now check for new skills releases at most once every 24 hours instead of once per CLI version. ([#8692](https://github.com/databricks/cli/pull/8692))
 * `databricks aitools install` run from the home directory no longer offers or accepts the project scope, which would have used the same directory as the global scope, and `update`, `uninstall`, `list`, and `version` no longer treat a global installation there as also a project one. ([#8606](https://github.com/databricks/cli/pull/8606))
 * `databricks aitools install` now suggests `--path <dir>` when it finds no coding agent, for environments without one. ([#8729](https://github.com/databricks/cli/pull/8729))
 * `databricks aitools version` and `databricks aitools update --check` now report a Databricks plugin installed with the agent's own CLI, such as `claude plugin install`, instead of saying that nothing is installed. ([#8706](https://github.com/databricks/cli/pull/8706))
 * `databricks auth logout` with a host URL and `databricks auth describe --host` now read the workspace and account IDs in that URL and in each profile's host as login reads the host, so `auth logout --delete` no longer deletes the profile of another workspace: a trailing slash (`?o=1002/`) no longer hides the workspace ID, a URL whose ID can't be read is rejected, and a profile host whose ID can't be read no longer counts as one that records no ID. `databricks auth token --host` reads profile hosts the same way when it looks for a profile without IDs. ([#8790](https://github.com/databricks/cli/pull/8790))
 * `databricks auth token --output json` now emits a JSON `UNAUTHENTICATED` error on stdout when no cached token exists, the cached token has no refresh token, or token refresh returns `invalid_grant`. ([#8685](https://github.com/databricks/cli/pull/8685))
 * `databricks auth login` through login.databricks.com ignores routing environment variables such as `DATABRICKS_ACCOUNT_ID` and `DATABRICKS_WORKSPACE_ID` when it reads host metadata, so they no longer end up in the saved profile. ([#8627](https://github.com/databricks/cli/pull/8627))
 * Point coding agents at `databricks feedback --help`, with a reminder to ask the user first, when the CLI panics or the API returns a server error (5xx), and reword the command's description in `databricks --help`. ([#8787](https://github.com/databricks/cli/pull/8787), [#8970](https://github.com/databricks/cli/pull/8970))
 * `databricks fs` commands on `/Volumes` and `/Skills` now print Files API errors without the `databricks-api error: ` prefix and include the host, auth type, and next steps after a 401 or 403. ([#8619](https://github.com/databricks/cli/pull/8619))
 * `--json` and other JSON input (such as `variable-overrides.json`) now reject content after a stray closing `}` or `]` instead of silently dropping it. ([#8894](https://github.com/databricks/cli/pull/8894))
 * Add `--wait` and `--timeout` to `databricks pipelines start-update`, and accept `--no-wait` for the default. With `--wait`, the command waits for the update to finish and fails if the update fails or is canceled. ([#7878](https://github.com/databricks/cli/pull/7878), [#8322](https://github.com/databricks/cli/pull/8322))
 * Support the modular Go SDK (`github.com/databricks/sdk-go`) in `policy-families get` and `list` with `DATABRICKS_CLI_GO_SDK=modular` (experimental). Unset or `legacy`, they keep the classic SDK and their output. ([#8830](https://github.com/databricks/cli/pull/8830))
 * Retry GET and HEAD requests answered with HTTP 502 or 504, or whose response body was cut off, instead of failing the command. ([#8308](https://github.com/databricks/cli/pull/8308))
 * Use `databricks sandbox create --cpu` and `--memory-mib` to request a custom size where the sizing preview is available, and `--persistence-enabled` to keep home directory files across stop and start. ([#8462](https://github.com/databricks/cli/pull/8462), [#8649](https://github.com/databricks/cli/pull/8649))
 * Upgrade sandbox SSH client and host keys to ECDSA P-384 without changing compute SSH keys; migrate existing Ed25519 native SSH aliases with `databricks sandbox ssh-setup <sandbox-id> --name <alias> --profile <profile> --overwrite`, using the explicit sandbox ID and keeping the same alias, profile, and `--releases-dir` if used. Existing keys and host pins are preserved in separate namespaces. ([#8595](https://github.com/databricks/cli/pull/8595))
 * API errors now print as the legacy commands print them in commands that run on the modular Go SDK (`DATABRICKS_CLI_GO_SDK=modular`), such as `cluster-policies` and `policy-families`, alone or in the name prompt's text. ([#8710](https://github.com/databricks/cli/pull/8710))
 * API errors without a message now end with `from <method> <path>` in commands that run on the modular Go SDK (`DATABRICKS_CLI_GO_SDK=modular`), such as `cluster-policies` and `policy-families`. ([#8702](https://github.com/databricks/cli/pull/8702))
 * `databricks skills` is now available by default. ([#8931](https://github.com/databricks/cli/pull/8931))
 * Point coding agents at `databricks skills list` on help for commands that no skill covers. ([#8682](https://github.com/databricks/cli/pull/8682))
 * Name the skills to read in the help of commands for coding agents, ranked by the project files. ([#8698](https://github.com/databricks/cli/pull/8698))
 * Save a SPOG profile when `databricks auth login` through login.databricks.com selects a workspace on a SPOG host. ([#8627](https://github.com/databricks/cli/pull/8627))
 * `databricks ssh connect` now prints "Uploading binaries..." only when it uploads the server binaries, and not when they are already in the workspace. ([#8730](https://github.com/databricks/cli/pull/8730))
 * `databricks ssh connect`: an IDE that reconnects after a network outage no longer stays disconnected. In ProxyCommand mode, startup requests that fail because the network is unreachable, including when an HTTP proxy answers that the workspace is unreachable (502, 503 or 504), are now retried during a 100-second window instead of failing on the first attempt. ([#8629](https://github.com/databricks/cli/pull/8629))
 * `databricks ssh connect` now warns when it takes the Linux CLI binaries for the SSH server from PyPI because GitHub can't be reached, and no longer reads pip's settings (`PIP_INDEX_URL`, pip config) to pick the index. To use a PyPI mirror, set `DATABRICKS_SSH_PYPI_INDEX_URL` to its HTTPS index URL. ([#8549](https://github.com/databricks/cli/pull/8549))
 * Workspace commands outside `bundle` no longer send `X-Databricks-Workspace-Id: none` when `DATABRICKS_WORKSPACE_ID=none` is set without a profile. `apps run-local` then gives the app the workspace's ID instead of `none`, `auth describe` shows no `workspace_id`, and `sandbox` commands send their requests instead of refusing. ([#8625](https://github.com/databricks/cli/pull/8625))
 * `databricks auth token` now reports an error when `DATABRICKS_CONFIG_PROFILE` names a profile for a different host or account than the one given as `--host`, a positional host, a `?a=` account ID or `--account-id`, instead of returning that profile's token. ([#8640](https://github.com/databricks/cli/pull/8640))
 * `databricks auth token --host` (which SDKs run when no profile name is configured) now finds the profile for the host's workspace when the profile has `auth_type = databricks-cli` and records no IDs or only the workspace ID, such as a profile saved when login could not discover them. ([#8592](https://github.com/databricks/cli/pull/8592))

### AI Runtime

 * `databricks air convert-to-dabs` now maps more run-config fields onto the job: `accelerator_pool_id` is emitted as `accelerator_pool_id` instead of the legacy `provisioned_capacity_id`, `usage_policy_name` is resolved at deploy through a `usage_policy` lookup variable instead of being rejected, env vars that a run sends through the Jobs API are set on the converted job too, and the bundle sets `presets.jobs_max_concurrent_runs: 1000`, so launches no longer queue behind each other. ([#8948](https://github.com/databricks/cli/pull/8948))
 * Identify the selected node and total node count when printing or following logs from a multinode run with `databricks air logs`. ([#8643](https://github.com/databricks/cli/pull/8643))
 * Keep a shell command passed with `--override` as written in `databricks air run`: a `command` with ` #` or `: ` in it is no longer cut short or refused. ([#8736](https://github.com/databricks/cli/pull/8736))
 * `databricks air run --watch` and `databricks air logs --follow` now exit sooner after a run finishes when the run's execution summary is the last thing it logged and the run was not retried. A line that a process prints after the summary and that is not yet readable when the run finishes may be left out of the stream; `databricks air logs` still shows it. ([#8159](https://github.com/databricks/cli/pull/8159))
 * `databricks air run --watch` and `databricks air logs --follow` now print `Output ended. Waiting for the run's final status...` on stderr once per attempt, when the attempt's execution summary has printed and the run has not finished yet. The line is skipped while a retry is pending and after a failed script that may still be retried; `air logs --follow` does not know the retry limit, so there it is skipped after every failed script. Stdout is unchanged, and `-o json` and quiet mode don't print the line. ([#8745](https://github.com/databricks/cli/pull/8745))

### Bundles

 * Pipelines now wait for the grants and permissions of the resources they refer to or list in `lifecycle.depends_on`, so a pipeline whose run_as principal is granted access to its schema in the same bundle no longer fails with `User does not have CREATE TABLE on Schema`. ([#7142](https://github.com/databricks/cli/pull/7142))
 * Fix `bundle deploy` treating a Maven coordinate or a pip spec with surrounding whitespace in environment dependencies as a local file. ([#8364](https://github.com/databricks/cli/pull/8364))
 * Improve Python bundle documentation with task-based guides, a searchable API reference, responsive navigation, and corrected docstring links. ([#8559](https://github.com/databricks/cli/pull/8559))
 * Add the `usage_policy` variable lookup, which resolves a serverless usage policy (formerly serverless budget policy) name to its ID. ([#8623](https://github.com/databricks/cli/pull/8623))
 * Python resources now send an empty `StreamingMode()`, `TableTrigger()`, `ExternalTrigger()`, `RollingWindow()` or `SawtoothWindow()` as `{}` instead of dropping it, and a bundle with a `python:` section keeps YAML lifetime windows such as `rolling: {}`. Other empty objects, such as `JobRunAs(service_principal_name=None)`, are still dropped. A materialization set that an earlier version deployed from `StreamingMode()` was created without it, so the next deploy asks to recreate the whole set. ([#8645](https://github.com/databricks/cli/pull/8645))
 * Fix error lines from `bundle deploy` sometimes merging with a "Created ..." line printed at the same time. ([#8797](https://github.com/databricks/cli/pull/8797))
 * Fix `bundle plan` showing `deployment.deployment_id` as an update on existing jobs and pipelines after the first deploy in a workspace that records deployment history by default. ([#8834](https://github.com/databricks/cli/pull/8834))
 * Fix Terraform state migration failing with `unexpected character ''' in key-value key` when a permission or grant principal references a resource added since the last Terraform deploy. ([#9020](https://github.com/databricks/cli/pull/9020))
 * Fix bundle `deploy` and `destroy` summaries to report partial successes and resource failures, including completed deletions when replacement creation fails. Align `bundle plan` counts for recreates without a backend deletion, including job runs and immutable snapshots. ([#7006](https://github.com/databricks/cli/pull/7006))
 * Fix `query_text` and `custom_description` set in a `.dbalert.json` file being dropped, and reject a file that sets both such a field and its `*_lines` form. ([#8898](https://github.com/databricks/cli/pull/8898))
 * Fix app `thumbnail_path` failing in bundles with Python resources or mutators ("Unexpected field 'thumbnail_content' for class App"), and reading a same-named file from the sync root instead of the app's directory when `sync.paths` reaches above the bundle root. `bundle validate` now rejects a `thumbnail` key on an app (set `thumbnail_path` instead), and an app that set the internal `thumbnail_content` key directly gets an unknown-field warning, so the next deploy removes that thumbnail. ([#7968](https://github.com/databricks/cli/pull/7968))
 * Make `bundle deployment bind` and `unbind` follow the workspace's deployment history enrollment when the bundle sets nothing, as deploy does. ([#8263](https://github.com/databricks/cli/pull/8263))
 * Cap the best-effort deployment history steps of `bundle deployment bind` and `unbind` at 30 seconds, instead of retrying a throttled service for up to 15 minutes. ([#8212](https://github.com/databricks/cli/pull/8212))
 * `bundle plan` now shows a cluster resize as `update`, and `-o json` reports `update` instead of `resize` and `update_id`, marking an update that changes a resource's ID with `"changes_id": true`. `bundle deploy --plan` rejects plans saved by an earlier CLI version. ([#9023](https://github.com/databricks/cli/pull/9023), [#9055](https://github.com/databricks/cli/pull/9055))
 * `bundle config-remote-sync` skips a remote change to a value that Python code defines or a Python mutator changes, with a reason, instead of failing or writing an edit that does not take effect; the other changes are saved. ([#8793](https://github.com/databricks/cli/pull/8793))
 * Recover deployment history writes that the service applied but whose response was lost (a 504 or a connection reset), instead of failing them on retry with `version_id must be greater than the most recent version` or `sequence_id is outdated`. ([#8312](https://github.com/databricks/cli/pull/8312))
 * Normalize repeated and trailing slashes in `workspace.root_path` and `workspace.state_path` before sending them to the deployment history service, so history is recorded for such paths. ([#8653](https://github.com/databricks/cli/pull/8653))
 * `bundle deploy` with deployment history now recovers a job or pipeline whose create request timed out after the backend created it, taking only one stamped with its own deployment and version. ([#8778](https://github.com/databricks/cli/pull/8778))
 * Fix the migration from Terraform state failing, and blocking `bundle deploy`, when a field of a new list element, such as a task added to a job, refers to a field that is not deployed yet, such as a field of a task added to another job. ([#8503](https://github.com/databricks/cli/pull/8503))
 * `bundle plan` now shows the fields that change in each resource with their old, new and remote values, and marks the field that forces a recreate. `-v` also shows the changes the plan skips and the reason for each action; `-q` now prints one line per resource, `-qq` only the summary and `-qqq` nothing. ([#8626](https://github.com/databricks/cli/pull/8626))
 * Fix `bundle deploy` failing with "exists but has no create time" when a postgres catalog create request failed (500 or 504) but created the catalog. ([#8756](https://github.com/databricks/cli/pull/8756))
 * Link Postgres projects in `bundle summary` to their workspace page. ([#8618](https://github.com/databricks/cli/pull/8618))
 * Fix `bundle validate --output json` leaving out other resources when normalizing a resource added or updated by Python code fails. ([#9078](https://github.com/databricks/cli/pull/9078))
 * Record `bundle deployment unbind` in deployment history when it is enabled, so the service no longer lists the unbound resource. ([#8204](https://github.com/databricks/cli/pull/8204))
 * Distinguish state removal from countable deletion in bundle `deploy` and `destroy` output, stop counting already-missing resources as deleted, verify parent-managed cascades, and skip deletion waits after ignored permission errors. ([#7496](https://github.com/databricks/cli/pull/7496))
 * Fix `bundle deploy` of an app failing with `Setting deployment_source on CreateApp is not enabled in this workspace`: `source_code_path` and `git_source` are again sent only to the app Deploy API, not in app create and update requests. ([#9086](https://github.com/databricks/cli/pull/9086))
 * `bundle deploy --plan` now applies `--select` to the saved plan instead of ignoring it. ([#8725](https://github.com/databricks/cli/pull/8725))
 * Fix `tgz` artifacts built with `include` packing their own output file, and every previous build, when the output path is inside the artifact `path`. ([#8769](https://github.com/databricks/cli/pull/8769))
 * Fix `bundle deploy` setting `custom_max_retention_hours` to 0 on catalogs and schemas whose configuration does not set it, which removed their undrop window. Removing the field from the configuration now leaves the current value in place. ([#9073](https://github.com/databricks/cli/pull/9073))
 * `bundle plan` and `bundle deploy` now warn when a catalog or schema has `custom_max_retention_hours` set to 0 in the workspace but not in the configuration, since objects dropped from it cannot be recovered. ([#9084](https://github.com/databricks/cli/pull/9084))
 * `bundle summary -o json --include-locations` now reports where each variable value comes from under `__variable_origins`. ([#8816](https://github.com/databricks/cli/pull/8816))
 * Fail `bundle deploy` promptly when a vector search index's initial sync fails, instead of waiting up to 75 minutes. ([#8807](https://github.com/databricks/cli/pull/8807))
 * Fix `bundle validate` and `bundle deploy` failing a Python wheel task with "job cluster ... uses incompatible DBR version" when another job has an old-DBR job cluster with the same `job_cluster_key`. ([#8810](https://github.com/databricks/cli/pull/8810))
 * Fix `bundle deploy` not uploading `python_wheel_wrapper` notebooks when `sync.paths` reaches outside the bundle root, and reject a `DATABRICKS_BUNDLE_TMP` outside the sync root with the wrapper enabled. ([#8772](https://github.com/databricks/cli/pull/8772))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#9016](https://github.com/databricks/cli/pull/9016))
 * Update the Go SDK to [v0.212.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.212.0). ([#9017](https://github.com/databricks/cli/pull/9017))
 * Add `github.com/databricks/sdk-go/policyfamilies` v0.7.0, used by `policy-families get` and `list` with `DATABRICKS_CLI_GO_SDK=modular`. ([#8830](https://github.com/databricks/cli/pull/8830))


## Release v1.31.0 (2026-12-10)

### CLI

 * `databricks aitools list`, `update` and `uninstall` also find skill links in `~/.codex/skills` and `~/.copilot/skills` when `CODEX_HOME` or `COPILOT_HOME` is set, and remove only links they installed. ([#8358](https://github.com/databricks/cli/pull/8358))
 * Fix `auth token --host`, `auth logout` and `auth describe --host` to match a profile whose host differs only by the scheme's default port. ([#8413](https://github.com/databricks/cli/pull/8413))
 * `databricks aitools version` and `aitools update --check` now show the Databricks plugin version that Claude Code has installed. ([#8600](https://github.com/databricks/cli/pull/8600))
 * `databricks aitools update` no longer moves aside a skill directory that the CLI did not install; it skips that skill unless you pass `--force`. ([#8443](https://github.com/databricks/cli/pull/8443))
 * `databricks apps init` without `--package-manager` now uses the `packageManager` field in a template's `package.json` when the template has lockfiles for both npm and pnpm or for neither. ([#8412](https://github.com/databricks/cli/pull/8412))
 * `databricks auth login` now says how to update plugins when it offers to install Databricks AI tools, and after a yes shows one line per coding agent instead of the installer's full output. ([#8440](https://github.com/databricks/cli/pull/8440), [#8447](https://github.com/databricks/cli/pull/8447))
 * Show colored output only on a terminal that supports it: `CLICOLOR=0` and `CI` now turn off all colors, and stderr redirected to a file or pipe no longer gets color codes. ([#7738](https://github.com/databricks/cli/pull/7738), [#8259](https://github.com/databricks/cli/pull/8259))
 * Fix delete commands such as `repos delete` failing with "Not Found" when a retried request found the resource already deleted. ([#8309](https://github.com/databricks/cli/pull/8309))
 * Mark `databricks auth login --use-device-code` as Beta in `--help`. ([#8556](https://github.com/databricks/cli/pull/8556))
 * Fix `fs cp` to DBFS writing a corrupt file when a block upload was retried after the backend had already applied it. ([#8311](https://github.com/databricks/cli/pull/8311))
 * Retry fetching host metadata once after a dropped connection or a transient server error instead of skipping it, which could pick the wrong profile, and no longer warn when the connection drops. ([#8310](https://github.com/databricks/cli/pull/8310), [#8351](https://github.com/databricks/cli/pull/8351))
 * `databricks auth logout <URL>` and `auth describe --host <URL>` now pick the profile of the workspace or account that `?o=` or `?a=` in the URL names. ([#8539](https://github.com/databricks/cli/pull/8539))
 * `databricks pipelines test` now suggests `databricks pipelines deploy` when the bundle sets testing but the deployed pipeline has no test sources, and keeps JUnit test names stable across deploys with `workspace.sync_mode: immutable` when deployed state is available. ([#8546](https://github.com/databricks/cli/pull/8546), [#8547](https://github.com/databricks/cli/pull/8547), [#8621](https://github.com/databricks/cli/pull/8621))
 * Retry GET and HEAD requests answered with HTTP 500 up to twice, instead of failing the command. ([#8253](https://github.com/databricks/cli/pull/8253))
 * Add `--cpu`, `--memory-mib` and `--persistence-enabled` to `databricks sandbox create` to set a sandbox's size and keep its files across stop and start. ([#8462](https://github.com/databricks/cli/pull/8462), [#8621](https://github.com/databricks/cli/pull/8621))
 * Fix `databricks sandbox forward` sending concurrent requests over one shared connection, which capped parallel downloads at that connection's throughput. ([#7836](https://github.com/databricks/cli/pull/7836))
 * `databricks environments setup-local` now stops with an error instead of writing a `pyproject.toml` that does not parse. ([#8515](https://github.com/databricks/cli/pull/8515))
 * `databricks environments setup-local` no longer deletes the `constraint-dependencies` you wrote in a uv workspace member, and warns, naming the pins, when it replaces the ones in another project's `[tool.uv]`. ([#8420](https://github.com/databricks/cli/pull/8420), [#8499](https://github.com/databricks/cli/pull/8499))
 * `databricks ssh connect` now checks `--base-environment` before starting a server, and fails instead of reusing a `--name` server that was started with different environment flags. ([#8491](https://github.com/databricks/cli/pull/8491), [#8494](https://github.com/databricks/cli/pull/8494))
 * Add `--folder` to `databricks ssh connect` to choose the remote folder the IDE and shell open in; it defaults to the workspace home folder. ([#8487](https://github.com/databricks/cli/pull/8487))
 * Fix `databricks ssh setup` failing to show the cluster picker when two clusters have the same name. ([#8486](https://github.com/databricks/cli/pull/8486))
 * The SSH tunnel server started by `databricks ssh connect` now negotiates only post-quantum hybrid key exchange or `ecdh-sha2-nistp384`. A client that offers none of the post-quantum hybrids needs `ecdh-sha2-nistp384` to connect. ([#8630](https://github.com/databricks/cli/pull/8630))
 * `databricks ssh` now appears in `databricks --help`. ([#8298](https://github.com/databricks/cli/pull/8298))
 * `databricks aitools install` on Windows now retries for a moment when another program, such as antivirus, briefly holds the new skill files open. ([#8473](https://github.com/databricks/cli/pull/8473))

### AI Runtime

 * Report all conflicting output paths before writing any files with `databricks air convert-to-dabs`. ([#7859](https://github.com/databricks/cli/pull/7859))
 * Show how long `databricks air run --watch` and `databricks air logs --follow` have been waiting for a run to start. ([#8456](https://github.com/databricks/cli/pull/8456))
 * `databricks air run -h config` now says that `mlflow.start_run()` removes `MLFLOW_RUN_ID` from the environment, and how to get the run ID after that. ([#8482](https://github.com/databricks/cli/pull/8482))
 * Link `databricks air` help and dependency validation errors to the AWS and Azure docs, in Markdown for coding agents, and to the per-environment package lists. ([#8444](https://github.com/databricks/cli/pull/8444), [#8451](https://github.com/databricks/cli/pull/8451), [#8532](https://github.com/databricks/cli/pull/8532))
 * Show preemptions in `databricks air get`, `databricks air list`, and `databricks air logs`, and exclude them from retry counts. ([#8437](https://github.com/databricks/cli/pull/8437))
 * Support HIGH and PREEMPTABLE GPU Pool priorities in `databricks air run` and show the priority in `databricks air get`. ([#8441](https://github.com/databricks/cli/pull/8441))
 * Add `databricks air recap2026`, which builds recap cards from your 2026 AI Runtime runs in MLflow and saves them to a new folder in your workspace. ([#8377](https://github.com/databricks/cli/pull/8377))

### Bundles

 * Stop reporting a schema created with SQL as updated on every deploy because of the `owner` property it carries. ([#7971](https://github.com/databricks/cli/pull/7971))
 * Report an error in `bundle validate`, `plan` and `deploy` when a job's `table_update` trigger lists several tables without a condition, instead of failing at job creation. ([#7969](https://github.com/databricks/cli/pull/7969))
 * Add missing descriptions to the bundle JSON schema for 13 resource types under `resources` (such as `alerts` and `catalogs`) and for the `lifecycle` field of 5 resource types. ([#7356](https://github.com/databricks/cli/pull/7356))
 * Fix bundle commands with Python code failing with "unexpected change at variables.X.default" for a variable default such as `1.0` or `1e3`. ([#7842](https://github.com/databricks/cli/pull/7842))
 * Reject app `config.env` entries that have neither `value` nor `value_from` during validation, naming the variable instead of failing with an API error on `bundle run`. ([#7883](https://github.com/databricks/cli/pull/7883))
 * Fix an app with `lifecycle.started: true` not being redeployed when only files under its `source_code_path` changed; the first deploy after upgrading redeploys each such app once. `databricks apps deploy` in a project directory now deploys such an app once per run, skipping the run step when the deploy step already deployed it; apps with `git_source` are still run. ([#7974](https://github.com/databricks/cli/pull/7974))
 * Fix a panic in `bundle plan` and `bundle deploy` with the direct deployment engine when an app in the deployment state was deleted outside the bundle and its `config` changed; the plan now creates the app again. ([#8266](https://github.com/databricks/cli/pull/8266))
 * Fix the direct deployment engine clearing an app's `user_api_scopes` on unrelated updates when the bundle does not declare them. Scopes set outside the bundle, such as `jobs`, are now kept and no longer show as drift. Declared scopes are still enforced on deploy. ([#7193](https://github.com/databricks/cli/pull/7193))
 * Fix `bundle init ""` failing when "app-appkit" or "custom..." is picked in the template prompt. ([#8404](https://github.com/databricks/cli/pull/8404))
 * Show the bundle name and workspace path (`workspace.root_path`) on deploy when the deployment state file (`deployment.json`) is absent from `workspace.state_path`, unless quiet output is requested. ([#8554](https://github.com/databricks/cli/pull/8554))
 * Fix `bundle generate dashboard --watch` printing the same error forever when it cannot read the dashboard's status; it now exits with the error. ([#8454](https://github.com/databricks/cli/pull/8454))
 * `bundle generate` and `apps import` now fail when two workspace notebooks or files would be saved to the same local file, instead of silently keeping one. ([#8476](https://github.com/databricks/cli/pull/8476))
 * `bundle generate` now asks for `--key` when the resource's name has no letters or digits, instead of writing a configuration the bundle cannot load. ([#8502](https://github.com/databricks/cli/pull/8502))
 * `bundle init` in a Databricks workspace outside a Git folder now writes a `.databricks/.local_bundle` marker file next to each `databricks.yml` it creates. ([#8445](https://github.com/databricks/cli/pull/8445))
 * Fix `bundle run` failing when reading the job run's status or output hits a dropped connection or a transient server error; the read is now retried. ([#8484](https://github.com/databricks/cli/pull/8484))
 * Reject `job_runs` `lifecycle.triggers.on_value_change` on a whole resource (`${resources.jobs.foo}`) at validate time instead of failing the plan. ([#8313](https://github.com/databricks/cli/pull/8313))
 * Translate relative `sql_condition.file.path` values in a job's `trigger`, `triggers` and `schedule` to their deployed workspace locations. ([#8553](https://github.com/databricks/cli/pull/8553))
 * Fix `bundle deployment migrate` failing on every retry with "failed to open WAL file" after a failed migration. ([#8467](https://github.com/databricks/cli/pull/8467))
 * Print modern pipeline update URLs from `bundle run` and `pipelines run` instead of legacy hash-fragment links. ([#8555](https://github.com/databricks/cli/pull/8555))
 * Support `*` patterns in `bundle deploy --select` and `bundle plan --select`, such as `'jobs.*'` for every job or `'etl_*'` for resources of any type whose name starts with `etl_`. ([#7977](https://github.com/databricks/cli/pull/7977), [#8304](https://github.com/databricks/cli/pull/8304))
 * Fix `bundle init` offering SQL warehouses the user can only view in the `default-sql` and `dbt-sql` templates, and picking one of them when there is no terminal. ([#8422](https://github.com/databricks/cli/pull/8422))

### Dependency Updates

 * Update the terminal UI libraries to the Charm v2 family: Bubble Tea v2.1.1, Bubbles v2.2.1, Lip Gloss v2.1.0 and huh v2.0.3. ([#7742](https://github.com/databricks/cli/pull/7742))
 * Update the Go SDK to [v0.209.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.209.0). ([#8493](https://github.com/databricks/cli/pull/8493), [#8599](https://github.com/databricks/cli/pull/8599))
 * Bump Go toolchain to 1.27.5. ([#8594](https://github.com/databricks/cli/pull/8594))
 * Add `golang.org/x/image` v0.48.0, used by `databricks air recap2026`. ([#8377](https://github.com/databricks/cli/pull/8377), [#8621](https://github.com/databricks/cli/pull/8621))


## Release v1.30.0 (2026-12-03)

### CLI

 * Respect `CODEX_HOME` and `COPILOT_HOME` when installing skill files. Existing links in the default home may need cleanup after switching homes. ([#8277](https://github.com/databricks/cli/pull/8277))
 * `databricks sync` and bundle file sync no longer report a remote directory as deleted when it stays because it holds files that sync does not track; they print a warning instead. ([#8307](https://github.com/databricks/cli/pull/8307))
 * CLI 1.30.0 and newer now update the Databricks AI tools that an earlier CLI version installed (for example with `databricks aitools install`) automatically, on the first run of each new CLI version. Turn this off with `databricks aitools auto-install disable` or `DATABRICKS_AITOOLS_AUTO_INSTALL=false`. ([#8290](https://github.com/databricks/cli/pull/8290))
 * `databricks aitools install`, `databricks aitools update` and the automatic install now record each skill as soon as it is in place, so an install cut short continues where it stopped, and `databricks aitools uninstall` removes what it left. ([#8320](https://github.com/databricks/cli/pull/8320))
 * `databricks api`: `--json` on GET, HEAD and DELETE is added to a query string the path already has and rejects array and object fields, `Content-Type: application/json` is sent only with a request body, and a response that is not JSON (CSV, XML, an event stream) is printed as is; `--json @-` reads standard input wherever `--json` accepts `@path/to/file.json`. ([#8299](https://github.com/databricks/cli/pull/8299))

### AI Runtime

 * `databricks air get -o json` now reports `max_retries` for runs submitted with `databricks air run`, as the text view does, instead of `null`. The config itself is still included only with `--include-config`. ([#8284](https://github.com/databricks/cli/pull/8284))

### Bundles

 * Fix `bundle init` rejecting a valid integer for a template property declared only in `anyOf`, and not matching an integer `const` or `enum` in `anyOf` or `skip_prompt_if`. ([#8160](https://github.com/databricks/cli/pull/8160))
 * Retry publishing a newly created dashboard after a transient error (e.g. 504 DEADLINE_EXCEEDED) instead of deleting it and failing the deploy, in the direct deployment engine. ([#8170](https://github.com/databricks/cli/pull/8170))
 * Fix `bundle generate pipeline` for a pipeline whose `root_path` folder has no files: it now creates the source directory, so the generated bundle loads. ([#8289](https://github.com/databricks/cli/pull/8289))
 * Fix `bundle generate genie-space --resource` and `bundle generate dashboard --resource` writing `file_path` relative to the current directory instead of the bundle sync root. ([#8293](https://github.com/databricks/cli/pull/8293))
 * Report a target-level `compute_id` deprecation warning only for the selected target. ([#8350](https://github.com/databricks/cli/pull/8350))
 * Add `lifecycle.triggers.on_value_change` for `job_runs`: re-fire the run when a watched expression's resolved value changes. ([#6341](https://github.com/databricks/cli/pull/6341))
 * Fix wheels patched for `dynamic_version`: keep file modes, rename the `.data` directory, keep distribution names that contain the version, and only rewrite the `Version` header. ([#7928](https://github.com/databricks/cli/pull/7928))
 * Fix the resource prompt of `bundle run`, `bundle open` and `pipelines` commands showing only one of several resources with the same name. ([#8346](https://github.com/databricks/cli/pull/8346))
 * Fix `bundle run --restart` cancelling a job's active runs when `--only` or the run parameters are invalid; the arguments are now checked before anything is cancelled. ([#8344](https://github.com/databricks/cli/pull/8344))
 * Fix file sync replacing or deleting the deployment lock and state files when `workspace.state_path` is under `workspace.file_path`; local files with those names in the state directory (such as `deploy.lock` or `resources.json`) are no longer uploaded. ([#8236](https://github.com/databricks/cli/pull/8236))
 * Warn about duplicate keys in bundle YAML files: YAML requires keys to be unique, and the later value silently replaced the earlier one. A future release will make this an error; `bundle validate --strict` fails on the warning now. ([#8305](https://github.com/databricks/cli/pull/8305))

### Dependency Updates

 * Update the Go SDK to [v0.207.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.207.0). ([#8349](https://github.com/databricks/cli/pull/8349))


## Release v1.29.0 (2026-12-02)

### Notable Changes

 * Introduce device code login: `databricks auth login --use-device-code` logs in from a machine that cannot open a browser, such as a headless server or an SSH session, by approving the login in a browser on another device. See [docs/device-code-login.md](https://github.com/databricks/cli/blob/main/docs/device-code-login.md). ([#8069](https://github.com/databricks/cli/pull/8069))

### CLI

 * Automatic installation of Databricks AI tools no longer moves a Databricks skill that you put into a coding agent's skills directory (for example `~/.cursor/skills/databricks-sql`) to a temporary directory when no `databricks aitools install` has run yet. While that skill is there it installs no skills, though agents that use the Databricks plugin still get it; if you answered yes to the install question, it prints which skill it kept and the command that replaces it. A later CLI version finishes the install once you move the skill out. ([#8071](https://github.com/databricks/cli/pull/8071))
 * Automatic installation of Databricks AI tools no longer runs a coding agent's CLI after a command you ran for something else, so a Databricks plugin install no longer runs out of time there: an agent without the Databricks plugin gets skill files, an agent that has the plugin keeps it and gets no skill files next to it, and `databricks aitools update` still updates the plugin. Only the install that follows a yes to the question of `databricks auth login` installs the plugins, as `databricks aitools install --scope=global` does. When that install is stopped, a later run gives the skill files to the agents that did not get them, keeping the skill files you edited since, and runs no agent's CLI: an agent that was to get the plugin is left for `databricks aitools install`. On Windows, where stopping an agent's CLI does not stop the processes it started, no automatic installation runs an agent's CLI. `databricks aitools update` no longer gives skill files to an agent that has the Databricks plugin and none of the CLI's skill files. ([#8224](https://github.com/databricks/cli/pull/8224))
 * `databricks aitools install --skills-only --scope project` now installs Codex skills into `<project>/.agents/skills` instead of skipping Codex. `databricks aitools update --scope project` refreshes those skills, and adds none for Codex to a project that does not have them. ([#7990](https://github.com/databricks/cli/pull/7990))
 * `databricks aitools auto-install enable` and `disable` now send usage telemetry when they change the setting, and the other places that ask for or change the consent to installing Databricks AI tools automatically record that too. `databricks auth login` sends that record, and the events of the automatic installation that runs after the answer, with the profile it saved, but only when it asked about installing the tools. When the configured workspace is slow or unreachable, `enable` and `disable` can take up to about 6 seconds longer. Such a login prepares the upload while it waits for the answer, so it takes up to about 3 seconds longer, or up to about 6 when the answer comes within 3 seconds. Set `DATABRICKS_CLI_DISABLE_TELEMETRY=1` to opt out. ([#8194](https://github.com/databricks/cli/pull/8194))
 * When the automatic installation of Databricks AI tools is turned off (for example by `databricks aitools auto-install disable` or `DATABRICKS_AITOOLS_AUTO_INSTALL=false`), the CLI no longer prints its install hint for coding agents or Claude Code's plugin install line. ([#8194](https://github.com/databricks/cli/pull/8194), [#8211](https://github.com/databricks/cli/pull/8211))
 * `databricks aitools install` now reports a coding agent as failed, with a step to recover, when it cannot write the skill files into that agent's skills directory (for example one left owned by root by an earlier run with sudo). It used to report the agent as installed and exit with code 0; it now exits with code 1 when that agent was named with `--agents` or no other agent was set up. `databricks apps init` names such an agent with the same kind of step, and the automatic install retries when no agent got the skills. ([#7962](https://github.com/databricks/cli/pull/7962))
 * `databricks aitools install`, `databricks aitools update` and the automatic install now see a Databricks plugin for Codex or GitHub Copilot installed with the agent's own CLI. When the agent's CLI is not on PATH they keep the plugin and add or update no skill files next to it, and `install` and `update` remove the skill files an earlier run added, so the agent no longer loads every Databricks skill twice. `install --skills-only` skips such an agent and names the agent's own command that removes the plugin. ([#7917](https://github.com/databricks/cli/pull/7917))
 * `databricks auth login` now asks about installing Databricks AI tools with a short card that names the coding agents that get them and says how to turn automatic installs off. An empty reply asks only the card's last line again. ([#8242](https://github.com/databricks/cli/pull/8242))
 * `databricks aitools` commands no longer fail when the latest skills release cannot be looked up: they warn and use the newest release they know, and never downgrade installed skills unless the compatibility manifest entry sets `"allow_downgrade": true` to roll back a bad release. The lookup now reads the version file the skills repository publishes on the host that serves the skill files, instead of the rate-limited GitHub API, so `DATABRICKS_CLI_GITHUB_API_URL` no longer affects it and a `DATABRICKS_SKILLS_BASE_URL` mirror must serve `main/metaplugin/version.meta.json`, and answer `HEAD` for each release's `manifest.json`, for the lookup to succeed. A compatibility manifest entry can track the latest release with `"use_latest": true`, which older CLI versions ignore, and the entry for CLI 1.23.0 and newer now does, so `databricks aitools install` and `update` install the latest skills release instead of 0.2.47. ([#8202](https://github.com/databricks/cli/pull/8202), [#8203](https://github.com/databricks/cli/pull/8203))
 * `databricks aitools uninstall` now removes the skill directories it copied into a single agent's skills directory when they are unmodified; before, it reported them as uninstalled but left them in place. ([#7936](https://github.com/databricks/cli/pull/7936))
 * A global `databricks aitools uninstall` run while the automatic installation of Databricks AI tools is installing now fails before it removes anything and asks to run it again, instead of reporting success and having the installation put the tools back seconds later. An opt-out stored while an automatic installation is deciding whether to install (`databricks aitools auto-install disable`, say) now stops it. ([#7924](https://github.com/databricks/cli/pull/7924))
 * Fix `databricks fs rm` and `fs rm -r` on UC Volumes failing with "file does not exist" or "no such directory" after a delete was retried. ([#7926](https://github.com/databricks/cli/pull/7926))
 * Use the public Sandbox SDK for `databricks sandbox` lifecycle commands, including native SDK JSON output that requires scripts using the previous field names to migrate; preserve short IDs, readiness and terminal text, with SSH through port forwarding. `--idle-timeout 0` now disables auto-stop; use `--no-autostop=false` to reset to the 10-minute default. ([#8040](https://github.com/databricks/cli/pull/8040))
 * Remove `sandbox register` and `sandbox ssh-key`; use OAuth-backed `sandbox ssh` or `sandbox ssh-setup` instead, without changing existing SSH keys, configuration, or server registrations. ([#8098](https://github.com/databricks/cli/pull/8098))
 * Show migration instructions when retired `sandbox register` or `sandbox ssh-key` commands are invoked, including with their legacy flags. ([#8180](https://github.com/databricks/cli/pull/8180))
 * `databricks ssh connect --accelerator` now accepts any serverless GPU type name, such as `GPU_1xRTX6000`, instead of only `GPU_1xA10` and `GPU_8xH100`; the workspace validates which GPU types and environment versions are available. ([#7833](https://github.com/databricks/cli/pull/7833), [#7957](https://github.com/databricks/cli/pull/7957))
 * `databricks ssh connect` now reuses an existing secret scope for its SSH keys only if the scope is Databricks-backed and its ACL grants MANAGE to the current user and no access to any other principal, and otherwise fails with an error that explains how to delete the scope and connect again. ([#8141](https://github.com/databricks/cli/pull/8141))
 * `databricks ssh connect`: the SSH server now writes the client public key from the session's secret scope to `authorized_keys` in canonical form, and fails with an actionable error if the stored key is not a single SSH public key without options. ([#7994](https://github.com/databricks/cli/pull/7994))

### AI Runtime

 * Show workspace-specific supported GPU counts in `databricks air run -h config.compute.num_accelerators`. ([#8215](https://github.com/databricks/cli/pull/8215))
 * `databricks air cancel --all` now lists the runs it matches even with `--yes`, and its help says that `--all` includes runs started from other terminals, scripts and agents, and that runs can be cancelled by ID instead. `air get` now shows a "Cancel reason" for cancelled runs, such as "Run cancelled by user". ([#8233](https://github.com/databricks/cli/pull/8233))
 * Clarify that the `air run` PyTorch warning checks direct dependencies and may appear when another dependency installs PyTorch. ([#8214](https://github.com/databricks/cli/pull/8214))
 * Make `databricks air run --dry-run` say that only static and workspace validation ran, and that dependencies were not installed and code was not run. ([#8219](https://github.com/databricks/cli/pull/8219))
 * Remove outdated Preview labels and the runtime warning from `databricks air images push`. ([#8097](https://github.com/databricks/cli/pull/8097))
 * Print the source image size in `databricks air images push`, and after the push the compressed size and layer count from the pushed manifest, with a link to the Databricks Artifact Registry image limits. ([#7868](https://github.com/databricks/cli/pull/7868))
 * Warn in `databricks air images push` when the source image sets a `WORKDIR` other than `/`, suggest absolute paths in commands and scripts, and link the AI Runtime `command` docs. ([#7867](https://github.com/databricks/cli/pull/7867))
 * Accept `experiment_name` as an alias for `experiment` in `databricks air list --filter`. ([#8220](https://github.com/databricks/cli/pull/8220))
 * `databricks air logs` with no logs to show now reports `PENDING` for a run that is waiting for compute (matching `air get`), prints the `air logs --follow` command to run when not following an active run, and for `--retry N` on a finished retry reports how that retry ended. ([#8232](https://github.com/databricks/cli/pull/8232))
 * `databricks air run` now warns when code passes a run ID to `mlflow.start_run()` before training a Hugging Face Trainer that reports to MLflow, which fails the job with "Run ... is already active" when training begins. ([#8234](https://github.com/databricks/cli/pull/8234))

### Bundles

 * Record deployment history by default for bundles deployed to a workspace that Databricks has enrolled. Set `experimental.deployment_history: false` to opt out. ([#7895](https://github.com/databricks/cli/pull/7895))
 * Recover from a create request that failed after the backend applied it for more resources (Unity Catalog catalogs, schemas, volumes, external locations, registered models and secrets; Lakebase endpoints, databases, synced tables and snapshot schedules; secret scope permissions), in the direct deployment engine. ([#7910](https://github.com/databricks/cli/pull/7910))
 * Fix the bundle auth error "the host in the profile doesn’t match the host configured in the bundle" when only one of the hosts includes the default port, such as `:443`. ([#7948](https://github.com/databricks/cli/pull/7948))
 * Do not warn about missing required fields under an optional block that is explicitly null, such as a job's `schedule: null`. ([#7982](https://github.com/databricks/cli/pull/7982))
 * Fix `bundle deploy` failing with "no such file or directory" when a `dynamic_version` wheel artifact has several wheels of the same package. ([#8027](https://github.com/databricks/cli/pull/8027))
 * `bundle deploy` and `bundle destroy` no longer warn when a delete fails but a read finds the resource missing or in terminal teardown, which is the usual outcome when a delete is retried after a transient error. The message is logged at debug level. ([#8046](https://github.com/databricks/cli/pull/8046))
 * Fix `bundle deploy` and `bundle destroy` with the direct engine sometimes failing with "Cluster ... does not exist" when a cluster in the state was already deleted. ([#8068](https://github.com/databricks/cli/pull/8068))
 * Fix notebooks with an upper-case extension (for example `notebook_path: ./etl.R`) being reported as not found when deploying a bundle from the workspace. ([#8093](https://github.com/databricks/cli/pull/8093))
 * Fix `bundle init` ignoring the default of, and not prompting for, a template property with a JSON schema `format` other than `warehouse_path` (an integer one printed `Validation failed` forever). Without a TTY, such a property with no default and no value from `--config-file` now fails like any other property instead of rendering as an empty string. ([#8094](https://github.com/databricks/cli/pull/8094))
 * Don't update the unchanged permissions of a vector search endpoint, model serving endpoint or model when the resource itself is updated in place (direct engine). ([#8108](https://github.com/databricks/cli/pull/8108))
 * Fix a crash in `bundle init` when the config file sets a `number` property, or an `integer` property declared only in `anyOf`, to null, or when a `number` property has null in its `enum`. ([#8155](https://github.com/databricks/cli/pull/8155))
 * Fix `bundle deploy --plan` uploading the wrong wheels for `dynamic_version` artifacts with a build command when the build output matches several wheels. It now also uploads every library file the plan references, and fails before uploading anything when one of them no longer exists locally. ([#8157](https://github.com/databricks/cli/pull/8157))
 * Fix target overrides of `mode`, `cluster_id` and `git` failing with `expected a map to index ..., found nil` when the top-level `bundle` key is empty. ([#8166](https://github.com/databricks/cli/pull/8166))
 * Fix a crash in `bundle init` when a template schema sets a property to null, for example `"properties": {"p": null}`. It now fails with an error naming the property. ([#8168](https://github.com/databricks/cli/pull/8168))
 * Fix target variable overrides being dropped with a warning, so the root value was used: short-form and complex-value overrides under the deprecated `environments` key, and unquoted dates under `targets`. Short-form overrides under `environments` of a variable that is not defined now fail with `variable x is not defined but is assigned a value`, as they already did under `targets`. A target override no longer panics when the variable's `type` is not a string, and a scalar `targets` value (such as `targets: false`) is reported at its location instead of failing with `failed to rewrite`. ([#8183](https://github.com/databricks/cli/pull/8183))
 * Fix bundle commands failing with `can't find ".venv/bin/python3"` when run from a subdirectory of a bundle that sets a relative `python.venv_path`. ([#8184](https://github.com/databricks/cli/pull/8184))
 * Fix external location updates not clearing `read_only` or `fallback` in the direct deployment engine when they are removed from the bundle configuration; a value set outside the bundle is now reset to the configuration on deploy, as the plan already showed. ([#8230](https://github.com/databricks/cli/pull/8230))
 * Fix `bundle generate app` for an app with no source code to download (never deployed, or an empty workspace source folder): it now creates the source directory, so the generated bundle loads. ([#8244](https://github.com/databricks/cli/pull/8244))
 * Fix `bundle deploy` and `bundle destroy` without deployment history reporting success and dropping a resource from state when the backend rejects its delete; the resource stayed in the workspace untracked. ([#7931](https://github.com/databricks/cli/pull/7931))
 * Add the `genie_agents` resource for managing AI/BI Genie agents on the direct deployment engine. ([#7617](https://github.com/databricks/cli/pull/7617))
 * Apply a secret scope rename that was pending when a bundle migrates from terraform state to the direct engine: the scope is recreated under the new name, which deletes the secrets stored in the old scope, as a direct deploy of the same rename does. ([#7980](https://github.com/databricks/cli/pull/7980))
 * `bundle deploy --plan` now pulls the deployment state, so applying a saved plan from a fresh checkout deletes files removed from the bundle. Because `--plan` skips the build, synced build outputs missing from the apply checkout (for example files a `prebuild` script writes) are deleted from the workspace too. ([#7988](https://github.com/databricks/cli/pull/7988))
 * Record deployment history for `bundle deployment bind` when deployment history is enabled. ([#7817](https://github.com/databricks/cli/pull/7817))
 * Rename registered models in place; a model in a renamed catalog or schema keeps its versions. ([#7379](https://github.com/databricks/cli/pull/7379))
 * `bundle run` and `pipelines run`, `stop`, `dry-run` and `test` on a never-deployed bundle now report a KEY that is not defined in config, instead of suggesting `databricks bundle deploy`. ([#7985](https://github.com/databricks/cli/pull/7985))
 * UC secrets follow a renamed catalog or schema. ([#7381](https://github.com/databricks/cli/pull/7381))
 * The warning shown when a bundle's root path is under `/Workspace/Shared` now links to the FAQ on moving a deployment off `/Workspace/Shared`. ([#6353](https://github.com/databricks/cli/pull/6353))
 * `bundle summary` (text and JSON output) now resolves `${resources.*}` references from the configuration and the deployed resource ids, for example a synced table named after its catalog, and builds resource URLs from them, so `bundle open` and `pipelines open` open the right page. References to values that are not set locally (ids of resources not deployed yet, fields only the workspace has) and to sensitive fields stay as they are. Synced database table URLs now point to the table in Catalog Explorer. ([#8111](https://github.com/databricks/cli/pull/8111))
 * Fix `bundle deploy` and `sync` deleting the remote copy of a notebook or file when the local file is an `.ipynb` with invalid JSON or cannot be read. ([#8032](https://github.com/databricks/cli/pull/8032))
 * Warn when a bundle's `run_as` identity may lack access to deployed files, with guidance for top-level permissions and source-linked files. ([#7313](https://github.com/databricks/cli/pull/7313))

### Dependency Updates

 * Update the Go SDK to [v0.204.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.204.0). ([#7955](https://github.com/databricks/cli/pull/7955))
 * Update `go.yaml.in/yaml` from v3 to [v4.0.0](https://github.com/yaml/go-yaml/releases/tag/v4.0.0). ([#7987](https://github.com/databricks/cli/pull/7987))


## Release v1.28.0 (2026-11-24)

### CLI

 * Retry transient errors in `fs` commands: `fs cp` to a UC Volume from another Volume or DBFS (files up to 8 MiB) on HTTP 503, DBFS uploads when the upload stream is lost, and stat, read and list on UC Volumes on HTTP 500. ([#7607](https://github.com/databricks/cli/pull/7607), [#7763](https://github.com/databricks/cli/pull/7763), [#7839](https://github.com/databricks/cli/pull/7839))
 * `databricks auth profiles --skip-validate` now omits the `Valid` column instead of reporting `NO` for every profile. ([#7638](https://github.com/databricks/cli/pull/7638))
 * Fix Ctrl-C taking about 10 seconds to stop `databricks aitools install`, `update` or `uninstall` while it runs a coding agent's CLI, and retry reading an agent's config on Windows while the agent rewrites it. ([#7832](https://github.com/databricks/cli/pull/7832), [#7870](https://github.com/databricks/cli/pull/7870))
 * Automatic installation of Databricks AI tools no longer asks in containers or installs for the first time without a terminal, no longer runs as root in another user's home, keeps newer skills you installed, no longer hints to install what it is about to install, and on Linux and macOS stops the calling script on Ctrl-C. ([#7828](https://github.com/databricks/cli/pull/7828), [#7834](https://github.com/databricks/cli/pull/7834), [#7874](https://github.com/databricks/cli/pull/7874), [#7888](https://github.com/databricks/cli/pull/7888), [#7890](https://github.com/databricks/cli/pull/7890), [#7901](https://github.com/databricks/cli/pull/7901))
 * Wait before retrying a failed automatic install of Databricks AI tools, starting at 5 minutes and doubling after each failure, so a skills source or coding agent CLI that stays broken no longer slows down each of the next commands. ([#7900](https://github.com/databricks/cli/pull/7900))
 * `databricks aitools install` now cancels the agent picker on Esc. ([#7721](https://github.com/databricks/cli/pull/7721))
 * `databricks aitools uninstall --skills` now fails when its value names no skill instead of removing every skill, and `aitools update` and `uninstall` no longer prompt when a coding agent runs them; with skills in both scopes they fail and ask for `--scope`. ([#7873](https://github.com/databricks/cli/pull/7873))
 * `databricks aitools install --skills-only` and `databricks aitools update` no longer mix skill files with the Databricks plugin: install skips agents that already have the plugin, and update no longer replaces skill files from a `--skills-only` install made with this release or later while the agent's CLI was on PATH. To keep skill files from an earlier `--skills-only` install, run `databricks aitools install --skills-only` again with the agent's CLI on PATH. ([#7831](https://github.com/databricks/cli/pull/7831), [#7903](https://github.com/databricks/cli/pull/7903))
 * `apps init` no longer suggests installing skills to Codex and Copilot users who installed the Databricks plugin with `databricks aitools install`. ([#7830](https://github.com/databricks/cli/pull/7830))
 * Fix `databricks auth login` failing with `data passed to Set was too big` on macOS and Windows for OAuth tokens too large for one keyring item. ([#7845](https://github.com/databricks/cli/pull/7845))
 * Fix the token storage mode (`auth_storage`) being read from the file named by `DATABRICKS_CONFIG_FILE` instead of the config file the profile was loaded from. ([#7733](https://github.com/databricks/cli/pull/7733))
 * `databricks auth login` no longer waits for the browser that the default opener starts to close before it continues. ([#7551](https://github.com/databricks/cli/pull/7551))
 * Allow `databricks auth docker configure` when several profiles match one workspace; the chosen profile is recorded for the registry and shown by `databricks auth docker host`. ([#7383](https://github.com/databricks/cli/pull/7383))
 * Show the HTTP status, error code and endpoint when an API error has no message, instead of a bare `Error: `, and the HTTP status and path for Files API errors that used to show an empty `databricks-api error:`. ([#7800](https://github.com/databricks/cli/pull/7800), [#7839](https://github.com/databricks/cli/pull/7839))
 * AI agents can now submit feedback without confirmation; `--yes`/`-y` is deprecated, and agents passing `--yes=false` now get an error. ([#7795](https://github.com/databricks/cli/pull/7795))
 * Log `/.well-known/databricks-config` fetch failures with a transient HTTP status (408, 429, or 5xx other than 501) at debug level instead of as a warning, like timeouts. ([#7912](https://github.com/databricks/cli/pull/7912))
 * Fix interactive list output sometimes dropping or reordering a page of rows. ([#7804](https://github.com/databricks/cli/pull/7804), [#7914](https://github.com/databricks/cli/pull/7914))
 * Allow `databricks sandbox forward` to forward remote ports below 10000. The sandbox refuses a few reserved platform ports with an error that names the port. ([#7861](https://github.com/databricks/cli/pull/7861))
 * Breaking: `databricks sandbox ssh` now uses local SSH keys and works with sandboxes created through the SDK or API; it no longer accepts `--port` and needs Python 3 and `openssh-server` in the sandbox. Add `databricks sandbox ssh-setup` to configure native SSH and SCP. ([#7588](https://github.com/databricks/cli/pull/7588), [#7589](https://github.com/databricks/cli/pull/7589), [#7590](https://github.com/databricks/cli/pull/7590))
 * `databricks ssh connect` to serverless CPU compute now defaults to environment version 5, so the first connection after upgrading starts a new server; pass `--environment-version 4` to keep the old one. ([#7847](https://github.com/databricks/cli/pull/7847))
 * `databricks ssh connect` now downloads the SSH server binaries from PyPI when GitHub is unreachable, using `PIP_INDEX_URL` or `index-url` from the per-user pip config over HTTPS only, and checks SHA-256 digests. ([#7852](https://github.com/databricks/cli/pull/7852))

### AI Runtime

 * Breaking: `compute.pool_id` is no longer accepted in AIR workload YAML; use `compute.accelerator_pool_id`. ([#7698](https://github.com/databricks/cli/pull/7698))
 * `databricks air convert-to-dabs` handles an existing output directory better: it gives the right guidance when the directory already holds the workload's bundle, `--force` no longer replaces a different bundle or an alternate root file, re-converting removes stale sidecars, and git-pinned code outside the bundle gets an `--output-dir` suggestion. ([#7835](https://github.com/databricks/cli/pull/7835), [#7853](https://github.com/databricks/cli/pull/7853), [#7857](https://github.com/databricks/cli/pull/7857), [#7866](https://github.com/databricks/cli/pull/7866))
 * `air list` and `air get` now find the AI Runtime task anywhere in a multi-task job; a job with several such tasks lists one row per task (so `run_id` is no longer unique in `air list -o json`), and both report `task_key` (`air get --task-key` selects one). `air list --all-status` now orders runs by submission time instead of by their latest attempt's start. ([#7632](https://github.com/databricks/cli/pull/7632))
 * Update fallback messages for pending AI Runtime runs when AIR does not report a status reason. ([#7899](https://github.com/databricks/cli/pull/7899))
 * `air run -o json` now reports config-validation errors as a JSON error envelope, with `UNAUTHENTICATED`, `INVALID_ARGS` or the new `PERMISSION_DENIED` code. ([#7864](https://github.com/databricks/cli/pull/7864))

### Bundles

 * Bundle commands no longer hang after a request timeout on a dead HTTP/2 connection. ([#7723](https://github.com/databricks/cli/pull/7723))
 * Fix a panic when the local Terraform state is removed after it is pulled and before it is migrated to the direct engine, for example by a concurrent `bundle deploy`. ([#7778](https://github.com/databricks/cli/pull/7778))
 * The direct deployment engine now uses a Lakebase or postgres catalog that a failed create request still created, instead of failing the deploy. ([#7801](https://github.com/databricks/cli/pull/7801))
 * `bundle deploy` and `bundle run` for apps now succeed when the app's compute is already active or starting, and deploy the app when the deployment triggered by start failed. ([#7709](https://github.com/databricks/cli/pull/7709), [#7780](https://github.com/databricks/cli/pull/7780))
 * Add `thumbnail_path` to the `apps` resource, so `bundle deploy` sets, updates and deletes the thumbnail shown for the app in the Apps UI. ([#7728](https://github.com/databricks/cli/pull/7728))
 * Fix bundle commands failing on a notebook or file path with a colon in its first segment, such as the default workspace notebook name `New Notebook 2026-10-28 12:17:43.ipynb`. ([#7851](https://github.com/databricks/cli/pull/7851))
 * `bundle run` and `pipelines run` now retry transient errors from the pipeline events and update status reads while waiting for an update. ([#7800](https://github.com/databricks/cli/pull/7800))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#7904](https://github.com/databricks/cli/pull/7904))
 * Update the Go SDK to [v0.203.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.203.0). ([#7869](https://github.com/databricks/cli/pull/7869), [#7906](https://github.com/databricks/cli/pull/7906))
 * Update `github.com/databricks/sdk-go/files` to [v0.9.0](https://github.com/databricks/sdk-go/blob/files/v0.9.0/files/CHANGELOG.md). ([#7889](https://github.com/databricks/cli/pull/7889))


## Release v1.27.0 (2026-11-19)

### Notable Changes

 * `databricks aitools install`, `update` and `uninstall` now exit with code 1 when they do nothing they were asked to. `install` fails when it sets up nothing: no coding agent is detected, every agent is skipped or fails to install, or no skill in the release can be installed (also with `--path`). `update` fails when every update or check it attempts fails, and `uninstall` when every removal it attempts fails. Scripts that ran these commands as a best-effort step and relied on exit code 0 should handle the new exit code. ([#7481](https://github.com/databricks/cli/pull/7481))
 * Add `file:<path>` selectors to `pipelines run` and pipeline `bundle run`. `--refresh` and `--full-refresh` now use space-separated lists, such as `--refresh "orders payments"`, instead of comma-separated lists. Single names containing spaces now require backticks, e.g. ``--refresh 'table:`order details`'``. ([#7184](https://github.com/databricks/cli/pull/7184))
 * The Databricks CLI is now available on PyPI as `databricks`: run it with `uvx databricks`, or install it with `uv tool install databricks`, `pipx install databricks` or `pip install databricks`. The package contains only the prebuilt CLI binary. Uninstall the legacy `databricks-cli` package first, since both install a `databricks` command. ([#7704](https://github.com/databricks/cli/pull/7704), [#7777](https://github.com/databricks/cli/pull/7777))

### CLI

 * Add `databricks sandbox fs` commands (`cp`, `ls`, `cat`, `mkdir`, `rm`) to transfer files between your local filesystem and sandboxes using `<sandbox-id>:/path`. ([#7372](https://github.com/databricks/cli/pull/7372))
 * `databricks fs` commands retry reads (stat, list, open) and deletes on DBFS and Volumes when the server returns a transient error or does not respond within the HTTP timeout. ([#7556](https://github.com/databricks/cli/pull/7556))
 * Retry UC Volumes file operations (`fs cp`, `fs ls`, `fs rm`, bundle uploads to Volumes) when the Files API returns HTTP 408, 429, 502, 503 or 504 (for example "AWS S3 is throttling requests"), or on a transient network error; this regressed in v1.10.0. ([#7559](https://github.com/databricks/cli/pull/7559))
 * Stop warning when the host metadata request (`/.well-known/databricks-config`) times out; the CLI already falls back to your config, and the message is still shown with `--debug`. ([#7752](https://github.com/databricks/cli/pull/7752))
 * Add `databricks aitools auto-install disable` and `enable` to turn off (or back on) the automatic installation of Databricks AI tools on CLI upgrades. A global-scope `databricks aitools uninstall` also turns it off. ([#7701](https://github.com/databricks/cli/pull/7701))
 * Stop printing the Databricks AI tooling install hint on `auth`, `configure`, `current-user me`, `version`, `help`, and shell-completion commands. ([#7452](https://github.com/databricks/cli/pull/7452))
 * When Codex, Cursor, GitHub Copilot CLI, OpenCode, Gemini CLI, Antigravity, Pi, Goose or Kiro run the CLI without Databricks skills installed for that agent, the CLI now prints a one-line hint to install them with `databricks aitools install --agents <agent> --scope global`, previously shown only to Claude Code. ([#7586](https://github.com/databricks/cli/pull/7586))
 * `databricks aitools install` now rejects an unknown `--agents` name before it shows the scope prompt, instead of after. ([#7469](https://github.com/databricks/cli/pull/7469))
 * `databricks aitools install` no longer asks "Proceed?" after the agent picker; the picker selection confirms the plan. The picker title now shows the install scope, its hint says Enter installs, `--skills-only` runs label plugin agents "skills" and pre-check every agent whose config dir exists, and the plan summary after it is reduced to the scope line. ([#7478](https://github.com/databricks/cli/pull/7478))
 * `databricks aitools install --output json` reports more specific `error_category` values: `SKILLS_FETCH_FAILED`, `RELEASE_LOOKUP_FAILED`, `RATE_LIMITED`, `MANIFEST_INVALID`, `STATE_INVALID` and `PLUGIN_CLI_TIMEOUT`. A coding agent CLI that does not answer in time is now reported as `timed out after <duration>`, followed by any stderr it wrote before it was stopped. ([#7475](https://github.com/databricks/cli/pull/7475))
 * `databricks aitools install` no longer prompts when a coding agent runs it, even in a pseudo-terminal; it uses the non-interactive defaults instead and prints a note saying so. ([#7477](https://github.com/databricks/cli/pull/7477))
 * `databricks aitools install` now prints the directory it installed skills into (for example `Installed 1 skill in ~/.databricks/aitools/skills.`), so agents can open the installed `SKILL.md` files without searching for them. ([#7668](https://github.com/databricks/cli/pull/7668))
 * `databricks aitools install` now ends a failed install with a step to recover, in the text output and in a new `recovery` field of `--output json`. ([#7480](https://github.com/databricks/cli/pull/7480))
 * `databricks aitools install` now installs plugins for the other coding agents even when installing skill files fails. ([#7479](https://github.com/databricks/cli/pull/7479))
 * `databricks aitools install` now installs skill files for a detected coding agent whose CLI is not on PATH (for example a Claude Code desktop or IDE install), unless it already has the plugin, says how to switch to the plugin later, and warns when the current project also has the plugin. `databricks aitools update` no longer tries to install the plugin for such an agent, and no longer writes skill files next to a plugin that such an agent already has. ([#7482](https://github.com/databricks/cli/pull/7482))
 * Fix `databricks aitools install` waiting a long time on an unreachable or slow workspace while it resolves authentication for telemetry; that wait is now limited to a few seconds. ([#7468](https://github.com/databricks/cli/pull/7468))
 * `databricks aitools install`, `update` and `list` now refuse a skills manifest that names a skill or file outside the skills directory, before writing any skill files. A skill whose name or file paths are not portable is skipped with a warning, and `update` keeps its installed copy. ([#7722](https://github.com/databricks/cli/pull/7722))
 * `databricks aitools install` and `databricks aitools update` refresh only the marketplace the Databricks plugin is listed in, so another unreachable marketplace no longer blocks them. When that refresh fails, both commands warn, install or update the plugin from the local copy of the marketplace, and record the plugin version as unknown. ([#7473](https://github.com/databricks/cli/pull/7473))
 * `databricks aitools install` and `databricks aitools update` now wait up to 20 seconds instead of 5 for a coding agent's CLI to answer the plugin capability check, so a slow first start is less likely to report the agent as unavailable. ([#7472](https://github.com/databricks/cli/pull/7472))
 * `databricks aitools install` no longer fails a plugin-only install when the lookup of the latest skills release on GitHub fails or is rate-limited. The plugin is installed and its version is recorded as unknown. ([#7474](https://github.com/databricks/cli/pull/7474))
 * `databricks aitools` commands now send usage telemetry, and the CLI records when it recommends installing Databricks AI tools. When the configured workspace is slow or unreachable, `aitools install`, `update` and `uninstall` can take up to about 6 seconds longer, and `list`, `version` and runs that stop early up to about 3 seconds. Set `DATABRICKS_CLI_DISABLE_TELEMETRY=1` to opt out. ([#7467](https://github.com/databricks/cli/pull/7467), [#7469](https://github.com/databricks/cli/pull/7469), [#7470](https://github.com/databricks/cli/pull/7470))
 * `databricks aitools install` and `databricks aitools update` now report a coding agent CLI shim (`.cmd` or `.bat`) on Windows that prints its plugin help and then exits with an error as `shim-exited-with-error`, with the command to run to see the error, instead of reporting the CLI as not on PATH. ([#7476](https://github.com/databricks/cli/pull/7476))
 * `apps init` no longer suggests installing skills when every detected coding agent already has the Databricks plugin. ([#7467](https://github.com/databricks/cli/pull/7467))
 * `databricks auth login` now gives up on the optional workspace lookup after about 5 seconds instead of retrying for about 5 minutes, and explains the fallback to the manual workspace ID prompt. ([#7522](https://github.com/databricks/cli/pull/7522))
 * Throttle Claude Code's native plugin install hint separately from the text hint: it prints at most once per 10 minutes per session, so the install dialog still comes up when a subagent, a hook, or a command outside a Claude Code subprocess runs the session's first `databricks` command. ([#7692](https://github.com/databricks/cli/pull/7692))
 * Print Claude Code's native plugin install hint alongside the text hint, so Claude Code offers a one-click install of the Databricks plugin. Claude Code now counts as having the tooling only when it loads it: skills only in `~/.databricks/aitools/skills` don't count, and a project- or local-scope plugin counts only when the CLI runs inside that project. `auth token`, `auth docker token` and CLI subprocesses no longer print install hints. ([#7585](https://github.com/databricks/cli/pull/7585))
 * Interactive prompts and pagers now work in Git for Windows' bash and other MSYS2 shells when they run under ConPTY (the default since Git for Windows 2.47) or directly in a Windows console. ([#7699](https://github.com/databricks/cli/pull/7699))
 * Add the `databricks feedback` command to send feedback about the CLI to Databricks. ([#7724](https://github.com/databricks/cli/pull/7724))
 * Fix shell completion in `databricks fs` commands for local paths typed with a leading `./` or repeated separators, which previously offered no suggestions. ([#7679](https://github.com/databricks/cli/pull/7679))
 * Fix a panic in `databricks labs` commands when a non-string SDK setting such as `DATABRICKS_DEBUG_HEADERS` or `DATABRICKS_RATE_LIMIT` is set in the environment. ([#7673](https://github.com/databricks/cli/pull/7673))
 * Fix a panic in `databricks labs install` for projects whose `labs.yml` has no `install` section. ([#7673](https://github.com/databricks/cli/pull/7673))
 * `NO_COLOR` no longer disables prompts, spinners or the list pager; they run without color. ([#7700](https://github.com/databricks/cli/pull/7700))
 * Add the Beta `databricks pipelines test` command, which runs the tests of a pipeline, and the `testing` property of pipelines in bundles. ([#7429](https://github.com/databricks/cli/pull/7429))
 * Add `databricks sandbox forward`, which serves an app running in a sandbox at a local URL. ([#7395](https://github.com/databricks/cli/pull/7395))
 * Bound the whole telemetry upload at exit, including config resolution and authentication, by its timeout, so a stalled auth or telemetry endpoint no longer keeps a command from exiting. ([#7467](https://github.com/databricks/cli/pull/7467))
 * `databricks version --check` now suggests `databricks aitools install` on stderr when a coding agent is detected without the Databricks plugin or skills. ([#7471](https://github.com/databricks/cli/pull/7471))

### AI Runtime

 * `air get -o json` now reports `PENDING` while the run waits for compute, matching `air list`, and includes the run's `status_message`. ([#7455](https://github.com/databricks/cli/pull/7455))
 * Wrap long failure reasons and log lines in the `air list` info and logs panes, keep the MLflow link (labeled with its retry) when a run's last retry failed before starting, and point `air logs` at earlier retries when the last one has no logs. ([#7456](https://github.com/databricks/cli/pull/7456))
 * `databricks air logs --node` now reports an out-of-range node index when it can determine the run's node count, instead of looking like a successful run with no logs. ([#7516](https://github.com/databricks/cli/pull/7516))
 * Add experiment, duration, accelerator, and dashboard metadata to `air list --output json`. For retried runs, `started_at` now reports the latest attempt, matching `air get`. ([#7568](https://github.com/databricks/cli/pull/7568))
 * `air list` shortens MLflow run names and unnamed-run IDs by keeping their end behind a leading `…`, and its columns no longer overflow on wide (for example CJK) text; `air get` shows an unnamed run's full MLflow run ID. ([#7582](https://github.com/databricks/cli/pull/7582))
 * Shrink the Experiment and User columns of the interactive `air list` table to fit the terminal width, keeping the end of a shortened experiment name. ([#7583](https://github.com/databricks/cli/pull/7583))
 * Show the experiment, accelerators and configuration in the `air list` info pane for runs where it showed `N/A`. ([#7587](https://github.com/databricks/cli/pull/7587))
 * Strip terminal control characters from the MLflow run, experiment and user names shown by `air list` and `air get`, so a run name cannot clear or retitle the terminal of whoever lists it. ([#7601](https://github.com/databricks/cli/pull/7601))
 * `air logs`, `air get`, and `air run --watch` no longer make an extra credential-check request before fetching the run, and `air get` reuses the configured workspace ID instead of looking it up. ([#7613](https://github.com/databricks/cli/pull/7613))
 * `air list` no longer waits on extra current-user requests before listing runs, which makes the default list about 150ms faster. ([#7615](https://github.com/databricks/cli/pull/7615))
 * `air list --all-status` requests larger index pages, so it makes far fewer round trips once the server supports `page_size`. ([#7616](https://github.com/databricks/cli/pull/7616))
 * Fit the interactive `air list` table to narrow terminals: when the Experiment and User columns are at their floors, shorten Started to `MM-DD HH:MM` and size the MLflow column to its labels, then hide Accelerators, User, MLflow and Progress in that order, naming the hidden columns in the hint line. ([#7629](https://github.com/databricks/cli/pull/7629))
 * `air get -o json` now includes `mlflow_run_id` and `mlflow_experiment_id`, so a run can be handed to MLflow-based steps without parsing `mlflow_url`. They identify the MLflow run `mlflow_url` links to, including one from an earlier retry that `mlflow_retry` names. ([#7636](https://github.com/databricks/cli/pull/7636))
 * `air get` and the `air list` info pane now show the environment of runs on the Databricks AI environment (`databricks_ai_v*`) instead of `N/A`. ([#7637](https://github.com/databricks/cli/pull/7637))
 * `air run` now rejects a `code_source.include_paths` path that selects no files instead of uploading a snapshot without it; glob patterns and pathspec magic are left to git. ([#7643](https://github.com/databricks/cli/pull/7643))
 * `air convert-to-dabs` now suggests the `--output-dir` that converts a working-tree workload whose `code_source.root_path` is outside the bundle directory, instead of suggesting `sync.paths`. ([#7644](https://github.com/databricks/cli/pull/7644))
 * `air run` now lists a `code_source.root_path` outside a git repository relative to `root_path`, so running from a subdirectory of `root_path` no longer uploads an empty or partial snapshot. ([#7646](https://github.com/databricks/cli/pull/7646))
 * `air list --all-status` now fills `--limit` past purged or inaccessible indexed runs. ([#7743](https://github.com/databricks/cli/pull/7743))
 * `air run` now warns about missing PyTorch when a pinned snapshot's `include_paths` selects a Python file. ([#7744](https://github.com/databricks/cli/pull/7744))
 * `air cancel JOB_RUN_ID` now rejects run IDs that are not AI Runtime runs instead of cancelling unrelated Jobs runs. In `-o json` output, the `failed[].error` text for a run that does not exist or that you cannot view now starts with `failed to get run <id>:` instead of the cancel API error. ([#7569](https://github.com/databricks/cli/pull/7569))
 * `air get -o json` now reports `mlflow_retry` when the MLflow link comes from an earlier retry because the run's last retry never reached MLflow. ([#7620](https://github.com/databricks/cli/pull/7620))
 * `databricks air run --help` now shows how to install the databricks-ai-runtime coding agent skill. ([#7652](https://github.com/databricks/cli/pull/7652))
 * `air run --watch -o json` now reports each lifecycle `STATUS` transition once and never reports a non-terminal state after the run has ended, including when logs are served from MLflow artifacts. ([#7621](https://github.com/databricks/cli/pull/7621))
 * `air convert-to-dabs` now explains the `--output-dir` workaround when `code_source.root_path` resolves to the bundle root, and notes when the generated job carries the default `max_retries`. ([#7579](https://github.com/databricks/cli/pull/7579))
 * `air run` now refuses to upload a `code_source` snapshot that selects no files (for example when `root_path` is git-ignored) and explains the cause, and `--dry-run` runs the snapshot file selection and reports the file count. ([#7570](https://github.com/databricks/cli/pull/7570))
 * Repeat the Jobs run link after live log streaming ends. ([#7571](https://github.com/databricks/cli/pull/7571))
 * `air get -o json` includes run details including flat `accelerator_type` and `num_accelerators`. Use `--include-config` to include stored config, which may contain plaintext `env_variables` and parameters; downloads over 1 MiB are omitted, and config-dependent `max_retries` is otherwise null. ([#7624](https://github.com/databricks/cli/pull/7624))
 * `air get` and the `air list` info pane no longer show `Max Retries 0` when the Jobs API leaves the task's retry limit out. For a run submitted with `air run`, the limit now comes from the run's uploaded config, shown as `3 (CLI default)` when the config doesn't set `max_retries`; it shows `N/A` when the limit can't be known (job runs, multi-container runs, legacy runs with no explicit value, or an unreadable config). ([#7623](https://github.com/databricks/cli/pull/7623))
 * Reorganize `databricks air` help: subcommands are grouped by task, `air run` has examples, and YAML fields are listed under headings, with pool fields marked optional and `command`, `compute.num_accelerators`, and `compute.accelerator_type` correctly marked required. ([#7512](https://github.com/databricks/cli/pull/7512))
 * `air run -h config` now lists the environment variables AI Runtime sets on every node (such as `MLFLOW_RUN_ID` and `CODE_SOURCE_PATH`), and `air logs --help` notes that `--download-to` cannot be combined with `--tail` or `--minutes`. ([#7655](https://github.com/databricks/cli/pull/7655))
 * Support full workspace accelerator types in `air list` filters while preserving family matching, and reject invalid filter values. ([#7515](https://github.com/databricks/cli/pull/7515))
 * `databricks air list --all-status` now warns when the AI Runtime run index is unavailable and it falls back to scanning Jobs runs. That fallback scan is capped at 250 runs, and a stuck index request fails after 15 seconds instead of retrying for minutes. `--all-status --filter user=<your email>` now uses the run index instead of scanning the workspace's full run history. ([#7619](https://github.com/databricks/cli/pull/7619))
 * Return structured JSON errors for invalid `air list --filter` values when `-o json` is used. ([#7612](https://github.com/databricks/cli/pull/7612))
 * `air list --all-status` no longer fails when a listed run has been purged. ([#7523](https://github.com/databricks/cli/pull/7523))
 * **Behavior change:** `databricks air logs` now prints the logs available now and exits, also for an active run, matching `kubectl logs`, `docker logs` and `databricks apps logs`. Pass `--follow` (`-f`) to stream new lines until the run completes; `--tail N --follow` prints the last N lines first. `databricks air run --watch` still submits and streams. ([#7658](https://github.com/databricks/cli/pull/7658))
 * `databricks air logs -o json` and `databricks air run --watch -o json` now emit a `WAITING` event, for example `{"type":"WAITING","message":"Waiting for accelerator compute capacity..."}`, when the reported waiting status changes. ([#7695](https://github.com/databricks/cli/pull/7695))
 * `databricks air logs` on a run that ended in the last two minutes now waits for the log index to settle before printing, instead of sometimes dropping lines that were indexed late. ([#7663](https://github.com/databricks/cli/pull/7663))
 * `air logs` and `air run --watch` now print the waiting status (for example `Waiting for accelerator compute capacity...`) as a line on stderr when stderr is not a terminal, instead of printing nothing until the run produces logs. ([#7657](https://github.com/databricks/cli/pull/7657))
 * Route AIR log links to the MLflow Logs page instead of the hidden artifact path. ([#7491](https://github.com/databricks/cli/pull/7491))
 * Invalid `compute.accelerator_type` errors and `air run -h config.compute` no longer list the CLI's built-in accelerator types, which could differ from the workspace's. ([#7520](https://github.com/databricks/cli/pull/7520))
 * `databricks air --help` now notes that GPU pools are not required to run workloads. ([#7581](https://github.com/databricks/cli/pull/7581))
 * `air run` now prints the job run URL with the `?o=<workspace-id>` suffix, matching `air get` and `air list`; `dashboard_url` in `air run -o json` and the `--watch` events gains it too. When `air list` cannot resolve the workspace ID, its links now omit `?o=` instead of ending in `?o=0`. ([#7573](https://github.com/databricks/cli/pull/7573))
 * `databricks air run` now reports an unknown workload YAML key by its field path, suggests the closest valid field, and points to `-h config` instead of naming an internal Go type. ([#7574](https://github.com/databricks/cli/pull/7574))
 * `air run` (including `--dry-run`) now warns before submitting when the `code_source` imports `torch` but PyTorch is not declared: the environment is the Standard environment (version 5 or later) with no `torch` dependency, so the run may fail after it waits for a GPU. ([#7656](https://github.com/databricks/cli/pull/7656))

### Bundles

 * Add `isolation_mode` to the `catalogs` resource, so a catalog can be deployed as `OPEN` or `ISOLATED`. ([#7463](https://github.com/databricks/cli/pull/7463))
 * `bundle validate` no longer warns when resource permissions and top-level or target permissions name the same principal. ([#7291](https://github.com/databricks/cli/pull/7291))
 * Retry bundle file uploads, reads and deletes when the server does not respond within the HTTP timeout ("request timed out after ... of inactivity"). ([#7521](https://github.com/databricks/cli/pull/7521))
 * Show how to recover when `bundle deploy` fails because an app's service principal does not exist or was deleted. ([#7533](https://github.com/databricks/cli/pull/7533))
 * Retry transient server errors when creating Lakebase (`postgres_*`) resources in the direct deployment engine. ([#7557](https://github.com/databricks/cli/pull/7557))
 * Fix `bundle plan` reporting the `spark_conf` and `custom_tags` the backend derives from `is_single_node: true` as drift on clusters. ([#7577](https://github.com/databricks/cli/pull/7577))
 * Stop planning a spurious update for Lakeflow Connect pipelines whose `ingestion_definition.data_staging_options` is filled in by the backend. ([#7603](https://github.com/databricks/cli/pull/7603))
 * Retry the root path check in `bundle destroy` on transient errors, so a dropped connection no longer fails the destroy. ([#7597](https://github.com/databricks/cli/pull/7597))
 * Use the Lakebase branch when its create request times out but the branch was created, instead of failing the deploy, in the direct deployment engine. ([#7602](https://github.com/databricks/cli/pull/7602))
 * Retry transient server errors when deleting resources in the direct deployment engine. ([#7708](https://github.com/databricks/cli/pull/7708))
 * Use the Lakebase project when its create request times out but the project was created, instead of failing the deploy with "already exists", in the direct deployment engine. ([#7747](https://github.com/databricks/cli/pull/7747))
 * Use the feature, model serving endpoint or dashboard that a create request created despite timing out, instead of failing the deploy, in the direct deployment engine. ([#7757](https://github.com/databricks/cli/pull/7757))
 * Use the Lakebase role when its create request fails with a transient error but the role was created, instead of failing the deploy, in the direct deployment engine. ([#7767](https://github.com/databricks/cli/pull/7767))
 * Use the MCP service, model service or model provider service that a create request created despite failing with a timeout, a 499 or a reset stream, instead of failing the deploy, in the direct deployment engine. Create recovery for features, serving endpoints and dashboards now also covers 499 and reset streams. ([#7782](https://github.com/databricks/cli/pull/7782))
 * Retry app updates and deletes in the direct deployment engine when they fail with 400 BAD_REQUEST because the app compute is `UPDATING`, after waiting for the compute to settle. ([#7606](https://github.com/databricks/cli/pull/7606))
 * Enable drift detection for `source_code_path` and `git_source` on apps. ([#6399](https://github.com/databricks/cli/pull/6399))
 * `bundle destroy` and `bundle deploy` no longer fail with "internal error, missing in state" when the state holds an empty-ID entry left by an interrupted recreate in an older CLI. ([#7676](https://github.com/databricks/cli/pull/7676))
 * Fix a feature whose `full_name` contains uppercase letters being recreated on every deploy. ([#7398](https://github.com/databricks/cli/pull/7398))
 * Fix `bundle deployment bind` (and `bundle generate --bind`) failing with `no such node "resources.internal_immutable_snapshots.immutable"` when `workspace.sync_mode` is `immutable`, as reported in [#7306](https://github.com/databricks/cli/issues/7306). ([#7329](https://github.com/databricks/cli/pull/7329))
 * Retry creating the deployment lock (without `--force-lock`) when the request fails with a transient server error, times out ("request timed out after ... of inactivity") or loses its connection ("unexpected EOF"). ([#7594](https://github.com/databricks/cli/pull/7594))
 * Fix a materialization set member whose `feature_name` contains uppercase letters failing to deploy, or recreating the set on every deploy. ([#7398](https://github.com/databricks/cli/pull/7398))
 * Delete the old resource when its name follows a renamed schema. ([#7718](https://github.com/databricks/cli/pull/7718))
 * Fix `pipelines dry-run` starting a real run when given a job KEY, and a crash in its shell completion. ([#7672](https://github.com/databricks/cli/pull/7672))
 * Rename schemas in place; schemas and volumes follow a renamed catalog or schema. ([#7343](https://github.com/databricks/cli/pull/7343))
 * Fix a panic when validating or deploying jobs with local libraries and serverless job clusters. ([#7725](https://github.com/databricks/cli/pull/7725))
 * Fix `tgz` artifacts with `git` set producing an empty tarball or failing when the bundle is in a subdirectory of the git repository. ([#7674](https://github.com/databricks/cli/pull/7674))
 * Apply `presets.trigger_pause_status` and the development mode pause default to `triggers[]` entries on jobs. ([#7450](https://github.com/databricks/cli/pull/7450))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#7750](https://github.com/databricks/cli/pull/7750))
 * Update the Go SDK to [v0.198.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.198.0). ([#7530](https://github.com/databricks/cli/pull/7530))
 * Update the Go SDK to [v0.199.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.199.0). ([#7584](https://github.com/databricks/cli/pull/7584))
 * Update the Go SDK to [v0.200.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.200.0). ([#7653](https://github.com/databricks/cli/pull/7653))
 * Update the Go SDK to [v0.201.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.201.0). ([#7769](https://github.com/databricks/cli/pull/7769))


## Release v1.26.0 (2026-11-11)

### AI Runtime

 * `air run` reuses its existing workspace connection for config validation instead of opening a second one, which saves a TCP and TLS handshake per submission. ([#7210](https://github.com/databricks/cli/pull/7210))
 * Speed up `databricks air run` for git-pinned `code_source` snapshots by compressing the archive in parallel, which substantially shortens packaging on large repositories. ([#7402](https://github.com/databricks/cli/pull/7402))
 * Point the `air run -h config` agent-skill hint at the stable `databricks-ai-runtime` skill. ([#7454](https://github.com/databricks/cli/pull/7454))

### Bundles

 * Add `DATABRICKS_BUNDLE_INIT_WORKSPACE_HOST_PROFILE`, which names a profile whose host the `workspace_host` template helper returns instead of the selected profile's host. The profile must have the selected profile's workspace ID. ([#7410](https://github.com/databricks/cli/pull/7410))
 * Fixed an explicit `false` on optional boolean fields (`variables.*.sensitive`, `artifacts.*.dynamic_version`, `bundle.deployment.lock.force`, `workspace.azure_use_msi`, `replace_existing` on postgres endpoints, databases and roles, and the `experimental.*` flags) being dropped, which hid it from `bundle validate -o json` and kept a target from overriding `true` with it. ([#7412](https://github.com/databricks/cli/pull/7412))
 * Stop sending `compute_size` in the app update mask when the bundle does not declare it, so a deploy no longer resets a manually resized app to the default size. ([#7461](https://github.com/databricks/cli/pull/7461))
 * `lifecycle.depends_on` can now target the grants or permissions of a resource, as `schemas.foo.grants`. ([#7435](https://github.com/databricks/cli/pull/7435))
 * Add support for the `feature_specs` resource type, including UC grants on a feature spec. ([#7364](https://github.com/databricks/cli/pull/7364))

### Dependency Updates

 * Update the Go SDK to [v0.197.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.197.0). ([#7457](https://github.com/databricks/cli/pull/7457))
 * Bump Go toolchain to 1.27.4. ([#7458](https://github.com/databricks/cli/pull/7458))


## Release v1.25.0 (2026-11-09)

### CLI

 * `databricks aitools install --output json` now reports a more specific `error_category` (`MANIFEST_NOT_FOUND`, `PERMISSION_DENIED`, `FILESYSTEM`) for some failures it reported as `UNCATEGORIZED`. ([#7380](https://github.com/databricks/cli/pull/7380))
 * Suggest `databricks auth logout --profile <profile-name> --delete` when multiple profiles match the same workspace in `databricks auth docker` commands. ([#7363](https://github.com/databricks/cli/pull/7363))
 * Fix `%pip` in Jupyter notebooks opened over `databricks ssh connect` on serverless environment versions 5 and 6 and on dedicated clusters running recent Databricks Runtime versions, which fell back to the stock IPython magic instead of the Databricks one. ([#7263](https://github.com/databricks/cli/pull/7263))

### AI Runtime

 * `databricks air run` now validates the config server-side while it uploads the run artifacts, instead of before, which shortens submission. ([#7368](https://github.com/databricks/cli/pull/7368))
 * Remove `CRITICAL` as a valid `compute.priority_class` value; the AI Runtime API no longer accepts it. ([#7371](https://github.com/databricks/cli/pull/7371))

### Bundles

 * Built-in templates add the workspace ID to `workspace.host` (`?w=<id>`) when the profile or an environment variable sets it, so generated bundles select the right workspace on hosts shared by several workspaces. Welcome messages show the same URL, and `dbt-sql` also adds `?o=<id>` to the HTTP path it suggests for `dbt init`. ([#7350](https://github.com/databricks/cli/pull/7350))
 * Fix grants of a renamed or recreated catalog, schema, volume or other UC resource staying recorded under the old name, which made the next `bundle plan` propose to apply them again. ([#7345](https://github.com/databricks/cli/pull/7345))
 * Fix permissions of a recreated pipeline, app, dashboard, model serving endpoint or other resource staying recorded under the old ID, which made every later `bundle plan` propose to apply them again. ([#7361](https://github.com/databricks/cli/pull/7361))
 * Add the `postgres_data_apis` resource (Private Preview) for enabling and configuring the Data API of a Lakebase Postgres database. ([#7160](https://github.com/databricks/cli/pull/7160))
 * Fixes [#4012](https://github.com/databricks/cli/issues/4012): registered model `aliases` are now set in Unity Catalog on deploy instead of being silently ignored. A model without an `aliases` section keeps the aliases set outside the bundle (for example by MLflow), and `aliases: []` removes them. ([#7163](https://github.com/databricks/cli/pull/7163))
 * Include variable declarations and the source of each resolved value in the `--include-locations` output of `bundle validate` and `bundle summary`. ([#7351](https://github.com/databricks/cli/pull/7351))
 * Add `.workspace.URLID` to bundle templates: the workspace ID that `.workspace.URL` adds, or empty, so templates can use it without failing when the ID is unknown. ([#7388](https://github.com/databricks/cli/pull/7388))
 * Expose the workspace of the selected profile to bundle templates as `.workspace`, with `Hostname`, `ID`, and `URL`, so templates can address a workspace on a host shared by several workspaces. A template input named `workspace` takes precedence. ([#7349](https://github.com/databricks/cli/pull/7349))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#7394](https://github.com/databricks/cli/pull/7394))
 * Upgrade `github.com/mattn/go-runewidth` to v0.0.31, which removes ~30ms of startup time from every command. ([#7391](https://github.com/databricks/cli/pull/7391))
 * Update the Go SDK to [v0.194.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.194.0). ([#7371](https://github.com/databricks/cli/pull/7371))
 * Update the Go SDK to [v0.195.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.195.0). ([#7384](https://github.com/databricks/cli/pull/7384))


## Release v1.24.0 (2026-11-04)

### Notable Changes

 * A variable used as the value of a secret is now sensitive: referencing it from any other field, such as a job parameter or a secret's `comment`, is an error because the value would be used in plain text. Mark other secret-holding variables with `sensitive: true` to get the same protection. ([#7288](https://github.com/databricks/cli/pull/7288))

### CLI

 * Fix `databricks auth login` and `databricks configure` overwriting the parent profile's host and token when saving a profile with a dotted name such as `team.prod` next to an existing `[team]`. ([#7266](https://github.com/databricks/cli/pull/7266))
 * `databricks auth login` and `databricks auth token` now reject the name of an existing profile after "Create a new profile" instead of logging in to that profile. ([#7196](https://github.com/databricks/cli/pull/7196))
 * `databricks auth login` and `databricks auth token` now reject a host that is not a URL with a hostname, such as `/`, `?o=123` or `https://`, instead of falling back to `DATABRICKS_HOST` or failing later. An empty host after "Enter a host URL manually" in the login profile picker no longer starts discovery login. ([#7195](https://github.com/databricks/cli/pull/7195))
 * Prompts that validate their input, such as the `databricks configure` host prompt, no longer open with a red cross before anything is typed. ([#7314](https://github.com/databricks/cli/pull/7314))
 * `databricks ssh connect` now documents `--environment-version` for choosing the serverless environment version, starts a separate default-named server for each version, and rejects the flag together with `--cluster`. Default connection names also include the environment version in their hash, so the default name when `--environment-version` is not specified changes with this release. Configuration associated with the old connection name (secret scope, SSH keys and known hosts in your local `.databricks` folder) will no longer be used and can be safely removed. ([#7310](https://github.com/databricks/cli/pull/7310))

### AI Runtime

 * Show workspace-supported accelerator types in `databricks air run -h config.compute.accelerator_type`. ([#7275](https://github.com/databricks/cli/pull/7275))
 * `air list` now reports `No active runs found.` for an empty active-only result. ([#7276](https://github.com/databricks/cli/pull/7276))
 * Stop printing a retry notice on every `air run --watch`; retries are still reported when they happen. ([#7270](https://github.com/databricks/cli/pull/7270))

### Bundles

 * Fix `bundle plan` reporting an update to an app's `config.env` values on every run, which also redeployed the app on every `bundle deploy`. The Apps API returns environment variable names only, so `value` and `value_from` are no longer compared against the remote deployment. ([#7326](https://github.com/databricks/cli/pull/7326))
 * Add the `data_quality_monitors` resource for data quality monitors on Unity Catalog schemas and tables (direct engine only). ([#7094](https://github.com/databricks/cli/pull/7094))
 * `bundle deploy` now asks for confirmation before recreating or deleting a Feature View, and `bundle deploy` and `bundle destroy` warn that FeatureSpecs using a Feature View are not checked. ([#7164](https://github.com/databricks/cli/pull/7164))
 * Accept grant `privileges` values that the SDK enum does not list yet: `bundle validate` no longer warns (or errors under `--strict`) on them, and the PyDABs `Privilege` enum accepts unknown strings instead of raising. The JSON schema and PyDABs still advertise the known values for completion. ([#7315](https://github.com/databricks/cli/pull/7315))
 * Add the `materialization_sets` resource, which materializes Feature Store Feature Views to offline and online stores. ([#7164](https://github.com/databricks/cli/pull/7164))
 * Detect notebooks with the same rule as the workspace: a `.py`, `.sql`, `.scala` or `.r` file is a notebook when its first line contains `Databricks notebook source`, for example after a byte order mark. Previously such a file was tracked as a plain file, so removing it locally left the remote notebook behind. ([#7290](https://github.com/databricks/cli/pull/7290))
 * Add `sensitive: true` for bundle variables. A variable used as the value of a secret is sensitive by default. `bundle validate -o json` redacts only sensitive variables instead of every string variable, and a sensitive variable can only be referenced from a sensitive resource field (such as a secret's `value`) or from another sensitive variable. ([#7288](https://github.com/databricks/cli/pull/7288))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#7305](https://github.com/databricks/cli/pull/7305))
 * Bump dependencies with known vulnerabilities. ([#7327](https://github.com/databricks/cli/pull/7327))
 * Update the Go SDK to [v0.191.1](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.191.1). ([#7277](https://github.com/databricks/cli/pull/7277))
 * Update the Go SDK to [v0.193.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.193.0). ([#7303](https://github.com/databricks/cli/pull/7303))


## Release v1.23.0 (2026-10-29)

### CLI

 * Fix GitHub API rate limit errors in `aitools list` and plugin installs by pinning skills to `0.2.32`. ([#7159](https://github.com/databricks/cli/pull/7159))
 * `databricks ssh connect` now makes `claude` and `codex` available on dedicated clusters. ([#7190](https://github.com/databricks/cli/pull/7190))
 * `databricks ssh connect` on serverless now makes `claude` and `codex` available in IDE sessions (`--ide`) and to non-interactive commands (e.g. `databricks ssh connect -- 'claude -p "..."'`). ([#7123](https://github.com/databricks/cli/pull/7123))

### AI Runtime

 * Add workload support for the GPU_1xRTX6000 accelerator type in enabled workspaces. ([#7214](https://github.com/databricks/cli/pull/7214))
 * Show only the accelerator types available in the current workspace in `databricks air run -h config.compute`. ([#6993](https://github.com/databricks/cli/pull/6993))

### Bundles

 * Fixed `bundle validate` failing with "expected a map to index" when a job `schedule`, `trigger` or `continuous` is a reference to a whole block, such as `${resources.jobs.base.schedule}`. ([#7225](https://github.com/databricks/cli/pull/7225))
 * Added `lifecycle.depends_on` to order resources without referencing their fields. ([#7120](https://github.com/databricks/cli/pull/7120))
 * Immutable-folder deploys now refuse to deploy onto a snapshot that was modified outside the bundle (break glass); `bundle deploy --force` moves the deployment to a fresh snapshot. ([#6774](https://github.com/databricks/cli/pull/6774))
 * Fix `--include-locations` failing when a resource is missing a required field. ([#7185](https://github.com/databricks/cli/pull/7185))
 * Removed spurious "required field is not set" warnings for a field whose value is a reference to a whole block, such as `schedule: ${resources.jobs.base.schedule}`. ([#7226](https://github.com/databricks/cli/pull/7226))
 * Revert bundle file uploads to the legacy `/workspace-files/import-file` endpoint, rolling back [#6149](https://github.com/databricks/cli/pull/6149) and [#7034](https://github.com/databricks/cli/pull/7034) released in [v1.21.0](https://github.com/databricks/cli/releases/tag/v1.21.0). This fixes notebooks being uploaded as plain files and deployments failing (for example SQL notebooks in [#7216](https://github.com/databricks/cli/issues/7216)). A remote file or notebook whose type differs from the local one is now deleted and replaced instead of blocking the deploy. ([#7218](https://github.com/databricks/cli/pull/7218))
 * Support selecting resources for deletion with `bundle deploy --select`. ([#7023](https://github.com/databricks/cli/pull/7023))
 * Add the `workspace.sync_mode` setting with the values `overwrite` (default), `in-place`, and `immutable`. It replaces `presets.source_linked_deployment` (use `in-place`) and `experimental.immutable_folder` (use `immutable`), which are now deprecated and emit a warning. ([#7183](https://github.com/databricks/cli/pull/7183))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#7213](https://github.com/databricks/cli/pull/7213))
 * Update the Go SDK to [v0.190.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.190.0). ([#7155](https://github.com/databricks/cli/pull/7155))
 * Update the Go SDK to [v0.191.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.191.0). ([#7211](https://github.com/databricks/cli/pull/7211))
 * Bump Node.js downloaded by the `ssh` agent shim from v24.21.0 to v24.22.2. ([#7246](https://github.com/databricks/cli/pull/7246))


## Release v1.22.1 (2026-10-22)

### CLI

 * Fix GitHub API rate limit errors in `aitools list` and plugin installs by pinning skills to `0.2.32`. ([#7159](https://github.com/databricks/cli/pull/7159))

## Release v1.22.0 (2026-10-22)

### CLI

 * Fix `databricks aitools install` overwriting newer raw skills with an older pinned release. CLI 1.22.0 and newer now install the latest published skills and prevent automatic downgrades. ([#7069](https://github.com/databricks/cli/pull/7069))
 * Fix `auth login --timeout` not applying to the browser login, which waited for the OAuth redirect indefinitely. ([#7103](https://github.com/databricks/cli/pull/7103))
 * Remove the 50-workspace limit in `auth login` and support searching workspaces by name or ID. ([#7071](https://github.com/databricks/cli/pull/7071))
 * `databricks ssh connect` now fails right away with the workspace's reason when port forwarding to serverless compute is disabled, instead of waiting out the server start timeout. ([#7057](https://github.com/databricks/cli/pull/7057))

### AI Runtime

 * `air run` now spends less time before submitting: it fetches only the user name from SCIM. ([#7153](https://github.com/databricks/cli/pull/7153))
 * Align multi-image container name validation with backend services: allow hyphens and up to 32 characters, and reject uppercase letters and underscores. ([#7154](https://github.com/databricks/cli/pull/7154))

### Bundles

 * The `compute_id` deprecation warning for a target now shows the full path (`targets.<name>.compute_id`). ([#7048](https://github.com/databricks/cli/pull/7048))
 * Add `DATABRICKS_BUNDLE_STRICT_PROFILE_MATCH`, which requires a target's host and workspace ID to match exactly one profile in the config file before authenticating. Targets without a host or workspace ID are not affected. ([#7109](https://github.com/databricks/cli/pull/7109))
 * Zero-value overrides of `presets`, `lifecycle.prevent_destroy` and `deployment` settings in includes now replace non-zero base values, and `bundle validate -o json` shows explicit zero presets. ([#7117](https://github.com/databricks/cli/pull/7117))
 * `bundle deployment bind` and `unbind` now accept a resource as `type.key`, e.g. `jobs.foo`. ([#7128](https://github.com/databricks/cli/pull/7128))
 * Retry more transient server errors during `bundle deploy` and `bundle destroy`, including when releasing the deploy lock and reading state. ([#7129](https://github.com/databricks/cli/pull/7129))
 * Fix migration from Terraform failing when a deployed resource references a resource that was never deployed. ([#7157](https://github.com/databricks/cli/pull/7157))
 * Add `app-appkit` to bundle templates to simplify starting a Databricks Apps project. ([#7004](https://github.com/databricks/cli/pull/7004), [#7007](https://github.com/databricks/cli/pull/7007))
 * Add support for the `features` resource type. ([#6952](https://github.com/databricks/cli/pull/6952))
 * Fix `bundle validate` warning that `sync.include` and `sync.exclude` patterns do not match any files when `sync.paths` includes a directory outside the bundle root. ([#7122](https://github.com/databricks/cli/pull/7122))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#7083](https://github.com/databricks/cli/pull/7083))
 * Bump Go to 1.27.2. Release binaries now require macOS 13 Ventura or later. ([#7052](https://github.com/databricks/cli/pull/7052))
 * Update the Go SDK to [v0.189.0](https://github.com/databricks/databricks-sdk-go/releases/tag/v0.189.0). ([#7138](https://github.com/databricks/cli/pull/7138))
 * Bump Go toolchain to 1.27.3. ([#7116](https://github.com/databricks/cli/pull/7116))


## Release v1.21.0 (2026-10-14)

### CLI

 * Support pipeline IDs in `pipelines history`. ([#6995](https://github.com/databricks/cli/pull/6995))
 * Show a hint for previewing more rows in `pipelines show`. ([#6995](https://github.com/databricks/cli/pull/6995))
 * `databricks environments setup-local` now uses the environment in `UV_PROJECT_ENVIRONMENT` when it is set, as `uv sync` does. ([#7026](https://github.com/databricks/cli/pull/7026))
 * `databricks environments setup-local` now supports uv workspace members: it uses the shared `.venv` at the workspace root and writes the dependency constraints to the root `pyproject.toml`. ([#7018](https://github.com/databricks/cli/pull/7018))

### AI Runtime

 * Limit `databricks air run` submission preflight validation to one five-second attempt before continuing when the service is unavailable. ([#6994](https://github.com/databricks/cli/pull/6994))

### Bundles

 * Bundle file uploads now use the multipart `POST /api/2.0/workspace/import` endpoint instead of the deprecated `POST /api/2.0/workspace-files/import-file`, raising the per-workspace upload rate limit and improving deploy throughput under concurrency. ([#6149](https://github.com/databricks/cli/pull/6149))
 * Diagnostic paths now quote map keys that are not identifiers, e.g. `resources.jobs['${var.env}_job']`. ([#6980](https://github.com/databricks/cli/pull/6980))
 * No longer include `CLAUDE.md` in the bundle templates, now that Claude supports `AGENTS.md`. ([#7000](https://github.com/databricks/cli/pull/7000))
 * Fix `bundle deployment bind` silently binding over a deployment state it could not read, which could take over a resource that was already managed by the bundle. ([#6331](https://github.com/databricks/cli/pull/6331))
 * `databricks bundle deploy`, `databricks bundle sync` and `databricks sync` now retry file, library, state and metadata uploads that fail with a transient server error (5xx or 408), instead of failing. ([#7014](https://github.com/databricks/cli/pull/7014))
 * `databricks bundle deploy`, `databricks bundle sync` and `databricks sync` now retry the workspace path check (`workspace/get-status`) when it fails with a transient server error (5xx or 408) or an HTTP/2 `REFUSED_STREAM`, instead of failing. ([#7044](https://github.com/databricks/cli/pull/7044))
 * Fixed `experimental.immutable_folder` failing validation for targets with `mode: development` ("file_path must start with '~/' or contain the current username"). ([#7027](https://github.com/databricks/cli/pull/7027))
 * Fixed `experimental.immutable_folder` failing with `experimental.deployment_history` ("workspace_info.file_path must be an absolute workspace path") and failing `bundle validate` when top-level `permissions` are set. ([#7001](https://github.com/databricks/cli/pull/7001))
 * Translate relative `.env` file paths in a job's `environment_variables[].spec.files` to their deployed workspace locations. ([#6985](https://github.com/databricks/cli/pull/6985))
 * Resolve job `project_environment` paths relative to the YAML file that defines them. ([#6983](https://github.com/databricks/cli/pull/6983))

### Dependency Updates

 * Bump Go toolchain to 1.26.9. ([#6996](https://github.com/databricks/cli/pull/6996))
 * Update Go SDK to 0.188.0. ([#7038](https://github.com/databricks/cli/pull/7038))


## Release v1.20.0 (2026-10-07)

### Notable Changes

 * Remove the Terraform deployment engine. `bundle.engine: terraform` and `DATABRICKS_BUNDLE_ENGINE=terraform` now error, and a failed migration of existing Terraform state is reported as an error instead of falling back to Terraform. To keep deploying with Terraform, use Databricks CLI v1.19.x. ([#6888](https://github.com/databricks/cli/pull/6888), [#6889](https://github.com/databricks/cli/pull/6889))

### CLI

 * `databricks aitools install` now supports Kiro, installing Databricks agent skills into its skills directory. ([#6908](https://github.com/databricks/cli/pull/6908))
 * Fixed `databricks api` corrupting integers larger than 2^53 (such as job and pipeline ids) — request bodies and responses now preserve them exactly. ([#6884](https://github.com/databricks/cli/pull/6884))
 * Added `--auth-mode` and `--set <plugin>.<resourceKey>.authMode=obo|sp|both` to `databricks apps init` so AppKit resources can be accessed on behalf of the user, by the service principal, or both. The default stays service principal. ([#6886](https://github.com/databricks/cli/pull/6886))
 * `databricks apps init` now requires a value for every field a service principal resource binding references, prompting for missing values in an interactive terminal and otherwise failing with the `--set` key to use, instead of creating a project with unset variables. ([#6903](https://github.com/databricks/cli/pull/6903))
 * Add `databricks apps init --package-manager <npm|pnpm>` to select the package manager for Node.js templates. Infer the default quietly from template lockfiles and AppKit version, check prerequisites before creating files, and preserve template formatting and pnpm version pins. ([#6902](https://github.com/databricks/cli/pull/6902))
 * Select npm or pnpm from `packageManager` declarations and lockfiles for `apps validate` and project validation during `apps deploy`. ([#6892](https://github.com/databricks/cli/pull/6892))
 * Fix `auth docker host` reporting the credential helper as configured when its executable is missing from `PATH`. ([#6880](https://github.com/databricks/cli/pull/6880))
 * Warn when the CLI binary was built more than 6 months ago and recommend updating. ([#6898](https://github.com/databricks/cli/pull/6898))

### AI Runtime

 * Add an experimental rank-partitioned container images to AI Runtime jobs. ([#6841](https://github.com/databricks/cli/pull/6841))
 * Support snapshot fields directly under `code_source` without requiring `type` or a nested `snapshot` block. ([#6927](https://github.com/databricks/cli/pull/6927))
 * Map AIR priority and Unity Catalog image fields when converting run configurations to bundles. ([#6905](https://github.com/databricks/cli/pull/6905))
 * Add workspace backend validation to `air run --dry-run`. ([#6934](https://github.com/databricks/cli/pull/6934))

### Bundles

 * Warn that `bundle.terraform` is deprecated and has no effect since the Terraform deployment engine was removed. ([#6940](https://github.com/databricks/cli/pull/6940))
 * Direct engine now detects and applies an explicitly configured zero-value boolean or float (e.g. `gcp_attributes.use_preemptible_executors: false`, `azure_attributes.spot_bid_max_price: 0`) added to a resource first deployed without the field, matching the existing handling of an explicit integer zero. ([#6882](https://github.com/databricks/cli/pull/6882))
 * Fix `bundle deployment migrate` failing with "no such file or directory" when the Terraform state has no resources or the configuration no longer declares any of them. ([#6958](https://github.com/databricks/cli/pull/6958))
 * `bundle run` and `pipelines run` now send the per-update `development` parameter for pipelines in development mode targets. Setting `development` on a pipeline is deprecated and now emits a warning; use `mode: development` instead. ([#6863](https://github.com/databricks/cli/pull/6863))
 * Remove the hidden `bundle debug terraform` command. ([#6933](https://github.com/databricks/cli/pull/6933))
 * Add support for `run_as.group_name` at the bundle and target levels for jobs and pipelines. ([#6676](https://github.com/databricks/cli/pull/6676))
 * Fix recreating a secret scope that was deleted outside of the bundle with the direct deployment engine. ([#6970](https://github.com/databricks/cli/pull/6970))
 * Accept title-case booleans (`True`/`False`, as rendered by Azure Pipelines) for boolean variables, and accept the same boolean strings (`yes`/`no`, `on`/`off`, ...) in Python bundles as in YAML. ([#6942](https://github.com/databricks/cli/pull/6942))

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.182.0 to v0.185.0. ([#6928](https://github.com/databricks/cli/pull/6928))


## Release v1.19.0 (2026-09-30)

### CLI

 * Honor `CLAUDE_CONFIG_DIR` in `aitools` commands. ([#6838](https://github.com/databricks/cli/pull/6838))
 * Added `--ttl` and `--no-expiry` flags to `databricks postgres create-branch` so a branch's expiration can be set without hand-writing a `--json` spec. `--ttl` accepts the REST API duration form (`604800s`), a Go duration (`168h`), or day/week units (`7d`, `3w`); `--no-expiry` creates a branch that never expires. One of `--ttl`, `--no-expiry`, or a spec expiration in `--json` is required. ([#6313](https://github.com/databricks/cli/pull/6313))
 * `databricks ssh connect` serverless sessions now provide Claude Code and Codex configured with Unity Gateway out of the box. ([#6885](https://github.com/databricks/cli/pull/6885))

### AI Runtime

 * Add `databricks air images push` (Preview) to configure Docker authentication and push container images to Databricks Artifact Registry. ([#6869](https://github.com/databricks/cli/pull/6869))
 * `air run` now grants the configured `permissions` on the MLflow experiment as well as the job. ([#6870](https://github.com/databricks/cli/pull/6870))

### Bundles

 * Add libraries field to clusters. ([#6831](https://github.com/databricks/cli/pull/6831))
 * Error out when a configured `workspace_id` does not match the connected workspace, instead of silently using it in resource URLs emitted by `bundle summary`. ([#6754](https://github.com/databricks/cli/pull/6754))
 * Fix spurious recreation of Lakebase (Postgres) branches, roles, and catalogs when the referenced project is updated in place: an in-place project change (e.g. `display_name`) no longer forces a delete + create of resources that reference the project's or branch's `name`. ([#6865](https://github.com/databricks/cli/pull/6865))
 * Direct engine now detects and applies an explicitly configured integer zero (e.g. `gcp_attributes.local_ssd_count: 0`) added to a resource first deployed without the field. ([#6867](https://github.com/databricks/cli/pull/6867))
 * Migrate existing Terraform deployment state to the direct engine before deploying (previously done after a Terraform deploy), so the deploy runs on the direct engine. ([#6749](https://github.com/databricks/cli/pull/6749))
 * The `postgres_snapshot_schedules` resource (introduced in [v1.16.0](https://github.com/databricks/cli/releases/tag/v1.16.0)) is now marked Beta and is no longer available in PyDABs, matching the other `postgres_*` resources; configure it in YAML instead. ([#6887](https://github.com/databricks/cli/pull/6887))


## Release v1.18.0 (2026-09-24)

### CLI

 * The AI Runtime commands have moved to `databricks air`. The previous `databricks experimental air` path now directs users to the new command. ([#6722](https://github.com/databricks/cli/pull/6722))
 * Write local state, cache, and config files atomically so an interrupted or concurrent write cannot corrupt them. ([#6708](https://github.com/databricks/cli/pull/6708))
 * Deprecate `--region` in `databricks auth docker configure` ahead of its removal in the next release, infer the Artifact Registry region when it is omitted, and add `databricks auth docker host --profile <name>` to show the profile's registry host and credential-helper status. ([#6782](https://github.com/databricks/cli/pull/6782))
 * Return `UNAUTHENTICATED` instead of `INVALID_REFRESH_TOKEN` when `databricks auth token --output json` cannot refresh a cached U2M token. ([#6731](https://github.com/databricks/cli/pull/6731))
 * Retry the current-user (SCIM `Me`) lookup on transient HTTP 500 responses so a temporarily-unavailable backend no longer fails bundle commands outright. ([#6766](https://github.com/databricks/cli/pull/6766))
 * Preserve workspace-file and volume access for SSH server descendants when the bootstrap notebook exits and the server survives. ([#6645](https://github.com/databricks/cli/pull/6645))
 * `ssh connect` and `ssh setup` now accept a `--keep-detached-processes` flag to keep processes detached from the SSH session (`tmux`, `setsid`, `nohup`) running after the tunnel shuts down. Teardown then terminates only the tunnel's own process group, and the bootstrap job run is held open while any detached process is still running, so the survivors keep their `/Workspace` and `/Volumes` access. A held-open run also suppresses cluster autotermination, so the flag is off by default, is bounded by `--server-timeout`, and is dedicated-cluster only. Without it, the server now logs a warning naming the detached processes it is about to destroy, instead of sweeping them silently. ([#6387](https://github.com/databricks/cli/pull/6387))

### Bundles

 * direct: Allow clearing a catalog's or schema's `custom_max_retention_hours` by removing it from configuration. ([#6792](https://github.com/databricks/cli/pull/6792))
 * direct: Allow clearing a genie space's `description` and a secret's `comment` by removing them from configuration. ([#6789](https://github.com/databricks/cli/pull/6789))
 * Fix direct-engine deploy recreating an MLflow experiment on every deploy when its `trace_location` was set out-of-band. ([#6787](https://github.com/databricks/cli/pull/6787))
 * direct: Store a Genie space's `serialized_space` in state as a content hash instead of its full contents. ([#6707](https://github.com/databricks/cli/pull/6707))
 * Fix `bundle deploy` failing with "Invalid python file reference" for jobs that use `git_source` with a `spark_python_task` on the direct engine. ([#6751](https://github.com/databricks/cli/pull/6751))
 * Fixed the direct engine mishandling UC grants that combine `ALL_PRIVILEGES` with a privilege it does not imply (`MANAGE`, `READ_METADATA`, `EXTERNAL_USE_SCHEMA`, `EXTERNAL_USE_LOCATION`): such privileges were dropped when granted and left behind when revoked, so the deployment never converged. ([#6733](https://github.com/databricks/cli/pull/6733), [#6743](https://github.com/databricks/cli/pull/6743))
 * Don't fail migration if clean up actions fail. ([#6772](https://github.com/databricks/cli/pull/6772))
 * Ignore the backend-provided `spark.sql.ansi.enabled: "true"` pipeline configuration default when detecting direct-engine drift. ([#6816](https://github.com/databricks/cli/pull/6816))
 * Fix recreating a postgres synced table sometimes failing with a 409 ALREADY_EXISTS error while the previous table is still being deleted. ([#6728](https://github.com/databricks/cli/pull/6728))
 * Direct engine no longer recreates a resource when an immutable field the config omits was populated by the backend. ([#6790](https://github.com/databricks/cli/pull/6790))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#6723](https://github.com/databricks/cli/pull/6723))
 * Bump `github.com/databricks/databricks-sdk-go` from v0.178.0 to v0.182.0. ([#6817](https://github.com/databricks/cli/pull/6817))
 * Bump the Databricks Terraform provider from v1.132.0 to v1.134.0. ([#6818](https://github.com/databricks/cli/pull/6818))


## Release v1.17.0 (2026-09-16)

### Notable Changes

 * Bump the direct deployment state version to 3. Clients older than v1.8.0 will reject bundles deployed with this release. ([#6713](https://github.com/databricks/cli/pull/6713))

### CLI

 * Add an `INVALID_REFRESH_TOKEN` error code to `databricks auth token --output json` failures. ([#6684](https://github.com/databricks/cli/pull/6684))
 * Add experimental `databricks auth docker configure` to configure Docker credential helper access for Databricks Artifact Registry. ([#6700](https://github.com/databricks/cli/pull/6700))
 * Add experimental `databricks auth docker token` to generate Docker credentials for Databricks Artifact Registry. ([#6699](https://github.com/databricks/cli/pull/6699))
 * `databricks environments setup-local` now reports the `E_PROVISION_CONFLICT` error code instead of the generic `E_PROVISION` when `uv sync` fails to resolve a dependency conflict. ([#6666](https://github.com/databricks/cli/pull/6666))
 * Preserve SSH sessions across temporary tunnel disconnects, with bounded replay and backpressure for large transfers. ([#6650](https://github.com/databricks/cli/pull/6650))
 * Allow OAuth U2M logins to override the CLI client ID with `--client-id`, profile `client_id`, or `DATABRICKS_CLIENT_ID`. ([#6594](https://github.com/databricks/cli/pull/6594))

### Bundles

 * direct: Store a dashboard's `serialized_dashboard` in state as a content hash instead of its full contents. ([#6105](https://github.com/databricks/cli/pull/6105))
 * direct: Fix pipelines recreation when the whole `ingestion_definition` block is added or removed. ([#6589](https://github.com/databricks/cli/pull/6589))
 * `bundle plan`, `deploy`, and `destroy` no longer report removing `permissions`, `grants`, or secret scope ACLs from a bundle as a deletion, since it leaves the resource untouched. ([#6647](https://github.com/databricks/cli/pull/6647))
 * `bundle plan` and `deploy` no longer list or count a resource that was already deleted remotely as a deletion, matching `bundle destroy`; applying still cleans up its stale state entry. ([#6675](https://github.com/databricks/cli/pull/6675))
 * Fix `bundle run` failing with `expected an int, found a string` when an unrelated resource references another resource that is not deployed. `bundle run` now resolves `${resources.*}` references only within the resource being run. ([#6690](https://github.com/databricks/cli/pull/6690))
 * Add grants support for the AI Gateway `model_service`, `mcp_service`, and `model_provider_service` resources (direct engine). ([#6635](https://github.com/databricks/cli/pull/6635))
 * Add bundle support for the AI Gateway `mcp_service` resource (direct engine). ([#6633](https://github.com/databricks/cli/pull/6633))
 * Add bundle support for the AI Gateway `model_provider_service` resource (direct engine). ([#6634](https://github.com/databricks/cli/pull/6634))
 * Add bundle support for the AI Gateway `model_service` resource (direct engine). ([#6525](https://github.com/databricks/cli/pull/6525))
 * Prevent resource drift on catalogs if `storage_root` contained a trailing slash in the URL. ([#6622](https://github.com/databricks/cli/pull/6622))
 * Fixed a "lineage mismatch in state files" error that could occur after destroying a bundle and redeploying it from another machine. `bundle destroy` now removes the local state file so no stale lineage is left behind, and prunes the state directories it leaves empty (such as `.internal/` and `sync-snapshots/`). ([#6210](https://github.com/databricks/cli/pull/6210), [#6685](https://github.com/databricks/cli/pull/6685))
 * direct: `bundle plan` no longer reports a permanent update on a cluster that uses a cluster policy: when the cluster spec sets `policy_id`, a field present in the remote but absent from the bundle config is not treated as drift. ([#6531](https://github.com/databricks/cli/pull/6531))
 * `bundle deploy` on the direct engine now reports each resource as soon as it is deployed, instead of listing them all after the deployment finishes. A deploy that fails part way through now reports the resources it did apply. ([#6361](https://github.com/databricks/cli/pull/6361))
 * Direct-engine bundles no longer flag phantom drift on server-populated nested fields under reused config types (e.g. `external_locations` file-event-queue resource IDs, `database_instances` parent-instance refs, `apps` git credential ID). ([#6618](https://github.com/databricks/cli/pull/6618))
 * `databricks bundle generate app` now reproduces a git-backed app's `git_repository` and `git_source` configuration instead of emitting a workspace `source_code_path`, so generating from a Git-deployed app no longer silently converts it to workspace source. ([#6656](https://github.com/databricks/cli/pull/6656))
 * Improved configuration load time for bundles with many included files. ([#6195](https://github.com/databricks/cli/pull/6195))
 * `bundle destroy` no longer deletes triggered job runs, leaving them untouched on the backend. ([#6672](https://github.com/databricks/cli/pull/6672))
 * direct: resources.job\_runs: new lifecycle.triggers.on\_file\_change setting to restart the run when monitored files change. Can be set to a series of paths or globs. ([#6309](https://github.com/databricks/cli/pull/6309))
 * Bundle summary now shows a name for Postgres branches, endpoints, databases, and roles instead of a blank Name field. ([#6663](https://github.com/databricks/cli/pull/6663))
 * Added PyDABs (Python) support for cluster policies, dashboards, and Genie spaces. ([#6585](https://github.com/databricks/cli/pull/6585))
 * CLI commands no longer imply that a resource whose type has no workspace URL is merely not deployed yet. ([#6583](https://github.com/databricks/cli/pull/6583))
 * Capture the implicit dependency a vector search index has on a catalog or schema defined in the same bundle, so the catalog and schema are deployed first. ([#6655](https://github.com/databricks/cli/pull/6655))

### Dependency Updates

 * Bump dependencies with known vulnerabilities. ([#6695](https://github.com/databricks/cli/pull/6695))
 * Bump `github.com/databricks/databricks-sdk-go` from v0.177.0 to v0.178.0. ([#6673](https://github.com/databricks/cli/pull/6673))
 * Bump Terraform provider from v1.131.0 to v1.132.0. ([#6671](https://github.com/databricks/cli/pull/6671))


## Release v1.16.1 (2026-09-10)

### CLI

 * Revert tunnel resume layer to fix SSH transfer regression in v1.16.0 affecting transfers larger than 1 MiB. ([#6608](https://github.com/databricks/cli/pull/6608), [#6612](https://github.com/databricks/cli/pull/6612))


## Release v1.16.0 (2026-09-09)

### CLI

 * `aitools install` now registers the official Claude marketplace if it is missing before installing the Databricks Claude plugin. ([#6485](https://github.com/databricks/cli/pull/6485))
 * `databricks aitools install --output json` now reports an `error_category` for a failed or skipped install (per agent, and at the top level for a failure with no per-agent entry), giving coding agents and CI a stable classification of why an install did not complete. ([#6482](https://github.com/databricks/cli/pull/6482))
 * `databricks aitools install` honors `--output json`, emitting a structured `{scope, agents[...]}` document that reports each agent's delivery and install status so coding agents and CI can consume the result without scraping the text output. JSON mode requires `--scope` and `--agents` so the command runs without interactive prompts. ([#6481](https://github.com/databricks/cli/pull/6481))
 * `databricks bundle sync` now prints sync progress (`Action: PUT`, `Uploaded ...`) by default, matching `databricks sync`. Previously it was silent unless `--output` was passed. Use `--output json` for machine-readable output. ([#6568](https://github.com/databricks/cli/pull/6568))
 * Support major-only DBR runtime versions such as `19.x-scala2.13` in the cluster picker used by `databricks auth login --configure-cluster` and `databricks labs`. ([#6574](https://github.com/databricks/cli/pull/6574))
 * Deprecated the `databricks environments setup-local --constraints-only` flag in favour of the orthogonal `--no-dbconnect`; the flag still works as a hidden alias but is hidden from `--help` and prints a one-line deprecation notice, and will be removed in a later release. ([#6470](https://github.com/databricks/cli/pull/6470))
 * Add orthogonal `--no-constraints` and `--no-dbconnect` flags to `databricks environments setup-local`: `--no-constraints` skips writing the remote Python-version and dependency pins, and `--no-dbconnect` skips the databricks-connect dependency. ([#6464](https://github.com/databricks/cli/pull/6464))
 * `databricks environments setup-local` now reports a distinct `E_PROVISION_CONFLICT` error code in `--output json` when the project's dependencies conflict with the pins written for the target environment, making the requirements unsatisfiable (the same conflict surfaced as a `W_USER_CONSTRAINT_CONFLICT` warning); it is reported after the project files are written, without attempting the doomed provisioning, while other provisioning failures continue to report `E_PROVISION`. ([#6479](https://github.com/databricks/cli/pull/6479))
 * `databricks ssh connect` and `ssh setup` now verify the tunnel's SSH host key against the key the workspace published for the connection, recorded in `~/.databricks/ssh-tunnel-known-hosts/<name>` instead of `~/.ssh/known_hosts`. Reconnecting with a name used before no longer fails with `Host key verification failed` when the compute behind that name changed, and no longer needs a manual `ssh-keygen -R`; host blocks written by an earlier `databricks ssh setup` pick this up once you re-run it. ([#6557](https://github.com/databricks/cli/pull/6557))
 * Stop `databricks ssh connect --ide` from adding a duplicate entry to the IDE's Remote Explorer on every connect: the remote authority is now the SSH host alias alone, instead of embedding the per-instance remote OS user. ([#6550](https://github.com/databricks/cli/pull/6550))
 * Add `--max-clients` and `--server-timeout` flags to `databricks ssh setup`, and `--server-timeout` to `databricks ssh connect`. Both are fixed when the SSH tunnel server job is submitted, so `ssh setup` now serializes them into the generated `ProxyCommand` instead of falling back to the built-in defaults. ([#6547](https://github.com/databricks/cli/pull/6547))
 * `ssh connect` sessions no longer end when the tunnel's websocket connection is lost. The CLI reattaches to the running session and replays the bytes that were missed, so the shell and everything running in it stay intact, and a transient failure to open a replacement connection for the periodic auth refresh is retried rather than ending the session. Reattaching requires an SSH server started by a CLI that supports it; against an older server the connection behaves as before. ([#6558](https://github.com/databricks/cli/pull/6558))

### Bundles

 * Added PyDABs (Python) support for secrets: `Resources.add_secret` and the `secret_mutator` decorator. ([#6553](https://github.com/databricks/cli/pull/6553))
 * Fix job and pipeline environment dependencies with a `*` version wildcard (e.g. `numpy==2.5.*`) being treated as local file paths. ([#6555](https://github.com/databricks/cli/pull/6555))
 * Add the `postgres_snapshot_schedules` bundle resource for managing a Lakebase Postgres branch's automatic-snapshot schedule (direct deployment engine only). ([#6449](https://github.com/databricks/cli/pull/6449))

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.175.0 to v0.177.0. ([#6448](https://github.com/databricks/cli/pull/6448))
 * Bump Terraform provider from v1.128.0 to v1.131.0. ([#6544](https://github.com/databricks/cli/pull/6544))


## Release v1.15.0 (2026-09-03)

### CLI

 * When `uv python install` fails, `databricks environments setup-local` now falls back to a compatible Python interpreter already installed on the machine. ([#6457](https://github.com/databricks/cli/pull/6457))
 * Allow `databricks environments setup-local` to update `pyproject.toml` files containing TOML multi-line strings. ([#6445](https://github.com/databricks/cli/pull/6445))

### Bundles

 * Before committing the automatic terraform→direct migration, run a deployment plan against the converted state; if the plan fails the migration is abandoned. ([#6486](https://github.com/databricks/cli/pull/6486))
 * The `dbt-sql` bundle template now uses Databricks Runtime 16.4 LTS (up from 15.4 LTS) for classic (non-serverless) compute. ([#6418](https://github.com/databricks/cli/pull/6418))
 * Fixed the direct engine silently ignoring edits to duration and timestamp fields, such as a Lakebase endpoint's `suspend_timeout_duration`. Such a change planned `0 to change` and was never applied. ([#6377](https://github.com/databricks/cli/pull/6377))
 * Fixed `$${...}` not escaping a literal `${...}` on the direct engine, which failed with an `invalid dependency` error. ([#6484](https://github.com/databricks/cli/pull/6484), [#6489](https://github.com/databricks/cli/pull/6489))
 * Remove forward_user_access_token from update_mask for Apps because it's not supported. Fixes regression in 1.14.1. ([#6510](https://github.com/databricks/cli/pull/6510))
 * direct: Fix deploying an update to `postgres_projects.default_endpoint_settings`. ([#6440](https://github.com/databricks/cli/pull/6440))
 * direct: Fix deploying an update to `postgres_endpoints.settings.pg_settings`. ([#6441](https://github.com/databricks/cli/pull/6441))
 * direct: Fix deploying an update to `expire_time`, `ttl` or `suspend_timeout_duration` on Lakebase resources. ([#6443](https://github.com/databricks/cli/pull/6443))
 * Added PyDABs (Python) support for catalogs: `Resources.add_catalog` and the `catalog_mutator` decorator. ([#6408](https://github.com/databricks/cli/pull/6408))
 * Bundle templates now use serverless [environment version 5](https://docs.databricks.com/aws/en/release-notes/serverless/environment-version/five), which offers better performance, and `databricks-connect` 16.4. ([#6378](https://github.com/databricks/cli/pull/6378))
 * Fixed a job with a `table_update` trigger never converging on the direct engine. ([#6442](https://github.com/databricks/cli/pull/6442))

### Dependency Updates

 * Bump Go toolchain to 1.26.8. ([#6476](https://github.com/databricks/cli/pull/6476))


## Release v1.14.1 (2026-08-28)

### Bundles

 * Fix `bundle deploy` failing with `deployment_source.source_code_path cannot be set on UpdateApp` (400) when updating an app that has an active deployment ([#6401](https://github.com/databricks/cli/issues/6401)).
 * Fixed `${resources...}` references to resource keys starting with an underscore (e.g. `_my_job`). On the direct engine, deploying such a resource with `permissions` or `grants` failed with `cannot parse "/jobs/${resources.jobs._my_job.id}"`, and user-written references to it were silently left unresolved.


## Release v1.14.0 (2026-08-26)

### Notable Changes

 * Bundles still on Terraform state are now migrated to the direct engine automatically, after a deploy whose dry-run conversion comes back clean. To opt out, set `engine: terraform` under `bundle` or `DATABRICKS_BUNDLE_ENGINE=terraform`. See https://docs.databricks.com/aws/en/dev-tools/bundles/direct

### CLI

 * Fixed idle `databricks ssh connect` sessions disconnecting after a few minutes, on dedicated clusters and on serverless. The tunnel now keeps itself warm: the SSH client and the SSH server on the compute exchange keepalives every 30 seconds, and the CLI's proxy pings the tunnel's websocket every 20 seconds. A session nobody is typing into stays connected, with no need to set `ServerAliveInterval` by hand.

### Bundles

 * `bundle plan` no longer reports a permanent, unconvergeable update on `securable_kind` for Unity Catalog `TABLE` securables declared under an app's `resources`. The field is computed by the backend (output-only), so it is now ignored during drift detection. Direct engine only ([#6342](https://github.com/databricks/cli/issues/6342)).
 * Add support for the `cluster_policies` resource type in Declarative Automation Bundles. Cluster policies are only supported in direct deployment mode.
 * `bundle destroy` no longer counts resources that are already gone remotely in its `Destroy: N deleted` summary. Such deletes only clean up stale state and are not listed under the deletion prompt, so they are now excluded from the count as well, matching the terraform engine.
 * `bundle destroy` now also removes the directory named after the bundle, not just the target directory beneath it, when `workspace.root_path` ends in `${bundle.name}/${bundle.target}` — which includes the default root path. It is removed non-recursively, so it stays in place while another target of the same bundle is still deployed there. Previously every destroy left an empty directory behind ([#6317](https://github.com/databricks/cli/pull/6317)).
 * `job_runs` now plans skip for a run that is still in progress and when `on_bundle_deploy` is removed, instead of treating either case as an update. ([#6357](https://github.com/databricks/cli/pull/6357))
 * Added `DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT` (in seconds) to cap how long deploy and destroy wait for a resource. Direct engine only.
 * Fixed `bundle deploy` on the direct engine failing with `Nothing to update`, or reporting a change it never applied, when a schema, catalog, volume, registered model or external location field was removed from the configuration or set outside the bundle. The update now sends the fields the plan reports as cleared instead of dropping them.

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.171.0 to v0.175.0 ([#6322](https://github.com/databricks/cli/pull/6322)).
 * Bump Terraform provider from v1.127.0 to v1.128.0 ([#6323](https://github.com/databricks/cli/pull/6323)).


## Release v1.13.0 (2026-08-20)

### Notable Changes

 * `bundle deploy` now reports the per-resource actions it took, how many files it synced, and a summary of created/changed/deleted/unchanged resources; `bundle destroy` reports how many resources it deleted. `-q` prints only the summaries, `-qq` only warnings and errors. ([#5720](https://github.com/databricks/cli/pull/5720))

### CLI

 * `databricks aitools install` now supports Goose, installing Databricks agent skills into its skills directory.
 * Error messages for failed key lookups and variable references now suggest the closest matching key if one is found. ([#6208](https://github.com/databricks/cli/pull/6208))
 * Released binaries are now built against the FIPS 140-3 validated Go Cryptographic Module, with FIPS 140-3 mode enabled by default. TLS connections negotiate only FIPS-approved cipher suites, which drops ChaCha20 and CBC from what the client offers. FIPS mode can be disabled at startup with `GODEBUG=fips140=off`, which restores the previous TLS behaviour ([#6262](https://github.com/databricks/cli/pull/6262)).
 * `databricks environments setup-local` now removes a `databricks-connect` pin from `[project].dependencies`, an optional-dependency extra, or a dependency group when its version range conflicts with the compute target's `databricks-connect` version, so `uv sync` no longer fails with an unsatisfiable resolution when a template ships a conflicting pin. A pin that co-resolves, carries no version, or is marker-gated is left untouched, and each removed pin is reported with the new `W_DBCONNECT_CONSOLIDATED` warning. Wildcard version pins such as `==15.1.*` are now also checked for conflicts with the environment's constraints.

### Bundles

 * Allow dashes in the catalog and schema names prompted by `databricks bundle init`, and backtick-quote the catalog and schema identifiers in the SQL generated by the built-in templates so names with dashes work at runtime.
 * Fixed `bundle.git.branch`, `bundle.git.commit`, and `bundle.git.origin_url` being empty for bundles deployed from a workspace Git folder that has Git CLI access. The workspace API does not report git metadata for those folders, so it is now read from the Repos API instead.
 * direct: job_runs deploy progress lines now include the resource key (e.g. `Output from job_runs.foo: id=123: ...`) so concurrent runs are easier to tell apart.
 * direct: `resources.job_runs` can set `lifecycle.triggers.on_bundle_deploy: true` to re-fire the run on every bundle deploy. Removing the trigger does not recreate the existing run.
 * When migrating a bundle to the direct deployment engine, resources that only the direct engine supports (e.g. instance pools, catalogs) are now skipped by the deploy that migrates the state instead of failing it. They are created by the next deploy, which runs on the migrated state.
 * Warn on invalid `secret_scopes` permission levels (`READ`, `WRITE`, `MANAGE`); fail under `bundle validate --strict`.
 * Reject secret scope permissions that name no principal, instead of failing after the scope is created.
 * Write the deployment state atomically so an interrupted save cannot leave a state file that the CLI refuses to read.
 * Warn when the deployment state was last written by a newer CLI version than the one running.
 * Support pip extras (e.g. `[train]`) on local wheels in a job environment's `dependencies` ([#1602](https://github.com/databricks/cli/issues/1602)).

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.170.0 to v0.171.0 ([#6320](https://github.com/databricks/cli/pull/6320)).
 * Bump the Databricks Terraform provider to 1.127.0 ([#6319](https://github.com/databricks/cli/pull/6319)).
 * Bump Go toolchain to 1.26.6 ([#6266](https://github.com/databricks/cli/pull/6266)).
 * Bump Go toolchain to 1.26.7 ([#6325](https://github.com/databricks/cli/pull/6325)).


## Release v1.12.1 (2026-08-12)

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.166.0 to v0.170.0 ([#6251](https://github.com/databricks/cli/pull/6251)).


## Release v1.12.0 (2026-08-12)

### CLI

 * `databricks aitools install` now supports Gemini CLI, installing Databricks agent skills into its skills directory.
 * `databricks aitools install` now supports Pi, installing Databricks agent skills into its skills directory.
 * A locally built CLI (`go build`, without release flags) now reports the next release version with a `-dev` prerelease, e.g. `1.12.0-dev+abcdef123456`, instead of `0.0.0-dev+abcdef123456`. The old string sorted below every published release even though a local build is newer than the latest release; the new one sorts above the latest release and below the release it will become, matching what goreleaser already produces for snapshot builds.
 * Added the `databricks environments setup-local` command, which provisions (or updates) a local Python environment matched to a Databricks compute target. It resolves the target to an environment key, fetches the pinned Python version, databricks-connect version, and dependency constraints published for that key, then provisions a matched `.venv` with uv.

### Bundles

 * Added a `cascade_on_destroy` field to the pipeline resource to control whether destroying a pipeline also deletes its datasets (MVs, STs, Views). When unset, the server default applies; set `cascade_on_destroy: false` to retain the datasets on destroy. Supported with the direct deployment engine ([#5846](https://github.com/databricks/cli/pull/5846)).
 * Fix `bundle.deployment.lock.force` being ignored. The `--force-lock` flag's default value overwrote the value configured in `databricks.yml`, so setting the field had no effect and a stale deployment lock could only be overridden with the flag. ([#6188](https://github.com/databricks/cli/pull/6188))
 * direct: experimental `job_runs` now sends a CLI-managed idempotency token on every run-now, so an SDK retry after a lost response returns the same run. Configured `idempotency_token` values are rejected.
 * direct: the experimental `job_runs` resource now waits for the triggered run to finish, so other resources can reference its outcome (e.g. `${resources.job_runs.nightly.state.result_state}`). A run that does not succeed fails the deploy, naming the failed task, and is run again on the next deploy. If a deploy is interrupted while waiting, the next one resumes waiting on the same run.
 * direct: Fixed model serving `telemetry_config` drift and applied planned telemetry updates. Unsupported endpoint types now fail when telemetry is applied; create may still succeed because it drops the field ([#6106](https://github.com/databricks/cli/pull/6106)).
 * The `cli_version` field in the direct engine's deployment state (`resources.json`) now records the CLI version that last wrote the state. Previously it kept the version of the CLI that first created the state.
 * Add support for UC secrets resource ([#5861](https://github.com/databricks/cli/pull/5861))

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.166.0 to v0.169.0.
 * Bump Terraform provider from v1.124.0 to v1.126.0 ([#6250](https://github.com/databricks/cli/pull/6250)).


## Release v1.11.0 (2026-08-06)

### CLI

 * Fixed `databricks repos get/update/delete` failing with `object at path "..." is not a repo` for Git-CLI-enabled folders (currently in preview), which the workspace API reports as directories rather than repos ([#6181](https://github.com/databricks/cli/pull/6181)).
 * Support `dbfs:/Skills/...` paths in `databricks fs` commands, routed to the Files API. ([#6147](https://github.com/databricks/cli/pull/6147))

### Bundles

 * For jobs where `ai_runtime_task.code_source_path` is a relative path to a local directory, the directory is now packaged into a tarball (honoring `.gitignore` and `sync.include`/`sync.exclude`), uploaded during deployment, and `code_source_path` is rewritten to the uploaded workspace path. ([#6110](https://github.com/databricks/cli/pull/6110))
 * Added JSON output to `bundle init`. Running `databricks bundle init <template> -o json` now reports the files the template wrote, relative to the output directory. This lets callers that pass `--output-dir` learn where the template materialized instead of assuming the output is a single directory named after the project. The default text output is unchanged. ([#6161](https://github.com/databricks/cli/pull/6161))
 * The terraform deployment engine is deprecated and will stop working in a future version of the CLI. Setting `bundle.engine: terraform` now emits a deprecation warning. See https://docs.databricks.com/aws/en/dev-tools/bundles/direct for how to migrate to the direct deployment engine. ([#6099](https://github.com/databricks/cli/pull/6099))
 * Fixed the direct deployment engine planning a spurious `create` for an empty `grants: []` list. Terraform records no grants resource for such a list, so `bundle plan` after `bundle deployment migrate` no longer reports an action for it. Emptying a previously deployed list still revokes the grants, after which the node is dropped from the deployment state instead of being reported as unchanged forever. ([#6039](https://github.com/databricks/cli/pull/6039))
 * Fixed `bundle generate` downloading notebooks found inside a folder without their file extension. They are now exported like top-level notebooks, so a Python notebook lands as `notebook.py` instead of an extensionless file ([#6144](https://github.com/databricks/cli/pull/6144)).
 * direct: `webhook_notifications.on_*` destinations on jobs, tasks, and `for_each_task` are now compared as unordered sets. Previously the Jobs API returning these lists in a different order than submitted produced a phantom diff that `bundle plan` and `bundle deploy` could never converge past, reporting `1 to change` on every run ([#6060](https://github.com/databricks/cli/pull/6060)).
 * Fixed a pipeline with `allow_duplicate_names: true` never converging on the direct engine: the field is only accepted on create/update and is never returned by the pipelines GET API, so every subsequent `bundle plan` reported the pipeline as a perpetual update. ([#6076](https://github.com/databricks/cli/pull/6076))
 * direct: A local change to an input-only field (one the API accepts on write but never returns on read, e.g. pipelines' `run_as` or external locations' `skip_validation`) is no longer silently skipped when the new value coincidentally matches the field's fabricated remote value. Previously such a change could hit the `remote_already_set` shortcut and be dropped from the plan. ([#6112](https://github.com/databricks/cli/pull/6112))
 * Revert usage of RedactiveSenstiveFields (added in [#5896](https://github.com/databricks/cli/pull/5896), released in 1.10.0) which lead to incorrect behaviour (permanent drift) for duration field in Postgres resources ([#6179](https://github.com/databricks/cli/pull/6179)).
 * Document postgres resource fields in the json schema ([#6164](https://github.com/databricks/cli/pull/6164), [#6163](https://github.com/databricks/cli/pull/6163)).
 * direct: Recreating a `vector_search_indexes` resource no longer fails with "Index ... is currently pending deletion" when the backend has not yet released the index name. The create is now retried until the name becomes available. ([#6143](https://github.com/databricks/cli/pull/6143))

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.165.0 to v0.166.0. ([#6175](https://github.com/databricks/cli/pull/6175))
 * Upgrade Terraform provider to 1.124.0. ([#6174](https://github.com/databricks/cli/pull/6174))


## Release v1.10.0 (2026-07-29)

### CLI

 * `ssh connect` now supports specifying a serverless usage policy with `--usage-policy-id`

### Bundles

 * Fixed `bundle deploy`/`bundle destroy` failing when an app enters the transient DELETING state between plan and apply (e.g. with a saved plan); the delete is now treated as complete instead of erroring (direct engine only).
 * Fixed `bundle deploy`/`bundle destroy` failing when an app is still in the transient DELETING state; the delete is now treated as complete instead of erroring (direct engine only).
 * `bundle destroy --force-lock` now proceeds without a deployment lock when the workspace directory is at its child-node limit and cannot accept the lock file, so a deployment can still be torn down when the workspace is full.
 * Empty-string values on optional (omitempty) resource fields are now dropped before deployment instead of being sent to the backend. This fixes deploys failing with errors like `'' is not a valid cluster policy ID` when a field such as `policy_id` was set to `""` (often via a variable that resolved to an empty string). The behavior now matches between the terraform and direct engines and is reflected in `bundle validate -o json`.
 * `bundle validate` and `bundle deploy` now reject a grant that is missing a `principal` with an error instead of a warning. Previously the deploy would start and, on the direct engine, create the securable before the grants PATCH failed (`400 INVALID_PARAMETER_VALUE`), leaving a partially-applied deployment.
 * `bundle validate` and `bundle deploy` now reject a grant with an empty `privileges` list with an error. Previously, on the direct engine, such a grant never converged: the backend drops principals with no privileges, so every subsequent `bundle plan` reported the grant as a perpetual update.
 * Fixes [#6030](https://github.com/databricks/cli/issues/6030): spurious `update` on catalog/schema/volume grants (direct engine); a principal granted `ALL_PRIVILEGES` no longer drifts when the backend also reports the concrete privileges it implies ([#6064](https://github.com/databricks/cli/pull/6064)).
 * Use vector search endpoint permission types that are supported by the backend ([#6022](https://github.com/databricks/cli/pull/6022)).

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.160.0 to v0.165.0.
 * Upgrade Terraform provider to 1.123.0


## Release v1.9.0 (2026-07-22)

### CLI

 * `databricks auth profiles` no longer stalls on an unreachable workspace and instead fails validation after 5 seconds per host ([#5928](https://github.com/databricks/cli/pull/5928)).
 * Fixed `databricks fs rm -r` failing on UC Volumes backed by GCS when a directory becomes empty during recursive deletion ([#5958](https://github.com/databricks/cli/pull/5958)).
 * You can now ask questions about your data directly from the CLI with `databricks genie ask "..."`. Genie answers natural-language questions ("what were total sales last month?", "which tables are in the sales catalog?"), runs the query inside Databricks, and renders the answer in the terminal. This promotes the former `databricks experimental genie ask` command; the experimental alias still works but is deprecated and will be removed in a future release ([#6010](https://github.com/databricks/cli/pull/6010)).

### Bundles

 * `bundle validate` now reports a clear error when a `sql_warehouse` is missing a `name` (including whitespace-only names), and a warning when a grant is missing a `principal` ([#5818](https://github.com/databricks/cli/pull/5818)).
 * Bundle templates now scaffold an `AGENTS.md` that points coding agents at Databricks AI Tools, alongside a minimal `CLAUDE.md` that includes it via `@AGENTS.md` ([#5996](https://github.com/databricks/cli/pull/5996)).
 * `bundle generate job` can now download workspace files referenced by `spark_python_task`, rewriting them to a relative path like it already does for notebooks. This is opt-in via the `--download-spark-python-files` flag ([#5799](https://github.com/databricks/cli/pull/5799)).
 * Simplified the `default-minimal` bundle template and added an alias `databricks bundle init empty` ([#5899](https://github.com/databricks/cli/pull/5899)).
 * Add support for the `instance_pools` resource type in Declarative Automation Bundles. Instance pools are only supported in direct deployment mode.
 * Do not emit "unknown field" warnings for YAML anchors grouped in a list or map, matching the existing suppression for standalone anchors ([#5975](https://github.com/databricks/cli/pull/5975)).
 * Provide an actionable error message if databricks.yml is missing or DATABRICKS_BUNDLE_ROOT is invalid ([#5953](https://github.com/databricks/cli/pull/5953)).

### Dependency Updates

 * Bump `github.com/databricks/databricks-sdk-go` from v0.154.0 to v0.160.0 ([#5982](https://github.com/databricks/cli/pull/5982)).
 * Bump Terraform provider from v1.121.0 to v1.122.0 ([#5977](https://github.com/databricks/cli/pull/5977)).


## Release v1.8.0 (2026-07-15)

### Notable Changes

 * Auto-migrate a bundle from terraform to the direct engine when `bundle.engine` is `"direct"` (or `DATABRICKS_BUNDLE_ENGINE=direct`) and the post-deploy dry-run migration is clean; a warning is emitted if the dry-run surfaces errors or warnings so the automatic migration is skipped.

### CLI

 * experimental `ssh connect`: bare `python`/`pip` in an interactive session now resolve to the environment interpreter (`$DATABRICKS_VIRTUAL_ENV`) instead of the system or cluster-libraries interpreter, so packages installed in the environment are importable without extra setup. The interactive shell is now non-login (`bash -i`) and the server seeds a `~/.bashrc` snippet that re-prepends the environment's bin directory to `PATH` ([#5888](https://github.com/databricks/cli/pull/5888)).
 * When Claude Code runs the CLI without the Databricks AI tooling installed, the CLI now prints a one-line recommendation on stderr to run `databricks aitools install`. The recommendation is shown at most once per hour per Claude session, and never for human callers or `aitools` commands.
 * Fixed `databricks auth describe` misattributing a profile selected via `DATABRICKS_CONFIG_PROFILE` as `(from bundle)` when run inside a bundle root ([#5904](https://github.com/databricks/cli/pull/5904)).

### Bundles

 * `bundle generate` now warns when the generated configuration file is not matched by any pattern in the `include` section of `databricks.yml` ([#5868](https://github.com/databricks/cli/pull/5868)).
 * direct: Match UC Auto Upgrade managed property defaults with a wildcard pattern instead of enumerating each key ([#5877](https://github.com/databricks/cli/pull/5877)).
 * Recognize `ssh://` template URLs in `databricks bundle init` ([#5891](https://github.com/databricks/cli/pull/5891)).
 * `databricks bundle init` now reports an actionable error when given a template URL with an unsupported protocol (`http://`, `git://`, `ftp://`, `ftps://`) instead of failing with a confusing "not a bundle template" message ([#5902](https://github.com/databricks/cli/pull/5902)).
 * Added an `env:` section to `scripts.<name>` for declaring environment variables that may reference `${bundle.*}`, `${workspace.*}`, and `${var.*}` ([#4179](https://github.com/databricks/cli/issues/4179), [#5299](https://github.com/databricks/cli/pull/5299)).


## Release v1.7.0 (2026-07-09)

### CLI

* An explicitly selected profile (`--profile` or a bundle's `workspace.profile`) now takes precedence over auth environment variables (`DATABRICKS_HOST`, `DATABRICKS_TOKEN`, etc.) instead of being silently shadowed by them; env vars still fill auth fields the profile leaves empty ([#5096](https://github.com/databricks/cli/issues/5096)).
* Fix intermittent crashes when processing pages from API calls ([#5815](https://github.com/databricks/cli/pull/5815)).

### Bundles

* direct: add basic version of job_runs resource (experimental) ([#5603](https://github.com/databricks/cli/pull/5603)).
* Fix permissions added to a job or pipeline by a Python (PyDABs) mutator failing to deploy with "must have exactly one owner"; the deploying identity is now set as owner, matching resources whose permissions are declared in YAML ([#5821](https://github.com/databricks/cli/pull/5821)).
* Remove duplicate enum values for jsonschema.json ([#5839](https://github.com/databricks/cli/pull/5839)).
* direct: volumes: support `volume_path` property ([#5550](https://github.com/databricks/cli/pull/5550)).
* direct: Fix deploy bug when a `postgres_projects`, `postgres_branches`, or `postgres_endpoints` field is set to its zero value (e.g. `enable_pg_native_login: false`, `replace_existing: false`) ([#5782](https://github.com/databricks/cli/pull/5782)).
* `bundle run --only` help now documents the `+` modifier syntax: prefix a task key with `+` to also run its upstream tasks, or suffix it with `+` for downstream tasks ([#5760](https://github.com/databricks/cli/pull/5760)).
* direct: Recognize UC-managed catalog and schema property defaults to avoid unnecessary drift ([#5865](https://github.com/databricks/cli/pull/5865) & [#5870](https://github.com/databricks/cli/pull/5870)).
* Fix `bundle deploy --select <resource>` skipping the resource's grants and permissions; they are now applied as part of the selected resource ([#5852](https://github.com/databricks/cli/pull/5852)).
* Support `purge_on_delete: true` on `postgres_branches` so bundles can hard-delete a Lakebase branch on destroy (skipping the soft-delete retention window) ([#5801](https://github.com/databricks/cli/pull/5801)).
* Support `replace_existing: true` on `postgres_databases` and `postgres_roles` so bundles can take over a database or role that already exists on a Lakebase branch instead of failing with `ALREADY_EXISTS` ([#5803](https://github.com/databricks/cli/pull/5803)).

### Dependency updates

* Bump databricks-sdk-go to v0.154.0 ([#5855](https://github.com/databricks/cli/pull/5855)).
* Bump terraform-provider to 1.121.0 ([#5857](https://github.com/databricks/cli/pull/5857)).
* Bump OpenTelemetry dependencies to v1.44.0 to address [CVE-2026-41178](https://github.com/advisories/GHSA-5wrp-cwcj-q835) ([#5873](https://github.com/databricks/cli/pull/5873)).


## Release v1.6.0 (2026-07-02)

### CLI

 * `ssh connect` now accepts a `--base-environment` flag to run a serverless session on a custom base environment. It takes an `env.yaml` path, a `workspace-base-environments/...` resource ID, or a base environment display name, and is rejected together with `--environment-version` or `--cluster` ([#5706](https://github.com/databricks/cli/pull/5706)).
 * `databricks aitools install` is now plugin-first: it installs the Databricks plugin through each agent's own CLI (Claude Code, Codex, GitHub Copilot) instead of copying raw skill files. Agents without a plugin (OpenCode, Antigravity) still get skill files, and Cursor prints the `/add-plugin databricks` step. Use `--skills-only` to force raw skill files for every agent, or `--path <dir>` to write skills to a directory ([#5738](https://github.com/databricks/cli/pull/5738)).
 * `databricks labs list` now only shows projects that can be installed ([#5560](https://github.com/databricks/cli/pull/5560)).

### Bundles

 * direct: Fixed persistent drift on `model_serving_endpoints` caused by the `traffic_config` field ([#5708](https://github.com/databricks/cli/pull/5708)).
 * direct: Fix spurious update when `apply_policy_default_values: true` is set on job task, for-each-task, or job cluster new_cluster ([#5731](https://github.com/databricks/cli/pull/5731)). Also fix spurious updates for for-each-task clusters due to missing backend defaults for `data_security_mode`, `node_type_id`, `driver_node_type_id`, `driver_instance_pool_id`, `enable_elastic_disk`, and `enable_local_disk_encryption`.
 * direct: Cluster resize now falls back to regular update if resize fails due to `INVALID_STATE` ([#5716](https://github.com/databricks/cli/pull/5716)).
 * `bundle generate dashboard` now honors the `--key` flag when naming the generated resource, and rejects combining `--existing-path`, `--existing-id`, and `--resource` instead of silently ignoring all but one ([#5492](https://github.com/databricks/cli/pull/5492)).
 * Fixed `bundle deployment migrate` failing on `model_serving_endpoints`/`database_instances` with permissions (regression since v1.5.0) ([#5775](https://github.com/databricks/cli/pull/5775)).
 * After a terraform deploy, the CLI now dry-runs a migration to the direct engine (writing nothing locally or remotely) and reports the outcome via telemetry, warning if the migration could not be completed ([#5797](https://github.com/databricks/cli/pull/5797)).

### Dependency updates
 * Bump `github.com/databricks/databricks-sdk-go` from v0.147.0 to v0.152.0 ([#5773](https://github.com/databricks/cli/pull/5773)).
 * Bump Terraform provider from v1.118.0 to v1.120.0 ([#5792](https://github.com/databricks/cli/pull/5792)).


## Release v1.5.0 (2026-06-24)

### CLI
* `workspace export-dir` no longer aborts when a workspace object's name is not a legal local filename (e.g. a notebook named `New Notebook 2026-05-04 13:54:24` whose `:` is illegal on Windows). Such files are now exported under a sanitized name with a warning and the export completes ([#5171](https://github.com/databricks/cli/issues/5171)).
* `ssh connect` now opens an interactive `bash` login shell by default instead of the compute image's default `/bin/sh`, falling back gracefully when `bash` is unavailable. Passing an explicit remote command (`-- <cmd>`) is unaffected ([#5687](https://github.com/databricks/cli/pull/5687)).
* `ssh connect` interactive sessions now start in the user's workspace home folder (`/Workspace/Users/<email>`) instead of the OS home directory, falling back to the OS home when that folder is unavailable ([#5688](https://github.com/databricks/cli/pull/5688)).

### Bundles
* Add documentation for the common bundle resource fields `permissions`, `lifecycle`, and `grants` in the JSON schema, so they surface in editor completions and the docs.
* `bundle run` now prints the modern job run URL (`/jobs/<id>/runs/<id>`) so that non-admin users permitted to view the run are taken to the run instead of the workspace homepage.
* References to a registered model's `registered_model_id` now resolve under the direct engine, matching Terraform behavior ([#5621](https://github.com/databricks/cli/pull/5621)).
* Fix missing field descriptions in the bundle JSON schema for fields whose upstream API docs arrived after the field was first annotated (e.g. `vector_search_endpoints.*.target_qps`); stale placeholder markers no longer hide them ([#5588](https://github.com/databricks/cli/pull/5588)).
* Fix `bundle deploy --plan` dropping a `postgres_role`'s `role_id`, which caused the role to be recreated on the next deploy ([#5672](https://github.com/databricks/cli/pull/5672)).
* direct: Fix spurious cluster recreate when `apply_policy_default_values: true` is set ([#5693](https://github.com/databricks/cli/pull/5693)).
* direct: New 'deployment migrate' implementation that parses terraform state instead of fetching resources state from the backend ([#5399](https://github.com/databricks/cli/pull/5399)).

### Dependency updates
* Bump `github.com/databricks/databricks-sdk-go` from v0.141.0 to v0.147.0 ([#5636](https://github.com/databricks/cli/pull/5636)).
* Bump Terraform provider from v1.117.0 to v1.118.0 ([#5637](https://github.com/databricks/cli/pull/5637)).


## Release v1.4.0 (2026-06-17)

### CLI
* Improved error messages for `ssh connect`: when an SSH connection attempt fails, the client now fetches and prints the server's recent error logs ([#5555](https://github.com/databricks/cli/pull/5555)).
* Increase the SSH server startup timeout from 10 to 45 minutes when a GPU accelerator is requested via `databricks ssh connect --accelerator` ([#5569](https://github.com/databricks/cli/pull/5569)).
* Fix authentication falling back to the default profile in `.databrickscfg` when a host is already configured via the environment (e.g. `DATABRICKS_HOST` with `DATABRICKS_TOKEN`) ([#5616](https://github.com/databricks/cli/pull/5616)).
* ssh: fix opening remote environment in Cursor, which previously hung on default-extension install and never opened the editor ([#5619](https://github.com/databricks/cli/pull/5619)).
* Improve the error shown when `databricks labs install` cannot find a project's `labs.yml`: the message now explains that either the requested version does not exist or the project is not installable with the CLI, and links to the repository ([#5559](https://github.com/databricks/cli/pull/5559)).

### Bundles
* Remove API enum values and types that are still in development from the `databricks-bundles` Python package; these were never accepted by the backend ([#5484](https://github.com/databricks/cli/pull/5484)).
* direct: Fix resolving a resource reference that is used more than once within the same field ([#5558](https://github.com/databricks/cli/pull/5558)).
* Bundle variable references now accept Unicode letters in path segments (e.g. `${var.变量}`). ([#5532](https://github.com/databricks/cli/pull/5532))
* Ignore remote changes for vector search direct_access_index_spec.schema_json to prevent drift when the backend normalizes the schema ([#5481](https://github.com/databricks/cli/pull/5481)).
* Remove hidden, never-functional `--existing-dashboard-id`, `--existing-dashboard-path`, `--existing-alert-id`, and `--existing-genie-space-id` alias flags from `bundle generate`; use the documented `--existing-id` / `--existing-path` flags instead ([#5591](https://github.com/databricks/cli/pull/5591)).
* engine/direct: Fix WAL corruption after two consecutive failed deploys ([#5606](https://github.com/databricks/cli/pull/5606)).
* engine/direct: Don't open the deployment state WAL when a deploy's plan fails ([#5607](https://github.com/databricks/cli/pull/5607)).
* Ignore unity catalog managed schema property defaults to avoid unnecessary drift ([#5195](https://github.com/databricks/cli/pull/5195)).
* Add `postgres_roles` and `postgres_databases` resources to create Postgres roles and databases on a Lakebase branch ([#5467](https://github.com/databricks/cli/pull/5467), [#5627](https://github.com/databricks/cli/pull/5627)).
* direct: Stop spurious recreate/rename on redeploy when the backend normalizes a resource's name-based ID (e.g. Unity Catalog lowercasing a schema or volume name) ([#5599](https://github.com/databricks/cli/pull/5599)).
* Fix the generated pipeline README to suggest `databricks bundle run <pipeline> --refresh <table>` for running a single transformation; the previously documented `--select` flag is not supported by `bundle run` ([#5252](https://github.com/databricks/cli/issues/5252)).


## Release v1.3.0 (2026-06-10)

### Notable Changes
* The `direct` deployment engine is now Generally Available and the default for new deployments. To opt out, set `engine: terraform` under `bundle` in your `databricks.yml` or set `DATABRICKS_BUNDLE_ENGINE=terraform`. Existing deployments keep their current engine; see https://docs.databricks.com/aws/en/dev-tools/bundles/direct to migrate.

### CLI
* Added the `databricks quickstart` command, a short introduction to the CLI that prints a human-friendly guide interactively and an agent-oriented version when run non-interactively ([#5464](https://github.com/databricks/cli/pull/5464)).
* Add `databricks version --check` to report whether a newer CLI version is available and print the upgrade command for the detected install method ([#5469](https://github.com/databricks/cli/pull/5469)).
* `databricks auth describe` now verifies credentials against both the workspace and account endpoints before reporting a failure, fixing false "Unable to authenticate" errors for account console profiles ([#5479](https://github.com/databricks/cli/issues/5479)).
* `databricks auth login` no longer prompts for workspace selection when logging in to an account console host (`https://accounts.*`). Pass `--workspace-id` explicitly to store a workspace ID on such a profile ([#5504](https://github.com/databricks/cli/pull/5504)).
* `databricks auth profiles --skip-validate` no longer makes any network calls; the host metadata fetch is skipped along with validation ([#5530](https://github.com/databricks/cli/pull/5530)).

### Bundles
* Set the default `data_security_mode` to `DATA_SECURITY_MODE_AUTO` in bundle templates ([#5452](https://github.com/databricks/cli/pull/5452)).
* Mark vector search index index_subtype as backend_default to prevent drift after deployment ([#5454](https://github.com/databricks/cli/pull/5454)).
* `bundle deployment migrate`: handle resources added to or removed from `databricks.yml` since the last Terraform deploy ([#5463](https://github.com/databricks/cli/pull/5463)).
* Add the `genie_spaces` bundle resource for managing Databricks Genie spaces as code, plus `bundle generate genie-space` to import an existing space. Direct deployment engine only ([#5282](https://github.com/databricks/cli/pull/5282)).
* Fix spurious recreate of schemas and volumes whose names use mixed case ([#5531](https://github.com/databricks/cli/pull/5531)).


## Release v1.2.1 (2026-06-04)

### Bundles
* direct: Fix updating the apps after the Go SDK upgrade ([#5444](https://github.com/databricks/cli/pull/5444))


## Release v1.2.0 (2026-06-04)

### CLI
* `experimental open` now opens every DABs resource type that has a workspace URL, picking up `catalogs`, `schemas`, `volumes`, `database_instances`, `database_catalogs`, `synced_database_tables`, `postgres_catalogs`, `postgres_synced_tables`, `quality_monitors`, `vector_search_endpoints`, and `vector_search_indexes` ([#5346](https://github.com/databricks/cli/pull/5346)).

### Bundles
* Retry transient HTTP 5xx and 408 errors in direct deployment engine ([#5349](https://github.com/databricks/cli/pull/5349), [#5364](https://github.com/databricks/cli/pull/5364)).
* Preserve `.designer.ipynb` suffix when translating notebook task paths so Lakeflow Designer files referenced from a `notebook_task` resolve correctly in the workspace ([#5370](https://github.com/databricks/cli/pull/5370)).
* Fix script output dropping last line without trailing newline ([#4995](https://github.com/databricks/cli/pull/4995)).
* engine/direct: Add `--select` flag to `bundle plan` and `bundle deploy` to plan/deploy a subset of resources (e.g. `--select my_job` or `--select jobs.my_job`); resources referenced by the selection are included transitively ([#5413](https://github.com/databricks/cli/pull/5413)).
* Support `purge_on_delete: true` on `postgres_projects` so bundles can hard-delete a Lakebase project on destroy (skipping the soft-delete retention window) ([#5414](https://github.com/databricks/cli/pull/5414)).
* Support terraform references in direct engine ([#5392](https://github.com/databricks/cli/pull/5392))
* Support lifecycle.started for SQL warehouses ([#5348](https://github.com/databricks/cli/pull/5348))

### Dependency updates
* Bump Go toolchain to 1.26.4 ([#5420](https://github.com/databricks/cli/pull/5420)).
* Bump `github.com/databricks/databricks-sdk-go` from v0.136.0 to v0.141.0 ([#5361](https://github.com/databricks/cli/pull/5361))
* Bump Terraform provider from v1.115.0 to v1.117.0 ([#5421](https://github.com/databricks/cli/pull/5421))


## Release v1.1.0 (2026-05-27)

### Bundles
* The error reported when a direct-only resource (catalogs, external locations, vector search endpoints) is used with the terraform engine now also suggests setting `bundle.engine: direct` in `databricks.yml`, in addition to the `DATABRICKS_BUNDLE_ENGINE` environment variable ([#5295](https://github.com/databricks/cli/pull/5295)).

* Added `vector_search_indexes` as a bundle resource (direct engine only). Supports UC grants and prompts for confirmation on recreate or delete since both are destructive ([#5123](https://github.com/databricks/cli/pull/5123)).

### Dependency updates

* Bump Go toolchain to 1.26.3 ([#5302](https://github.com/databricks/cli/pull/5302)).
* Bump `github.com/databricks/databricks-sdk-go` from v0.132.0 to v0.136.0.


## Release v1.0.0 (2026-05-21)

### Notable Changes

* The Databricks CLI is now generally available with version v1.0.0 as the first major release 🚀. From this version on, the CLI follows semantic versioning (see [README](README.md)). This change does not impact DABs or other existing commands beyond the changes listed below.
* The 0.299.x line continues to receive security-critical patches through May 20, 2027; see [SECURITY](SECURITY.md) for the support policy.
* Starting with v1.0.0, the CLI will use [immutable release tags](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases) to increase security against supply chain attacks.
* Breaking change: OAuth tokens for interactive logins (`auth_type = databricks-cli`) are now stored in the OS-native secure store by default (Keychain on macOS, Credential Manager on Windows, Secret Service on Linux) instead of `~/.databricks/token-cache.json`. After upgrading, run `databricks auth login` once per profile to re-authenticate; cached tokens from older versions are not migrated. To keep the previous file-backed storage, set `DATABRICKS_AUTH_STORAGE=plaintext` or add `auth_storage = plaintext` under `[__settings__]` in `~/.databrickscfg` (the env var takes precedence over the config setting), then re-run `databricks auth login`. On systems where the OS keyring is not reachable (e.g. Linux containers without a D-Bus session bus), the CLI transparently falls back to the file cache when reading tokens so legacy `token-cache.json` entries remain accessible without manual configuration.

### CLI

* Added `databricks aitools` command group for installing Databricks skills into your coding agents (Claude Code, Cursor, Codex CLI, OpenCode, GitHub Copilot, Antigravity). Skills are fetched from [github.com/databricks/databricks-agent-skills](https://github.com/databricks/databricks-agent-skills) and either symlinked into each agent's skills directory or copied into the current project. Use `databricks aitools install` to set up, `update` to pull newer versions, `list` to see what's available, and `uninstall` to remove them. Pick where they go with `--scope=project|global` (`--scope=both` is accepted on `update` and `list`).
* `[__settings__].default_profile` is now consulted as a fallback by `databricks api`, `databricks auth token`, and bundle commands when neither `--profile` nor `DATABRICKS_CONFIG_PROFILE` is set. `databricks auth token` continues to give precedence to `DATABRICKS_HOST` over `default_profile`. For bundle commands, `default_profile` only applies when the bundle does not pin its own `workspace.host`.
* Fixed bug where auth commands did not load the DEFAULT profile properly during auth where type is `databricks-cli`.
* `databricks workspace import-dir` now skips `.git`, `.databricks`, and `node_modules` directories during recursive imports. To import one of these directories deliberately, pass it as `SOURCE_PATH` ([#5118](https://github.com/databricks/cli/pull/5118)).
* `databricks postgres create-role --help` now documents the `--json` body shape and rejects the common mistake of wrapping the body in `{"role": ...}` client-side with a hint pointing at the correct shape ([#5111](https://github.com/databricks/cli/pull/5111)).
* `databricks aitools list` honors `--output json`, emitting a structured `{release, skills[...], summary{}}` document so coding agents and CI can consume the skill/version/installation matrix without scraping the tabular text output ([#5233](https://github.com/databricks/cli/pull/5233)).

### Bundles
* Make sure warnings asking for approval are understood by agents ([#5239](https://github.com/databricks/cli/pull/5239))
* Support `replace_existing: true` on `postgres_branches` and `postgres_endpoints` so bundles can manage the implicitly-created production branch and primary read-write endpoint of a Lakebase project.
* Add `postgres_catalogs` resource to bind a Unity Catalog catalog to a Postgres database on a Lakebase Autoscaling branch ([#5265](https://github.com/databricks/cli/pull/5265)).
* Add `postgres_synced_tables` resource to sync a Unity Catalog Delta table into a Postgres table on a Lakebase Autoscaling branch ([#5268](https://github.com/databricks/cli/pull/5268)).
* engine/direct: Changes to state file now persisted to .wal file right away instead of being saved in the end ([#5149](https://github.com/databricks/cli/pull/5149))


## Release v0.299.2 (2026-05-13)

### Notable Changes
* Breaking change: `vector_search_endpoints` renamed `min_qps` to `target_qps` in DABs configuration and the `vector-search-endpoints` commands, following the SDK rename in v0.131.0. Update any `databricks.yml` using `min_qps:` to `target_qps:` and any CLI invocations using `--min-qps` to `--target-qps`.

### CLI

* `auth login` no longer falls back to plaintext when the OS keyring is reachable but locked. The unlock prompt shown by the probe now runs in parallel with the OAuth flow, and the token is stored in the keyring once the user has typed their password.
* `databricks auth describe` now reports where U2M (`databricks-cli`) tokens are stored: `plaintext` (`~/.databricks/token-cache.json`) or `secure` (OS keyring), and the source of the choice (env var, config setting, or default).
* Marked the default profile in the interactive pickers shown by `databricks auth switch`, `databricks auth logout`, `databricks auth token`, and `databricks auth login`, and moved it to the top of the list. `databricks auth login` and `databricks auth logout` now offer the same selectors as `databricks auth token` and `databricks auth switch` respectively.
* The interactive auth profile pickers now start in search mode so typing immediately filters the list, and the action entries (`+ Create a new profile`, `→ Enter a host URL manually`) are visually distinct from real profiles and stay visible regardless of the search query.
* Shortened the host prompt label shown after `→ Enter a host URL manually` in `databricks auth login` so the prompt no longer leaves stale lines on screen when typing or pasting a host URL.

### Bundles
* Stop applying `presets.name_prefix` (and the dev-mode `[dev <user>]` rename) to `vector_search_endpoints` ([#5209](https://github.com/databricks/cli/pull/5209)).

* Fix `bundle generate` job to preserve nested notebook directory structure ([#4596](https://github.com/databricks/cli/pull/4596))
* Propagate authentication environment (including `DATABRICKS_CONFIG_PROFILE`) to the `experimental.python` subprocess so bundle validate/deploy no longer fails with a multi-profile host ambiguity error when several profiles in `~/.databrickscfg` share the same host.
* Fixed `--force-pull` on `bundle summary` and `bundle open` so the flag bypasses the local state cache and reads state from the workspace.

### Dependency updates

* Bump Go toolchain to 1.25.10 ([#5213](https://github.com/databricks/cli/pull/5213)).
* Bump `github.com/databricks/databricks-sdk-go` from v0.128.0 to v0.132.0.
* Bump Terraform provider to v1.115.0.


## Release v0.299.1 (2026-05-07)

### CLI

* `databricks api` now works against unified hosts. Adds `--account` to scope a call to the account API and `--workspace-id` to override the workspace routing identifier per call. A `?o=<workspace-id>` query parameter on the path (the SPOG URL convention used by the Databricks UI) is also recognized as a per-call workspace override, so URLs pasted from the browser route correctly.
* JSON output for single objects now uses standard `"key": "value"` spacing (matching list output and `encoding/json` defaults).

### Bundles
* Validate that resource keys do not contain variable references ([#5169](https://github.com/databricks/cli/pull/5169))
* engine/direct: Drop the deployment state entry on a recreate before the follow-up `Create`, so a `Create` failure no longer leaves a broken state with `invalid state: empty id` on the next `bundle plan` ([#5173](https://github.com/databricks/cli/pull/5173)).
* `bundle debug list-targets`: skip nil entries in the targets map instead of panicking when a target is declared with a null value ([#5203](https://github.com/databricks/cli/pull/5203)).

### Dependency updates

* Added `github.com/jackc/pgx/v5` v5.9.1 (MIT) as a new dependency. Used by an experimental Postgres command added in this release; the package is dormant for users who do not invoke that command.


## Release v0.299.0 (2026-04-29)

### CLI

* Moved file-based OAuth token cache management from the SDK to the CLI. No user-visible change; part of a three-PR sequence that makes the CLI the sole owner of its token cache ([#5056](https://github.com/databricks/cli/pull/5056)).
* Remove the `--experimental-is-unified-host` flag and stop reading `experimental_is_unified_host` from `.databrickscfg` profiles and the `DATABRICKS_EXPERIMENTAL_IS_UNIFIED_HOST` env var. Unified hosts are now detected exclusively from `/.well-known/databricks-config` discovery. The `experimental_is_unified_host` field is retained as a no-op in `databricks.yml` for schema compatibility ([#5047](https://github.com/databricks/cli/pull/5047)).
* Added interactive pagination for list commands that have a row template (jobs, clusters, apps, pipelines, etc.). When stdin, stdout, and stderr are all TTYs, `databricks <resource> list` now streams 50 rows at a time and prompts `[space] more  [enter] all  [q|esc] quit`. ENTER can be interrupted by `q`/`esc`/`Ctrl+C` between pages. Colors and alignment match the existing non-paged output; column widths stay stable across pages. Piped output and `--output json` are unchanged ([#5015](https://github.com/databricks/cli/pull/5015)).
* Added experimental OS-native secure token storage opt-in via `DATABRICKS_AUTH_STORAGE=secure`. Legacy file-backed token storage remains the default ([#5008](https://github.com/databricks/cli/pull/5008), [#5013](https://github.com/databricks/cli/pull/5013)).
* Fixed a panic in `databricks warehouses update-default-warehouse-override` when invoked without all required positional arguments (e.g. picking a warehouse from the interactive drop-down and then hitting an index-out-of-range crash). The command now validates arguments up front and returns a usage error. Fixes [#5070](https://github.com/databricks/cli/issues/5070) via [#5079](https://github.com/databricks/cli/pull/5079).

### Bundles

* Translate relative paths in `alert_task.workspace_path` on job tasks to fully qualified workspace paths, matching the behavior of other task path fields. Applies to both regular tasks and `for_each_task` nested tasks ([#4836](https://github.com/databricks/cli/pull/4836)).

### Dependency updates

* Added `github.com/zalando/go-keyring` as a new dependency (dormant until a later release enables experimental secure-storage for OAuth tokens) ([#5008](https://github.com/databricks/cli/pull/5008)).


## Release v0.298.0 (2026-04-22)

### CLI
* Added `--limit` flag to all paginated list commands for client-side result capping ([#4984](https://github.com/databricks/cli/pull/4984)). On `jobs list` and `jobs list-runs` the former API page-size flag was renamed to `--page-size` (hidden) to avoid collision.
* Accept `yes` in addition to `y` for confirmation prompts, and show `[y/N]` to indicate that no is the default.
* Cache `/.well-known/databricks-config` lookups under `~/.cache/databricks/<version>/host-metadata/` so repeat CLI invocations against the same host skip the ~700ms discovery round trip.
* Deprecated `auth env`. The command is hidden from help listings and prints a deprecation warning to stderr; it will be removed in a future release.

### Bundles
* Remove `experimental-jobs-as-code` template, superseded by `pydabs` ([#4999](https://github.com/databricks/cli/pull/4999)).
* Prompt before destroying or recreating Lakebase resources (database instances, synced database tables, postgres projects and branches) ([#5052](https://github.com/databricks/cli/pull/5052)).
* Treat deleted resources as not running in the `fail-on-active-runs` check ([#5044](https://github.com/databricks/cli/pull/5044)).
* engine/direct: Added support for Vector Search Endpoints ([#4887](https://github.com/databricks/cli/pull/4887)).
* engine/direct: Exclude deploy-only fields (e.g. `lifecycle`) from the Apps update mask so requests that change both `description` and `lifecycle.started` in the same deploy no longer fail with `INVALID_PARAMETER_VALUE` ([#5042](https://github.com/databricks/cli/pull/5042), [#5051](https://github.com/databricks/cli/pull/5051)).
* engine/direct: Fix phantom diffs from `depends_on` reordering in job tasks ([#4990](https://github.com/databricks/cli/pull/4990)).

### Dependency updates
* Bump `github.com/databricks/databricks-sdk-go` from v0.126.0 to v0.128.0 ([#4984](https://github.com/databricks/cli/pull/4984), [#5031](https://github.com/databricks/cli/pull/5031)).
* Bump Go toolchain to 1.25.9 ([#5004](https://github.com/databricks/cli/pull/5004)).


## Release v0.297.2 (2026-04-19)

### Notable Changes
* This release includes a fix for `error downloading Terraform: unable to verify checksums signature: openpgp: key expired` error
observed when running `databricks bundle deploy` command.

### Bundles
* Use hardcoded ArmoredPublicKey for TF binary installation ([#5019](https://github.com/databricks/cli/pull/5019))

## Release v0.297.1 (2026-04-17)

### Dependency updates
* Bump Go toolchain to 1.25.9 ([#5004](https://github.com/databricks/cli/pull/5004))

## Release v0.297.0 (2026-04-15)

### CLI
* Auth commands now accept a profile name as a positional argument ([#4840](https://github.com/databricks/cli/pull/4840))

* Add `auth logout` command for clearing cached OAuth tokens and optionally removing profiles ([#4613](https://github.com/databricks/cli/pull/4613), [#4616](https://github.com/databricks/cli/pull/4616), [#4647](https://github.com/databricks/cli/pull/4647))

### Bundles
* Added support for lifecycle.started option for apps ([#4672](https://github.com/databricks/cli/pull/4672))
* engine/direct: Fix permissions for resources.models ([#4941](https://github.com/databricks/cli/pull/4941))
* Fix resource references not correctly resolved in apps config section ([#4964](https://github.com/databricks/cli/pull/4964))
* Allow run_as for dashboards with embed_credentials set to false ([#4961](https://github.com/databricks/cli/pull/4961))
* direct: Pass changed fields into update mask for apps instead of wildcard ([#4963](https://github.com/databricks/cli/pull/4963))
* engine/direct: Fix deploy of configurations with dots in maps keys ([#4977](https://github.com/databricks/cli/pull/4977))


## Release v0.296.0 (2026-04-08)

### Notable Changes
* Direct deployment engine for DABs is now in Public Preview. Documentation at [docs/direct.md](docs/direct.md).

### CLI
* Auth commands now error when --profile and --host conflict ([#4841](https://github.com/databricks/cli/pull/4841))
* Add `--force-refresh` flag to `databricks auth token` to force a token refresh even when the cached token is still valid ([#4767](https://github.com/databricks/cli/pull/4767))

### Bundles
* Deduplicate grant entries with duplicate principals or privileges during initialization ([#4801](https://github.com/databricks/cli/pull/4801))
* Fix `bundle deployment bind` to always pull remote state before modifying ([#4892](https://github.com/databricks/cli/pull/4892))
* engine/direct: Fix drift in grants resource due to privilege reordering ([#4794](https://github.com/databricks/cli/pull/4794))
* engine/direct: Fix 400 error when deploying grants with ALL_PRIVILEGES ([#4801](https://github.com/databricks/cli/pull/4801))
* engine/direct: Fix unwanted recreation of secret scopes when scope_backend_type is not set ([#4834](https://github.com/databricks/cli/pull/4834))
* engine/direct: Fix bind and unbind for non-Terraform resources ([#4850](https://github.com/databricks/cli/pull/4850))
* engine/direct: Fix deploying removed principals ([#4824](https://github.com/databricks/cli/pull/4824))
* engine/direct: Fix secret scope permissions migration from Terraform to Direct engine ([#4866](https://github.com/databricks/cli/pull/4866))


## Release v0.295.0 (2026-03-18)

### Notable Changes

* Databricks Asset Bundles have been renamed to Declarative Automation Bundles (DABs). This is a non-breaking change; no code or configuration modifications are required. See the [FAQ](https://docs.databricks.com/aws/en/dev-tools/bundles/faqs#why-was-databricks-asset-bundles-renamed-to-declarative-automation-bundles).
* Add `bundle.engine` config setting to select the deployment engine (`terraform` or [`direct`](https://docs.databricks.com/aws/en/dev-tools/bundles/direct)). The `bundle.engine` setting takes precedence over the `DATABRICKS_BUNDLE_ENGINE` environment variable. When the configured engine doesn't match existing deployment state, a warning is issued and the existing engine is used ([#4749](https://github.com/databricks/cli/pull/4749), [#4782](https://github.com/databricks/cli/pull/4782))

### CLI
* Add `databricks auth switch` command for setting the default profile ([#4651](https://github.com/databricks/cli/pull/4651))
* Add positional argument support to `auth logout` ([#4744](https://github.com/databricks/cli/pull/4744))
* Strip trailing slash from host in `auth login`, `auth token`, and `configure` commands ([#4633](https://github.com/databricks/cli/pull/4633))

### Bundles
* Standardize `personal_schemas` enum across bundle templates ([#4401](https://github.com/databricks/cli/pull/4401))
* engine/direct: Fix permanent drift on experiment name field ([#4627](https://github.com/databricks/cli/pull/4627))
* engine/direct: Fix permissions state path to match input config schema ([#4703](https://github.com/databricks/cli/pull/4703))
* Add default project name and success message to default-scala template ([#4661](https://github.com/databricks/cli/pull/4661))
* Skip enum validation for unresolved variable references ([#4752](https://github.com/databricks/cli/pull/4752))
* engine/direct: Support references to/from grants ([#4774](https://github.com/databricks/cli/pull/4774))


## Release v0.294.0 (2026-03-12)

### Bundles
* Modify grants to use SDK types ([#4666](https://github.com/databricks/cli/pull/4666))
* Modify permissions to use SDK types where available. This makes DABs validate permission levels, producing a warning on the unknown ones ([#4686](https://github.com/databricks/cli/pull/4686))

### Dependency updates
* Bump databricks-sdk-go from v0.112.0 to v0.119.0 ([#4631](https://github.com/databricks/cli/pull/4631), [#4695](https://github.com/databricks/cli/pull/4695))


## Release v0.293.0 (2026-03-12)

⚠️ v0.293.0 (2026-03-12) is the same as v0.292.0 (2026-03-05) ⚠️

An issue in our release pipeline caused v0.293.0 to be released off the same Git commit as v0.292.0.


## Release v0.292.0 (2026-03-05)

### Bundles
* Added permissions support for Lakebase Database projects ([#4626](https://github.com/databricks/cli/pull/4626))


## Release v0.291.0 (2026-03-04)

### Bundles
* Validate that either source_code_path or git_source is set for apps ([#4632](https://github.com/databricks/cli/pull/4632))
* direct: model_serving_endpoints: ignore budget_policy_id, rate_limits changes in the plan. Previously they were ignored as well but action as "update". ([#4638](https://github.com/databricks/cli/pull/4638))


## Release v0.290.1 (2026-02-26)

### CLI
* Return clear error when `auth token` is used with M2M profile ([#4594](https://github.com/databricks/cli/pull/4594))
* Pin `apps init` to Appkit `template-v0.11.0` by default ([#4585](https://github.com/databricks/cli/pull/4585))
* Pin Agent Skills installer to v0.1.1 ([#4609](https://github.com/databricks/cli/pull/4609))

### Bundles
* direct: Use async Update API for Apps update ([#4607](https://github.com/databricks/cli/pull/4607))
* Proactively create the resource path for dashboards ([#4608](https://github.com/databricks/cli/pull/4608))


## Release v0.290.0 (2026-02-26)

### CLI
* Add `completion install`, `uninstall`, and `status` subcommands ([#4581](https://github.com/databricks/cli/pull/4581))
* Wire profile name through CLI ToOAuthArgument for profile-based cache keys ([#4562](https://github.com/databricks/cli/pull/4562))
* Add host disambiguation and positional profile support to auth token ([#4574](https://github.com/databricks/cli/pull/4574))
* Update error messages to suggest 'databricks auth login' ([#4587](https://github.com/databricks/cli/pull/4587))
* Resolve --host to matching profile for token cache lookup ([#4591](https://github.com/databricks/cli/pull/4591))
* Improve auth token UX: profile selection and better empty-state handling ([#4584(https://github.com/databricks/cli/pull/4584)

### Bundles
* Added support for git_source and git_repository for Apps ([#4538](https://github.com/databricks/cli/pull/4538))

### Dependency updates
* Upgrade TF provider to 1.109.0 ([#4561](https://github.com/databricks/cli/pull/4561))
* Upgrade Go SDK to v0.110.0 ([#4552](https://github.com/databricks/cli/pull/4552))

### API Changes
* Bump databricks-sdk-go from v0.111.0 to v0.112.0.


## Release v0.289.1 (2026-02-19)

### Internal:
* Pin docker version to fix release process.


## Release v0.289.0 (2026-02-19)

### CLI
* Make auth profiles respect DATABRICKS_CLI_PATH env var ([#4467](https://github.com/databricks/cli/pull/4467))
* Fix arrow key navigation in prompts on Windows ([#4501](https://github.com/databricks/cli/pull/4501))

### Bundles
* Log artifact build output in debug mode ([#4208](https://github.com/databricks/cli/pull/4208))
* Fix bundle init not working in Azure Government ([#4286](https://github.com/databricks/cli/pull/4286))
* Allow single and double quotes in environment dependencies ([#4511](https://github.com/databricks/cli/pull/4511))
* Use purge option when deleting alerts ([#4505](https://github.com/databricks/cli/pull/4505))
* engine/direct: Replace server_side_default with more precise backend_default rule in bundle plan ([#4490](https://github.com/databricks/cli/pull/4490))
* engine/direct: Extend pipelines recreate_on_changes configuration ([#4499](https://github.com/databricks/cli/pull/4499))
* engine/direct: Added support for UC external locations (direct only) ([#4484](https://github.com/databricks/cli/pull/4484))

### Dependency updates
* Upgrade Go SDK to v0.106.0 ([#4486](https://github.com/databricks/cli/pull/4486))
* Upgrade Terraform provider to v1.106.0 ([#4542](https://github.com/databricks/cli/pull/4542))
* Upgrade Go to 1.25.7 ([#4547](https://github.com/databricks/cli/pull/4547))


## Release v0.288.0 (2026-02-12)

### Bundles

* Add support for task-level `compute` configuration with hardware accelerators (GPU_1xA10, GPU_8xH100) ([#4457](https://github.com/databricks/cli/pull/4457))

### Dependency updates
* Upgrade Go SDK to 0.104.0 and Terraform provider to 1.105.0 ([#4457](https://github.com/databricks/cli/pull/4457))


## Release v0.287.0 (2026-02-05)

### CLI

* Add Lakebase Autoscaling support to `psql` command ([#4399](https://github.com/databricks/cli/pull/4399))
* Add `workspace_id` to the profiles command ([#4404](https://github.com/databricks/cli/pull/4404))

### Bundles

* Add support for Lakebase resources (postgres_projects, postgres_branches, postgres_endpoints) ([#4423](https://github.com/databricks/cli/pull/4423))
* Add missing values to SchemaGrantPrivilege enum ([#4380](https://github.com/databricks/cli/pull/4380))
* Added support for UC catalogs (only in direct mode) ([#4342](https://github.com/databricks/cli/pull/4342))
* engine/direct: Fix updates to fields being ignored for database_catalogs, synced_database_tables ([#4388](https://github.com/databricks/cli/pull/4388))
* engine/direct: Fix migration for database_instances, database_catalog, synced_database_tables ([#4424](https://github.com/databricks/cli/pull/4424))
* Show warning message if valueFrom is used instead of value_from in app config section ([$4429](https://github.com/databricks/cli/pull/4429))


## Release v0.286.0 (2026-01-28)

### CLI
* Improve performance of `databricks fs cp` command by parallelizing file uploads when
  copying directories with the `--recursive` flag. ([#4132](https://github.com/databricks/cli/pull/4132))

### Bundles
* Fix: Support trigger_pause_status preset in alerts ([#4323](https://github.com/databricks/cli/pull/4323))


## Release v0.285.0 (2026-01-22)

### Dependency updates
* Upgrade to Go SDK 0.100.0 ([#4352](https://github.com/databricks/cli/pull/4352))
* Upgrade TF provider to 1.104.0 ([#4354](https://github.com/databricks/cli/pull/4354))


## Release v0.284.0 (2026-01-21)

### Bundles
* Pass additional Azure DevOps `SYSTEM_*` environment variables to Terraform for OIDC authentication: `SYSTEM_COLLECTIONURI`, `SYSTEM_DEFINITIONID`, `SYSTEM_HOSTTYPE`, `SYSTEM_JOBID`, `SYSTEM_TEAMPROJECT` ([#4318](https://github.com/databricks/cli/pull/4318))
* Add support for valueFrom property (similar to app.yaml) inside Apps config field in bundle configuration ([#4297](https://github.com/databricks/cli/pull/4297))
* engine/direct: Support bind & unbind. ([#4279](https://github.com/databricks/cli/pull/4279))
* engine/direct: Ignore changes between nulls and empty slices/maps ([#4313](https://github.com/databricks/cli/pull/4313))
* engine/direct: Ignore changes between nulls and empty structs ([#4338](https://github.com/databricks/cli/pull/4338))
* On terraform `bundle plan -o json` will no longer include plan_version key, it's intended for direct engine only ([#4314](https://github.com/databricks/cli/pull/4314))


## Release v0.283.0 (2026-01-14)

### Notable Changes
* Bundle commands now cache the user's account details to improve command latency.
To disable this, set the environment variable DATABRICKS_CACHE_ENABLED to false.

### CLI
* Add commands to pipelines command group ([#4275](https://github.com/databricks/cli/pull/4275))

### Bundles
* Add support for configuring app.yaml options for apps via bundle config ([#4271](https://github.com/databricks/cli/pull/4271))
* Enable caching user identity by default ([#4202](https://github.com/databricks/cli/pull/4202))
* Do not show single node warning when is_single_node option is explicitly set ([#4272](https://github.com/databricks/cli/pull/4272))
* Fix false positive folder permission warnings and make them more actionable ([#4216](https://github.com/databricks/cli/pull/4216))
* Pass additional Azure DevOps system variables ([#4236](https://github.com/databricks/cli/pull/4236))
* Replace Black formatter with Ruff in Python bundle templates for faster, all-in-one linting and formatting ([#4196](https://github.com/databricks/cli/pull/4196))
* engine/direct: support quality monitors ([#4278](https://github.com/databricks/cli/pull/4278))
* Improve folder permissions warning ([#4216](https://github.com/databricks/cli/pull/4216))

### Dependency updates
* Upgrade TF provider to 1.102.0 ([#4235](https://github.com/databricks/cli/pull/4235))
* Upgrade Go SDK to 0.96.0 ([#4206](https://github.com/databricks/cli/pull/4206))


## Release v0.282.0 (2026-01-08)

### Notable Changes
* engine/direct: New plan format (v2) ([#4201](https://github.com/databricks/cli/pull/4201))

### CLI
* Skip non-exportable objects (e.g., `MLFLOW_EXPERIMENT`) during `workspace export-dir` instead of failing ([#4101](https://github.com/databricks/cli/pull/4101))

### Bundles
* Allow `domain_friendly_name` to be used in `name_prefix` in development mode ([#4173](https://github.com/databricks/cli/pull/4173))
* Add missing schema grants privileges ([#4139](https://github.com/databricks/cli/pull/4139))
* Add support for `bundle generate alert` command ([#4108](https://github.com/databricks/cli/pull/4108))
* Add support for `.dbalert.json` files ([#3602](https://github.com/databricks/cli/pull/3602))
* Pass `SYSTEM_TEAMFOUNDATIONCOLLECTIONURI` from env to the Terraform provider for Azure DevOps OIDC auth ([#4169](https://github.com/databricks/cli/pull/4169))
* Add `ipykernel` to the `default` template to enable Databricks Connect notebooks in Cursor/VS Code ([#4164](https://github.com/databricks/cli/pull/4164))
* Add interactive SQL warehouse picker to `default-sql` and `dbt-sql` bundle templates ([#4170](https://github.com/databricks/cli/pull/4170))
* Add `name`, `target` and `mode` fields to the deployment metadata file ([#4180](https://github.com/databricks/cli/pull/4180))
* engine/direct: Fix app deployment failure when app is in `DELETING` state ([#4176](https://github.com/databricks/cli/pull/4176))
* engine/direct: Changes in config that match remote changes no longer trigger an update ([#4201](https://github.com/databricks/cli/pull/4201))


## Release v0.281.0 (2025-12-18)

### CLI
* Fix lakeview publish to default `embed_credentials` to false ([#4066](https://github.com/databricks/cli/pull/4066))

### Bundles
* Add support for configurable catalog/schema for dashboards ([#4130](https://github.com/databricks/cli/pull/4130))
* Pass SYSTEM\_ACCESSTOKEN from env to the Terraform provider ([#4135](https://github.com/databricks/cli/pull/4135))
* `bundle deployment migrate`: when running `bundle plan` propagate `-var` arguments.
* engine/direct: New option --plan to `bundle deploy` to deploy previously saved plan (saved plan with `bundle plan -o json`) ([#4134](https://github.com/databricks/cli/pull/4134))
* engine/direct: Fix dependency-ordered deletion by persisting depends\_on in state ([#4105](https://github.com/databricks/cli/pull/4105))

### Dependency updates
* Upgrade Go SDK to 0.94.0 ([#4148](https://github.com/databricks/cli/pull/4148))
* Upgrade Terraform provider to 1.100.0 ([#4150](https://github.com/databricks/cli/pull/4150))


## Release v0.280.0 (2025-12-10)

### Bundles
* Fixed changing the source for the SQL task from GIT to WORKSPACE ([#4114](https://github.com/databricks/cli/pull/4114))
* `bundle deployment migrate` will now run a plan before migration to check if deployment was done ([#4088](https://github.com/databricks/cli/pull/4088))
* engine/direct: Increase "serial" in state file after every deployment ([#4115](https://github.com/databricks/cli/pull/4115))

### Dependency updates

* Upgrade Go SDK to 0.93.0 ([#4112](https://github.com/databricks/cli/pull/4112))
* Bump Go toolchain to 1.25.5.


## Release v0.279.0 (2025-12-04)

### Notable Changes
* New deployment engine for DABs that does not require Terraform is available to try in experimental mode. Not recommended for production workloads yet. Documentation at [docs/direct.md](docs/direct.md).

### CLI
* Introduce `databricks apps logs` command to tail app logs from the CLI ([#3908](https://github.com/databricks/cli/pull/3908))

### Bundles
* Add support for alerts to DABs ([#4004](https://github.com/databricks/cli/pull/4004))
* Allow `file://` URIs in job libraries to reference runtime filesystem paths (e.g., JARs pre-installed on clusters via init scripts). These paths are no longer treated as local files to upload. ([#3884](https://github.com/databricks/cli/pull/3884))
* Pipeline catalog changes now trigger in-place updates instead of recreation (Terraform provider v1.98.0 behavior change) ([#4082](https://github.com/databricks/cli/pull/4082))

### Dependency updates
* Bump Terraform provider to v1.98.0 ([#4082](https://github.com/databricks/cli/pull/4082))


## Release v0.278.0 (2025-11-19)

### Dependency updates
* Upgrade Go SDK to 0.91.0 ([#3948](https://github.com/databricks/cli/pull/3948))
* Bump Alpine Linux to 3.22 in the Docker image ([#3942](https://github.com/databricks/cli/pull/3942))

### Bundles
* Update templates to use serverless environment version 4 and matching Python version ([#3897](https://github.com/databricks/cli/pull/3897))
* Add a language prompt to the `default-minimal` template ([#3918](https://github.com/databricks/cli/pull/3918))
* Add `default-scala` template for Scala projects with SBT build configuration and example code ([#3906](https://github.com/databricks/cli/pull/3906))


## Release v0.277.0 (2025-11-13)

### Bundles
* Add `default-minimal` template for users who want a clean slate without sample code ([#3885](https://github.com/databricks/cli/pull/3885))
* Add validation that served_models and served_entities are not used at the same time. Add client side translation logic. ([#3880](https://github.com/databricks/cli/pull/3880))
* Filter out provided permissions, to select a single permissions level per principal ([#3904](https://github.com/databricks/cli/pull/3904)).


## Release v0.276.0 (2025-11-05)

### CLI
* Remove previously added flags from the `jobs create` and `pipelines create` commands. ([#3870](https://github.com/databricks/cli/pull/3870))

### Bundles
* Updated the default-python template to follow the Lakeflow conventions: pipelines as source files, pyproject.toml ([#3712](https://github.com/databricks/cli/pull/3712)).
* Fix a permissions bug adding second IS\_OWNER and causing "The job must have exactly one owner." error. Introduced in 0.274.0. ([#3850](https://github.com/databricks/cli/pull/3850))


## Release v0.275.0 (2025-10-29)

### Notable Changes
* Python support for Databricks Asset Bundles is now generally available.

### CLI
* Remove `inplace` mode for the `--progress-format` flag ([#3811](https://github.com/databricks/cli/pull/3811))
* Remove `json` mode for the `--progress-format` flag ([#3812](https://github.com/databricks/cli/pull/3812))
* Deprecate the `--progress-format` flag ([#3819](https://github.com/databricks/cli/pull/3819))

### Bundles
* Add support for `--bind` flag in `bundle generate` ([#3782](https://github.com/databricks/cli/pull/3782))
* Add `pydabs` template replacing `experimental-jobs-as-code` template ([#3806](https://github.com/databricks/cli/pull/3806))
* You can now use the top-level `python` section instead of `experimental/python` ([#3540](https://github.com/databricks/cli/pull/3540))


## Release v0.274.0 (2025-10-22)

### Bundles
* Fix a panic in TF when it fails to read the job ([#3799](https://github.com/databricks/cli/pull/3799))
* For secret scopes, no longer remove current user's permissions ([#3780](https://github.com/databricks/cli/pull/3780))
* Automatically add owner permissions during bundle initialization, this makes final permissions visible in 'bundle validate -o json' ([#3780](https://github.com/databricks/cli/pull/3780))


## Release v0.273.0 (2025-10-16)

### Notable Changes

* (via Terraform v1.92.0) DABs will no longer try to update pipeline permissions upon pipeline deletion. This fixes PERMISSION\_ERROR upon 'bundle destroy'
  for pipelines that have run\_as setting enabled (described in https://community.databricks.com/t95/data-engineering/dab-dlt-destroy-fails-due-to-ownership-permissions-mismatch/td-p/132101)
  The downside is that if 'permissions:' block is removed from the resource, DABs will not try anymore to restore permissions to just the owner of the pipeline.

### CLI

* Add the `--configure-serverless` flag to `databricks auth login` to configure Databricks Connect to use serverless.

### Dependency updates
* Upgrade Go SDK to 0.82.0 ([#3769](https://github.com/databricks/cli/pull/3769))
* Upgrade TF provider to 1.92.0 ([#3772](https://github.com/databricks/cli/pull/3772))

### Bundles
* Updated the internal lakeflow-pipelines template to use an "src" layout ([#3671](https://github.com/databricks/cli/pull/3671)).
* Fix for pip flags with equal sign being incorrectly treated as local file names ([#3766](https://github.com/databricks/cli/pull/3766))


## Release v0.272.0 (2025-10-08)

### Bundles
* Fix processing short pip flags in environment dependencies ([#3708](https://github.com/databricks/cli/pull/3708))
* Add support for referencing local files in -e pip flag for environment dependencies ([#3708](https://github.com/databricks/cli/pull/3708))
* Add error for when an etag is specified in dashboard configuration. Setting etags was never supported / valid in bundles but now users will see this error during validation rather than deployment. ([#3723](https://github.com/databricks/cli/pull/3723))
* Fix PIP flag processing in pipeline environment dependencies ([#3734](https://github.com/databricks/cli/pull/3734))


## Release v0.271.0 (2025-10-01)

### Bundles
* Added support for a "template_dir" option in the databricks_template_schema.json format. ([#3671](https://github.com/databricks/cli/pull/3671)).
* Remove resources.apps.config section ([#3680](https://github.com/databricks/cli/pull/3680))
* Prompt for serverless compute in `dbt-sql` template (defaults to `yes`) ([#3668](https://github.com/databricks/cli/pull/3668))

### API Changes
* Added `databricks account account-groups-v2` command group.
* Added `databricks account account-iam-v2` command group.
* Added `databricks feature-engineering` command group.
* Added `databricks shares list-shares` command.


## Release v0.270.0 (2025-09-24)

### Notable Changes
* Add 'databricks bundle plan' command. This command shows the deployment plan for the current bundle configuration without making any changes. ([#3530](https://github.com/databricks/cli/pull/3530))

### Bundles
* Add 'databricks bundle plan' command ([#3530](https://github.com/databricks/cli/pull/3530))
* Add new Lakeflow Pipelines support for bundle generate ([#3568](https://github.com/databricks/cli/pull/3568))
* Fix bundle deploy to not update permissions or grants for unbound resources ([#3642](https://github.com/databricks/cli/pull/3642))
* Introduce new bundle variable: `${workspace.current_user.domain_friendly_name}` ([#3623](https://github.com/databricks/cli/pull/3623))
* Improve the output of bundle run when bundle is not deployed ([#3652](https://github.com/databricks/cli/pull/3652))


## Release v0.269.0 (2025-09-17)

### Bundles
* Fix checkForPreventDestroy to check all resources if some does not have prevent_destroy set ([#3615](https://github.com/databricks/cli/pull/3615))


## Release v0.268.0 (2025-09-10)

### Bundles
* Add support for schemas in Python support ([#3389])(https://github.com/databricks/cli/pull/3389))

* Updated templates to use the new "environment_version" property instead of the deprecated "client" property ([#3554](https://github.com/databricks/cli/pull/3554)).


## Release v0.267.0 (2025-09-03)

### CLI
* Introduce retries to `databricks psql` command ([#3492](https://github.com/databricks/cli/pull/3492))
* Add rule files for coding agents working on the CLI code base ([#3245](https://github.com/databricks/cli/pull/3245))

### Dependency updates
* Upgrade TF provider to 1.88.0 ([#3529](https://github.com/databricks/cli/pull/3529))
* Upgrade Go SDK to 0.82.0

### Bundles
* Update default-python template to make DB Connect work out of the box for unit tests, using uv to install dependencies ([#3254](https://github.com/databricks/cli/pull/3254))
* Add support for `TaskRetryMode` for continuous jobs ([#3529](https://github.com/databricks/cli/pull/3529))
* Add support for specifying database instance as an application resource ([#3529](https://github.com/databricks/cli/pull/3529))
* Allow referencing job libraries outside bundle root without the need to specify sync root ([#2842](https://github.com/databricks/cli/pull/2842))
* Add top level `run_as` support for Lakeflow Declarative Pipelines ([#3307](https://github.com/databricks/cli/pull/3307))
* Add support for `lifecycle prevent_destroy` option ([#3448](https://github.com/databricks/cli/pull/3448))


## Release v0.266.0 (2025-08-27)

### Notable Changes
* Breaking change: DABs now return an error when paths are incorrectly defined relative to the job or
pipeline definition location instead of the configuration file location. Previously, the CLI would show a
warning and fallback to resolving the path relative to the resource location. Users must update their bundle
configurations to define all relative paths relative to the configuration file where the path is specified.
See more details here: ([#3225](https://github.com/databricks/cli/pull/3225))
* Add support volumes in Python support ([#3383])(https://github.com/databricks/cli/pull/3383))

### Bundles
* [Breaking Change] Remove deprecated path fallback mechanism for jobs and pipelines ([#3225](https://github.com/databricks/cli/pull/3225))
* Add support for Lakebase synced database tables in DABs ([#3467](https://github.com/databricks/cli/pull/3467))
* Rename Delta Live Tables to Lakeflow Declarative Pipelines in the default-python template ([#3476](https://github.com/databricks/cli/pull/3476)).
* Fixed bundle init not working on Standard tier ([#3496](https://github.com/databricks/cli/pull/3496))


## Release v0.265.0 (2025-08-21)

### CLI
* Fix "cache: token not found" for auth token command ([#3447](https://github.com/databricks/cli/pull/3447))

### Dependency updates
* Upgrade TF provider to 1.87.0 ([#3430](https://github.com/databricks/cli/pull/3430))
* Upgrade Go SDK to 0.81.0 ([#3449](https://github.com/databricks/cli/pull/3449))

### Bundles
* Add support for Lakebase database instances in DABs ([#3283](https://github.com/databricks/cli/pull/3283))
* Add support for Lakebase database catalogs in DABs ([#3436](https://github.com/databricks/cli/pull/3436))
* Improve error message for SDK/API errors ([#3379](https://github.com/databricks/cli/pull/3379))
* Separate generated classes between jobs and pipelines in Python support ([#3428](https://github.com/databricks/cli/pull/3428))


## Release v0.264.2 (2025-08-14)

### Notable Changes
* Revert ([#3370](https://github.com/databricks/cli/pull/3370)) "Resolve $resources as regular variables if set by user". This breaks deployments due to swapping the order of resolution and preset application.


## Release v0.264.1 (2025-08-14)

### Notable Changes
* Fixed regression in databricks auth login for OAuth redirect URL ([#3417](https://github.com/databricks/cli/pull/3417))

### Bundles
* Add supported enum values to JSON schema for volume grant privileges ([#3395](https://github.com/databricks/cli/pull/3395))


## Release v0.264.0 (2025-08-13)

### Dependency updates
* Upgrade TF provider to 1.86.0 ([#3374](https://github.com/databricks/cli/pull/3374))
* Update Go SDK to 0.79.0 ([#3376](https://github.com/databricks/cli/pull/3376))

### CLI
* Fixed panic when providing a CLI command with an incorrect JSON input ([#3398](https://github.com/databricks/cli/pull/3398))

### Bundles
* Changed logic for resolving `${resources...}` references. Previously this would be done by terraform at deploy time. Now if it references a field that is present in the config, it will be done by DABs during bundle loading ([#3370](https://github.com/databricks/cli/pull/3370))
* Add support for tagging pipelines ([#3086](https://github.com/databricks/cli/pull/3086))
* Add warning for when an invalid value is specified for an enum field ([#3050](https://github.com/databricks/cli/pull/3050))
* Add support for running specified job tasks instead of all job tasks ([#3388](https://github.com/databricks/cli/pull/3388))


## Release v0.263.0 (2025-08-06)

### CLI
* Show "DEFAULT" as the default profile for `databricks auth login` [#3252](https://github.com/databricks/cli/pull/3252)

### Bundles
* Always set default value for source field for tasks if not explicitly set already ([#3359](https://github.com/databricks/cli/pull/3359))
* Fix panic in auto completion handler for bundler run/open. Regression introduced in 0.259.0. [#3358](https://github.com/databricks/cli/pull/3358)
* Fix error propagation in the `bundle generate dashboard` command. Regression introduced in 0.259.0. [#3354](https://github.com/databricks/cli/pull/3354)


## Release v0.262.0 (2025-07-30)

### CLI
* Fixed auth login ignoring DATABRICKS_CONFIG_FILE environmental variable when saving profile ([#3266](https://github.com/databricks/cli/pull/3266))

### Bundles
* Modified run flag validation to allow `--refresh` and `--full-refresh` flags to be used together ([#3300](https://github.com/databricks/cli/pull/3300))
* Fixed bundle generate for not yet deployed apps ([#3319](https://github.com/databricks/cli/pull/3319))
* Respect export format for notebooks on bundle generate ([#3316](https://github.com/databricks/cli/pull/3316))


## Release v0.261.0 (2025-07-23)

### Notable Changes
The following CLI commands now have additional required positional arguments:
* `alerts-v2 update-alert ID UPDATE_MASK` - Update an alert (v2)
* `database update-database-instance NAME UPDATE_MASK` - Update a database instance
* `external-lineage create-external-lineage-relationship SOURCE TARGET` - Create an external lineage relationship
* `external-lineage update-external-lineage-relationship UPDATE_MASK SOURCE TARGET` - Update an external lineage relationship
* `external-metadata update-external-metadata NAME UPDATE_MASK SYSTEM_TYPE ENTITY_TYPE` - Update external metadata
* `feature-store update-online-store NAME UPDATE_MASK CAPACITY` - Update an online store
* `lakeview create-schedule DASHBOARD_ID CRON_SCHEDULE` - Create a schedule
* `lakeview create-subscription DASHBOARD_ID SCHEDULE_ID SUBSCRIBER` - Create a subscription
* `lakeview update-schedule DASHBOARD_ID SCHEDULE_ID CRON_SCHEDULE` - Update a schedule
* `network-connectivity update-private-endpoint-rule NETWORK_CONNECTIVITY_CONFIG_ID PRIVATE_ENDPOINT_RULE_ID UPDATE_MASK` - Update a private endpoint rule

### CLI
* Add required query parameters as positional arguments in CLI commands ([#3289](https://github.com/databricks/cli/pull/3289))

### Bundles
* Fixed an issue where `allow_duplicate_names` field on the pipeline definition was ignored by the bundle ([#3274](https://github.com/databricks/cli/pull/3274))
* Add warning for when required bundle fields are not set ([#3044](https://github.com/databricks/cli/pull/3044))


## Release v0.260.0 (2025-07-16)

### Notable Changes
* Added support for creating SQL warehouses in DABs ([#3129](https://github.com/databricks/cli/pull/3129))

### Dependency updates
* Upgrade Go SDK to 0.75.0 ([#3256](https://github.com/databricks/cli/pull/3256))

### CLI
* Add `databricks psql` command to connect to Lakebase with a single command ([#3128](https://github.com/databricks/cli/pull/3128))

### Bundles

 * Jobs that use cluster policy default values for their cluster configuration now correctly update those defaults on every deployment ([#3255](https://github.com/databricks/cli/pull/3255)).
 * Add upper and lower helper methods for bundle templates ([#3242](https://github.com/databricks/cli/pull/3242))


## Release v0.259.0 (2025-07-10)

### Notable Changes
* Add support for arbitrary scripts in DABs. Users can now define scripts in their bundle configuration. These scripts automatically inherit the bundle's credentials for authentication. They can be invoked with the `bundle run` command. ([#2813](https://github.com/databricks/cli/pull/2813))
* Error when the absolute path to `databricks.yml` contains a glob character. These are: `*`, `?`, `[`, `]` and `^`. If the path to the `databricks.yml` file on your local filesystem contains one of these characters, that could lead to incorrect computation of glob patterns for the `includes` block and might cause resources to be deleted. After this patch users will not be at risk for unexpected deletions due to this issue. ([#3096](https://github.com/databricks/cli/pull/3096))
* Diagnostics messages are no longer buffered to be printed at the end of command, flushed after every mutator ([#3175](https://github.com/databricks/cli/pull/3175))
* Diagnostics are now always rendered with forward slashes in file paths, even on Windows ([#3175](https://github.com/databricks/cli/pull/3175))
* "bundle summary" now prints diagnostics to stderr instead of stdout in text output mode ([#3175](https://github.com/databricks/cli/pull/3175))
* "bundle summary" no longer prints recommendations, it will only prints warnings and errors ([#3175](https://github.com/databricks/cli/pull/3175))

### Bundles
* Fix default search location for whl artifacts ([#3184](https://github.com/databricks/cli/pull/3184)). This was a regression introduced in 0.255.0.
* The job tasks are now sorted by task key in "bundle validate/summary" output ([#3212](https://github.com/databricks/cli/pull/3212))


## Release v0.258.0 (2025-07-02)

### Notable Changes
* Switch default-python template to use pyproject.toml + dynamic\_version in dev target. uv is now required. ([#3042](https://github.com/databricks/cli/pull/3042))

### Dependency updates
* Upgraded TF provider to 1.84.0 ([#3151](https://github.com/databricks/cli/pull/3151))

### CLI
* Fixed an issue where running `databricks auth login` would remove the `cluster_id` field from profiles in `.databrickscfg`. The login process now preserves the `cluster_id` field. ([#2988](https://github.com/databricks/cli/pull/2988))

### Bundles
* Added support for pipeline environment field ([#3153](https://github.com/databricks/cli/pull/3153))
* "bundle summary" now prints diagnostic warnings to stderr ([#3123](https://github.com/databricks/cli/pull/3123))
* "bundle open" will print the URL before opening the browser ([#3168](https://github.com/databricks/cli/pull/3168))


## Release v0.257.0 (2025-06-25)

### Bundles
* Improve error message for host mismatch between bundle and profile used ([#3100](https://github.com/databricks/cli/pull/3100))
* Remove support for deprecated `experimental/pydabs` config, use `experimental/python` instead. See [Configuration in Python
](https://docs.databricks.com/dev-tools/bundles/python). ([#3102](https://github.com/databricks/cli/pull/3102))
* Pass through OIDC token env variable to Terraform ([#3113](https://github.com/databricks/cli/pull/3113))

* The `default-python` template now prompts if you want to use serverless compute (default to `yes`) ([#3051](https://github.com/databricks/cli/pull/3051)).

### API Changes
* Removed `databricks custom-llms` command group.
* Added `databricks ai-builder` command group.
* Added `databricks feature-store` command group.


## Release v0.256.0 (2025-06-18)

### Bundles
* When building Python artifacts as part of "bundle deploy" we no longer delete `dist`, `build`, `*egg-info` and `__pycache__` directories ([#2982](https://github.com/databricks/cli/pull/2982))
* When glob for wheels is used, like "\*.whl", it will filter out different version of the same package and will only take the most recent version ([#2982](https://github.com/databricks/cli/pull/2982))
* Add preset `presets.artifacts_dynamic_version` that automatically enables `dynamic_version: true` on all "whl" artifacts ([#3074](https://github.com/databricks/cli/pull/3074))
* Update client version to "2" for the serverless variation of the default-python template ([#3083](https://github.com/databricks/cli/pull/3083))
* Fix reading dashboard contents when the sync root is different than the bundle root ([#3006](https://github.com/databricks/cli/pull/3006))
* Fix variable resolution for lookup variables with other references ([#3054](https://github.com/databricks/cli/pull/3054))
* Allow users to override the Terraform version to use by setting the `DATABRICKS_TF_VERSION` environment variable ([#3069](https://github.com/databricks/cli/pull/3069))


## Release v0.255.0 (2025-06-11)

### Notable Changes

* Fix `databricks auth login` to tolerate URLs copied from the browser ([#3001](https://github.com/databricks/cli/pull/3001)).

### CLI
* Use OS aware runner instead of bash for run-local command ([#2996](https://github.com/databricks/cli/pull/2996))

### Bundles
* Fix "bundle summary -o json" to render null values properly ([#2990](https://github.com/databricks/cli/pull/2990))
* Fix dashboard generation for already imported dashboard ([#3016](https://github.com/databricks/cli/pull/3016))
* Fixed null pointer de-reference if artifacts missing fields ([#3022](https://github.com/databricks/cli/pull/3022))
* Update bundle templates to also include `resources/*/*.yml` ([#3024](https://github.com/databricks/cli/pull/3024))
* Apply YAML formatter on default-python and dbt-sql templates ([#3026](https://github.com/databricks/cli/pull/3026))


## Release v0.254.0 (2025-06-03)

### Bundles
* Added `experimental.skip_artifact_cleanup` flag ([#2980](https://github.com/databricks/cli/pull/2980))
* Add an experimental project template for Lakeflow Declarative Pipelines ([#2959](https://github.com/databricks/cli/pull/2959))


## Release v0.253.0 (2025-05-27)

### Dependency updates
* Upgrade SDK to v0.70.0 ([#2920](https://github.com/databricks/cli/pull/2920))
* Upgrade TF provider to v1.81.0 ([#2936](https://github.com/databricks/cli/pull/2936))


## Release v0.252.0 (2025-05-14)

### Dependency updates
* Upgraded Go SDK to 0.69.0 ([#2867](https://github.com/databricks/cli/pull/2867))
* Upgraded to TF provider 1.79.0 ([#2869](https://github.com/databricks/cli/pull/2869))

### Bundles
* Remove unused fields from resources.models schema: creation\_timestamp, last\_updated\_timestamp, latest\_versions and user\_id. Using them now raises a warning ([#2828](https://github.com/databricks/cli/pull/2828)).
* Preserve folder structure for app source code in bundle generate ([#2848](https://github.com/databricks/cli/pull/2848))
* Fix normalising requirements file path in dependencies section ([#2861](https://github.com/databricks/cli/pull/2861))
* Fix default-python template not to add environments when serverless=yes and include\_python=no ([#2866](https://github.com/databricks/cli/pull/2866))
* Fix handling of Unicode characters in Python support ([#2873](https://github.com/databricks/cli/pull/2873))
* Add support for secret scopes in DABs ([#2744](https://github.com/databricks/cli/pull/2744))
* Make `artifacts.*.type` optional in bundle JSON schema ([#2881](https://github.com/databricks/cli/pull/2881))
* Fix support for `spot_bid_max_price` field in Python support ([#2883](https://github.com/databricks/cli/pull/2883))


## Release v0.251.0 (2025-05-07)

### Dependency updates
* Upgrade to use Go SDK 0.68.0 ([#2823](https://github.com/databricks/cli/pull/2823))

### Bundles
* Fix dynamic\_version when sync root != bundle root ([#2805](https://github.com/databricks/cli/pull/2805))


## Release v0.250.0 (2025-04-30)

### Notable Changes
* Added inline script execution support to bundle run. You can now run scripts in the same authentication context as a DAB using the databricks bundle run command. ([#2413](https://github.com/databricks/cli/pull/2413))

### Dependency updates
* Upgrade TF provider to 1.75.0 ([#2775](https://github.com/databricks/cli/pull/2775))
* Upgrade Go SDK to 0.65.0 ([#2786](https://github.com/databricks/cli/pull/2786))

### CLI
* Added `databricks apps run-local` command to run Databricks apps locally ([#2555](https://github.com/databricks/cli/pull/2555))

### Bundles
* Raise an error when Unity Catalog volumes are used for paths other than artifacts ([#2754](https://github.com/databricks/cli/pull/2754))
* Fixed issue with jobs and pipelines declared in Python not showing in "Bundle resource explorer" in VSCode ([#2764](https://github.com/databricks/cli/pull/2764))
* Made `experimental/python/mutators` and `experimental/python/resources` fields optional in JSON schema ([#2761](https://github.com/databricks/cli/pull/2761))
* Annotated deprecated fields in JSON schema ([#2770](https://github.com/databricks/cli/pull/2770))


## Release v0.249.0 (2025-04-23)

### CLI
* Added `exclude-from` and `include-from` flags support to sync command ([#2660](https://github.com/databricks/cli/pull/2660))

### Bundles
* Correctly translate paths to local requirements.txt file in environment dependencies ([#2736](https://github.com/databricks/cli/pull/2736))
* Check for running resources with --fail-on-active-runs before any mutative operation during deploy ([#2743](https://github.com/databricks/cli/pull/2743))


## Release v0.248.0 (2025-04-16)

### Notable Changes
* Python for Databricks Asset Bundles is now in Public Preview. This feature extends bundles so that you can define jobs and pipelines as Python code, dynamically create jobs and pipelines using metadata, and modify jobs and pipelines defined in YAML or Python during bundle deployment. For more information and to get started see [Configuration in Python](https://docs.databricks.com/aws/en/dev-tools/bundles/python).
* Fixed a regression with pipeline library globs introduced in 0.247.0 ([#2723](https://github.com/databricks/cli/pull/2723)). The issue caused glob patterns to fail when using paths relative to a directory that is not the bundle root.

### Dependency updates
* Upgraded Go SDK to 0.63.0 ([#2716](https://github.com/databricks/cli/pull/2716))
* Upgraded TF provider to 1.73.0 ([#2728](https://github.com/databricks/cli/pull/2728))

### CLI
* Added an error when invalid subcommand is provided for CLI commands ([#2655](https://github.com/databricks/cli/pull/2655))
* Added dry-run flag support to sync command ([#2657](https://github.com/databricks/cli/pull/2657))

### Bundles
* Do not use app config section in test templates and generated app configuration ([#2599](https://github.com/databricks/cli/pull/2599))
* Do not exit early when checking incompatible tasks for specified DBR ([#2692](https://github.com/databricks/cli/pull/2692))
* Removed include/exclude flags support from bundle sync command ([#2718](https://github.com/databricks/cli/pull/2718))
* Do not clean up Python artifacts dist and build folder in "bundle validate", do it in "bundle deploy". This reverts the behaviour introduced in 0.245.0 ([#2722](https://github.com/databricks/cli/pull/2722))

### API Changes
* Added enable-export-notebook, enable-notebook-table-clipboard and enable-results-downloading workspace-level commands.
* Removed unused `timeout` and `no-wait` flags for clusters and pipelines


## Release v0.247.1 (2025-04-09)

### Notable Changes
* Fix git source regression introduced in v0.247.0 ([#2699](https://github.com/databricks/cli/pull/2699))


## Release v0.247.0 (2025-04-09)

### CLI
* Added include/exclude flags support to sync command ([#2650](https://github.com/databricks/cli/pull/2650))

### Bundles
* Added support for model serving endpoints in deployment bind/unbind commands ([#2634](https://github.com/databricks/cli/pull/2634))
* Added include/exclude flags support to bundle sync command ([#2650](https://github.com/databricks/cli/pull/2650))
* Added JSON schema for resource permissions ([#2674](https://github.com/databricks/cli/pull/2674))
* Removed pipeline 'deployment' field from jsonschema ([#2653](https://github.com/databricks/cli/pull/2653))
* Updated JSON schema for deprecated pipeline fields ([#2646](https://github.com/databricks/cli/pull/2646))
* The --config-dir and --source-dir flags for "bundle generate app" are now relative to CWD, not bundle root ([#2683](https://github.com/databricks/cli/pull/2683))
* Reverts [#2549](https://github.com/databricks/cli/pull/2549) to resolve issues with Web Terminal host mismatch ([#2685](https://github.com/databricks/cli/pull/2685))


## Release v0.246.0 (2025-04-02)

### Notable Changes
Previously ".internal" folder under artifact_path was not cleaned up as expected. In this release this behaviour is fixed and now DABs cleans up this folder before uploading artifacts to it.

### Dependency updates
* Bump golangci-lint version to v2.0.2 from v1.63.4 ([#2586](https://github.com/databricks/cli/pull/2586)).

### CLI
* Include supported values for enum positional args in docs ([#2557](https://github.com/databricks/cli/pull/2557))
* Upgrade Go SDK to 0.61.0 ([#2575](https://github.com/databricks/cli/pull/2575))
* Fix `databricks api` command usage string to include PATH positional argument ([#2591](https://github.com/databricks/cli/pull/2591))

### Bundles
* Fixed cleaning up artifact path .internal folder ([#2572](https://github.com/databricks/cli/pull/2572))
* Fixed sync include/exclude not working correctly on Windows ([#2609](https://github.com/databricks/cli/pull/2609))
* Added support for quality monitors in deployment bind/unbind commands ([#2583](https://github.com/databricks/cli/pull/2583))
* Comment out email\_notifications section in builtin templates ([#2565](https://github.com/databricks/cli/pull/2565))
* New DATABRICKS_BUNDLE_RESTRICTED_CODE_EXECUTION environment variable that rejects running scripts and Python code when it is set ([#2598](https://github.com/databricks/cli/pull/2598))
* Upgrade TF provider to 1.71.0 ([#2611](https://github.com/databricks/cli/pull/2611))


## Release v0.245.0 (2025-03-26)

### Bundles
* Processing 'artifacts' section is now done in "bundle validate" (adding defaults, inferring "build", asserting required fields) ([#2526])(https://github.com/databricks/cli/pull/2526))
* When uploading artifacts, include relative path in log message ([#2539])(https://github.com/databricks/cli/pull/2539))
* Added support for clusters in deployment bind/unbind commands ([#2536](https://github.com/databricks/cli/pull/2536))
* Added support for volumes in deployment bind/unbind commands ([#2527](https://github.com/databricks/cli/pull/2527))
* Added support for dashboards in deployment bind/unbind commands ([#2516](https://github.com/databricks/cli/pull/2516))
* Added support for registered models in deployment bind/unbind commands ([#2556](https://github.com/databricks/cli/pull/2556))
* Added a mismatch check when host is defined in config and as an env variable ([#2549](https://github.com/databricks/cli/pull/2549))
* New attribute on artifacts entries: `dynamic_version`. When set to true, it patches the wheel with dynamic version suffix so it is always used by Databricks environments, even if original wheel version is the same. Intended for development loop on interactive clusters. ([#2520](https://github.com/databricks/cli/pull/2520))


## Release v0.244.0 (2025-03-19)

### CLI
* Fixed "can't evaluate field Name in type interface{}" for "databricks queries list" command ([#2451](https://github.com/databricks/cli/pull/2451))
* Fixed `query-history list` command failing with 'executing "command" at <.>: range cant iterate over' ([#2506](https://github.com/databricks/cli/pull/2506))
* Include tarballs in releases ([#2515](https://github.com/databricks/cli/pull/2515))

### Bundles
* Support all version identifiers as per PEP440 in environment deps ([#2522](https://github.com/databricks/cli/pull/2522))

### API Changes
* Added `databricks genie execute-message-attachment-query` command.
* Added `databricks genie get-message-attachment-query-result` command.
* `databricks genie execute-message-query` marked as Deprecated.
* `databricks genie get-message-query-result-by-attachment` marked as Deprecated.


## Release v0.243.0 (2025-03-05)

CLI:
 * Upgrade Go SDK to 0.59.0 ([#2425](https://github.com/databricks/cli/pull/2425)).

Bundles:
 * Added a warning when `config` section is used in apps ([#2416](https://github.com/databricks/cli/pull/2416)).
 * Switch to use GET workspaces-files/{name} instead of workspace/export for state files to avoid 10MB limit ([#2423](https://github.com/databricks/cli/pull/2423)).
 * Use schema field for pipeline in builtin template ([#2347](https://github.com/databricks/cli/pull/2347)).
 * Add warning when variable interpolation is used for auth fields ([#2399](https://github.com/databricks/cli/pull/2399)).
 * Add warning when include is used in config files other than databricks.yml ([#2389](https://github.com/databricks/cli/pull/2389)).
 * Add support for schemas in deployment bind/unbind commands ([#2406](https://github.com/databricks/cli/pull/2406)).
 * Do not modify/create .gitignore in bundle root ([#2429](https://github.com/databricks/cli/pull/2429)).
 * Raise an error when there are multiple local libraries with the same basename used  ([#2382](https://github.com/databricks/cli/pull/2382)).
 * Upgrade TF provider to 1.68.0 ([#2426](https://github.com/databricks/cli/pull/2426)).

API Changes:
 * Changed `databricks experiments log-inputs` command with new required argument order.
 * Added `databricks genie get-space` command.
 * Added `databricks providers list-provider-share-assets` command.
 * Changed `databricks shares update-permissions` command return type to become non-empty.

OpenAPI commit e5c870006a536121442cfd2441bdc8a5fb76ae1e (2025-03-03)

## Release v0.242.0 (2025-02-27)

Notable changes:
Starting this version CLI does not load bundle auth information when CLI command is executed inside the bundle directory with explicitly provided via `-p` flag profile.
For more details see the related GitHub issue https://github.com/databricks/cli/issues/1358

CLI:
 * Do not load host from bundle for CLI commands when profile flag is used ([#2335](https://github.com/databricks/cli/pull/2335)).
 * Fixed accessing required path parameters in CLI generation when --json flag ([#2373](https://github.com/databricks/cli/pull/2373)).

Bundles:
 * Provide instructions for testing in the default-python template ([#2355](https://github.com/databricks/cli/pull/2355)).
 * Remove `run_as` from the built-in templates ([#2044](https://github.com/databricks/cli/pull/2044)).
 * Change warning about incomplete permissions section into a recommendation ([#2043](https://github.com/databricks/cli/pull/2043)).
 * Refine `mode: production` diagnostic output ([#2236](https://github.com/databricks/cli/pull/2236)).
 * Support serverless mode in default-python template (explicit prompt) ([#2377](https://github.com/databricks/cli/pull/2377)).
 * Set default data_security_mode to "SINGLE_USER" in bundle templates ([#2372](https://github.com/databricks/cli/pull/2372)).
 * Fixed spark version check for clusters defined in the same bundle ([#2374](https://github.com/databricks/cli/pull/2374)).

API Changes:
 * Added `databricks genie get-message-query-result-by-attachment` command.

OpenAPI commit 99f644e72261ef5ecf8d74db20f4b7a1e09723cc (2025-02-11)

## Release v0.241.2 (2025-02-12)

This is a bugfix release to address an issue where jobs with tasks with a
libraries section with PyPI packages could not be deployed.

Bundles:
 * Revert changes related to basename check for local libraries ([#2345](https://github.com/databricks/cli/pull/2345)).

## Release v0.241.1 (2025-02-12)

Bundles:
 * Fix for regression deploying resources with PyPi and Maven library types ([#2341](https://github.com/databricks/cli/pull/2341)).

## Release v0.241.0 (2025-02-12)

Bundles:
 * Added support to generate Git based jobs ([#2304](https://github.com/databricks/cli/pull/2304)).
 * Added support for run_as in pipelines ([#2287](https://github.com/databricks/cli/pull/2287)).
 * Raise an error when there are multiple local libraries with the same basename used ([#2297](https://github.com/databricks/cli/pull/2297)).
 * Fix env variable for AzureCli local config ([#2248](https://github.com/databricks/cli/pull/2248)).
 * Accept JSON files in includes section ([#2265](https://github.com/databricks/cli/pull/2265)).
 * Always print warnings and errors; clean up format ([#2213](https://github.com/databricks/cli/pull/2213))

API Changes:
 * Added `databricks account budget-policy` command group.
 * Added `databricks lakeview-embedded` command group.
 * Added `databricks query-execution` command group.
 * Added `databricks account enable-ip-access-lists` command group.
 * Added `databricks redash-config` command group.

OpenAPI commit c72c58f97b950fcb924a90ef164bcb10cfcd5ece (2025-02-03)
Dependency updates:
 * Upgrade to TF provider 1.65.1 ([#2328](https://github.com/databricks/cli/pull/2328)).
 * Bump github.com/hashicorp/terraform-exec from 0.21.0 to 0.22.0 ([#2237](https://github.com/databricks/cli/pull/2237)).
 * Bump github.com/spf13/pflag from 1.0.5 to 1.0.6 ([#2281](https://github.com/databricks/cli/pull/2281)).
 * Bump github.com/databricks/databricks-sdk-go from 0.56.1 to 0.57.0 ([#2321](https://github.com/databricks/cli/pull/2321)).
 * Bump golang.org/x/oauth2 from 0.25.0 to 0.26.0 ([#2322](https://github.com/databricks/cli/pull/2322)).
 * Bump golang.org/x/term from 0.28.0 to 0.29.0 ([#2325](https://github.com/databricks/cli/pull/2325)).
 * Bump golang.org/x/text from 0.21.0 to 0.22.0 ([#2323](https://github.com/databricks/cli/pull/2323)).
 * Bump golang.org/x/mod from 0.22.0 to 0.23.0 ([#2324](https://github.com/databricks/cli/pull/2324)).

## Release v0.240.0 (2025-01-29)

Bundles:
 * Added support for double underscore variable references ([#2203](https://github.com/databricks/cli/pull/2203)).
 * Do not wait for app compute to start on `bundle deploy` ([#2144](https://github.com/databricks/cli/pull/2144)).
 * Remove bundle.git.inferred ([#2258](https://github.com/databricks/cli/pull/2258)).
 * libs/python: Remove DetectInterpreters ([#2234](https://github.com/databricks/cli/pull/2234)).

API Changes:
 * Added `databricks access-control` command group.
 * Added `databricks serving-endpoints http-request` command.
 * Changed `databricks serving-endpoints create` command with new required argument order.
 * Changed `databricks serving-endpoints get-open-api` command return type to become non-empty.
 * Changed `databricks recipients update` command return type to become non-empty.

OpenAPI commit 0be1b914249781b5e903b7676fd02255755bc851 (2025-01-22)
Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.55.0 to 0.56.1 ([#2238](https://github.com/databricks/cli/pull/2238)).
 * Upgrade TF provider to 1.64.1 ([#2247](https://github.com/databricks/cli/pull/2247)).

## Release v0.239.1 (2025-01-23)

CLI:
 * Added text output templates for apps list and list-deployments ([#2175](https://github.com/databricks/cli/pull/2175)).
 * Fix duplicate "apps" entry in help output ([#2191](https://github.com/databricks/cli/pull/2191)).

Bundles:
 * Allow yaml-anchors in schema ([#2200](https://github.com/databricks/cli/pull/2200)).
 * Show an error when non-yaml files used in include section ([#2201](https://github.com/databricks/cli/pull/2201)).
 * Set WorktreeRoot to sync root outside git repo ([#2197](https://github.com/databricks/cli/pull/2197)).
 * fix: Detailed message for using source-linked deployment with file_path specified ([#2119](https://github.com/databricks/cli/pull/2119)).
 * Allow using variables in enum fields ([#2199](https://github.com/databricks/cli/pull/2199)).
 * Add experimental-jobs-as-code template ([#2177](https://github.com/databricks/cli/pull/2177)).
 * Reading variables from file ([#2171](https://github.com/databricks/cli/pull/2171)).
 * Fixed an apps message order and added output test ([#2174](https://github.com/databricks/cli/pull/2174)).
 * Default to forward slash-separated paths for path translation ([#2145](https://github.com/databricks/cli/pull/2145)).
 * Include a materialized copy of built-in templates ([#2146](https://github.com/databricks/cli/pull/2146)).



## Release v0.239.0 (2025-01-16)

### New feature announcement

#### Databricks Apps support

You can now manage Databricks Apps using DABs by defining an `app` resource in your bundle configuration.
For more information see Databricks documentation https://docs.databricks.com/en/dev-tools/bundles/resources.html#app

#### Referencing complex variables in complex variables

You can now reference complex variables within other complex variables.
For more details see https://github.com/databricks/cli/pull/2157

CLI:
 * Filter out system clusters in cluster picker ([#2131](https://github.com/databricks/cli/pull/2131)).
 * Add command line flags for fields that are not in the API request body ([#2155](https://github.com/databricks/cli/pull/2155)).

Bundles:
 * Added support for Databricks Apps in DABs ([#1928](https://github.com/databricks/cli/pull/1928)).
 * Allow artifact path to be located outside the sync root ([#2128](https://github.com/databricks/cli/pull/2128)).
 * Retry app deployment if there is an active deployment in progress ([#2153](https://github.com/databricks/cli/pull/2153)).
 * Resolve variables in a loop ([#2164](https://github.com/databricks/cli/pull/2164)).
 * Improve resolution of complex variables within complex variables ([#2157](https://github.com/databricks/cli/pull/2157)).
 * Added output message to warn about slower deployments with apps ([#2161](https://github.com/databricks/cli/pull/2161)).
 * Patch references to UC schemas to capture dependencies automatically ([#1989](https://github.com/databricks/cli/pull/1989)).
 * Format default-python template ([#2110](https://github.com/databricks/cli/pull/2110)).
 * Encourage the use of root_path in production to ensure single deployment ([#1712](https://github.com/databricks/cli/pull/1712)).
 * Log warnings to stderr for "bundle validate -o json" ([#2109](https://github.com/databricks/cli/pull/2109)).

API Changes:
 * Changed `databricks account federation-policy update` command with new required argument order.
 * Changed `databricks account service-principal-federation-policy update` command with new required argument order.

OpenAPI commit 779817ed8d63031f5ea761fbd25ee84f38feec0d (2025-01-08)
Dependency updates:
 * Upgrade TF provider to 1.63.0 ([#2162](https://github.com/databricks/cli/pull/2162)).
 * Bump golangci-lint version to v1.63.4 from v1.63.1 ([#2114](https://github.com/databricks/cli/pull/2114)).
 * Bump astral-sh/setup-uv from 4 to 5 ([#2116](https://github.com/databricks/cli/pull/2116)).
 * Bump golang.org/x/oauth2 from 0.24.0 to 0.25.0 ([#2080](https://github.com/databricks/cli/pull/2080)).
 * Bump github.com/hashicorp/hc-install from 0.9.0 to 0.9.1 ([#2079](https://github.com/databricks/cli/pull/2079)).
 * Bump golang.org/x/term from 0.27.0 to 0.28.0 ([#2078](https://github.com/databricks/cli/pull/2078)).
 * Bump github.com/databricks/databricks-sdk-go from 0.54.0 to 0.55.0 ([#2126](https://github.com/databricks/cli/pull/2126)).

## Release v0.238.0 (2025-01-08)

Bundles:
 * Fix finding Python within virtualenv on Windows ([#2034](https://github.com/databricks/cli/pull/2034)).
 * Include missing field descriptions in JSON schema ([#2045](https://github.com/databricks/cli/pull/2045)).
 * Add validation for volume referenced from `artifact_path` ([#2050](https://github.com/databricks/cli/pull/2050)).
 * Handle `${workspace.file_path}` references in source-linked deployments ([#2046](https://github.com/databricks/cli/pull/2046)).
 * Set the write bit for files written during template initialization ([#2068](https://github.com/databricks/cli/pull/2068)).

## Release v0.237.0 (2024-12-18)

Bundles:
 * Allow overriding compute for non-development mode targets ([#1899](https://github.com/databricks/cli/pull/1899)).
 * Show an error when using a cluster override with 'mode: production' ([#1994](https://github.com/databricks/cli/pull/1994)).

API Changes:
 * Added `databricks account federation-policy` command group.
 * Added `databricks account service-principal-federation-policy` command group.
 * Added `databricks aibi-dashboard-embedding-access-policy delete` command.
 * Added `databricks aibi-dashboard-embedding-approved-domains delete` command.

OpenAPI commit a6a317df8327c9b1e5cb59a03a42ffa2aabeef6d (2024-12-16)
Dependency updates:
 * Upgrade TF provider to 1.62.0 ([#2030](https://github.com/databricks/cli/pull/2030)).
 * Upgrade Go SDK to 0.54.0 ([#2029](https://github.com/databricks/cli/pull/2029)).
 * Bump TF codegen dependencies to latest ([#1961](https://github.com/databricks/cli/pull/1961)).
 * Bump golang.org/x/term from 0.26.0 to 0.27.0 ([#1983](https://github.com/databricks/cli/pull/1983)).
 * Bump golang.org/x/sync from 0.9.0 to 0.10.0 ([#1984](https://github.com/databricks/cli/pull/1984)).
 * Bump github.com/databricks/databricks-sdk-go from 0.52.0 to 0.53.0 ([#1985](https://github.com/databricks/cli/pull/1985)).
 * Bump golang.org/x/crypto from 0.24.0 to 0.31.0 ([#2006](https://github.com/databricks/cli/pull/2006)).
 * Bump golang.org/x/crypto from 0.30.0 to 0.31.0 in /bundle/internal/tf/codegen ([#2005](https://github.com/databricks/cli/pull/2005)).

## Release v0.236.0 (2024-12-05)

**New features for Databricks Asset Bundles:**

This release adds support for managing Unity Catalog volumes as part of your bundle configuration.

Bundles:
 * Add DABs support for Unity Catalog volumes ([#1762](https://github.com/databricks/cli/pull/1762)).
 * Support lookup by name of notification destinations ([#1922](https://github.com/databricks/cli/pull/1922)).
 * Extend "notebook not found" error to warn about missing extension ([#1920](https://github.com/databricks/cli/pull/1920)).
 * Skip sync warning if no sync paths are defined ([#1926](https://github.com/databricks/cli/pull/1926)).
 * Add validation for single node clusters ([#1909](https://github.com/databricks/cli/pull/1909)).
 * Fix segfault in bundle summary command ([#1937](https://github.com/databricks/cli/pull/1937)).
 * Add the `bundle_uuid` helper function for templates ([#1947](https://github.com/databricks/cli/pull/1947)).
 * Add default value for `volume_type` for DABs ([#1952](https://github.com/databricks/cli/pull/1952)).
 * Properly read Git metadata when running inside workspace ([#1945](https://github.com/databricks/cli/pull/1945)).
 * Upgrade TF provider to 1.59.0 ([#1960](https://github.com/databricks/cli/pull/1960)).

Internal:
 * Breakout variable lookup into separate files and tests ([#1921](https://github.com/databricks/cli/pull/1921)).
 * Add golangci-lint v1.62.2 ([#1953](https://github.com/databricks/cli/pull/1953)).

Dependency updates:
 * Bump golang.org/x/term from 0.25.0 to 0.26.0 ([#1907](https://github.com/databricks/cli/pull/1907)).
 * Bump github.com/Masterminds/semver/v3 from 3.3.0 to 3.3.1 ([#1930](https://github.com/databricks/cli/pull/1930)).
 * Bump github.com/stretchr/testify from 1.9.0 to 1.10.0 ([#1932](https://github.com/databricks/cli/pull/1932)).
 * Bump github.com/databricks/databricks-sdk-go from 0.51.0 to 0.52.0 ([#1931](https://github.com/databricks/cli/pull/1931)).
## Release v0.235.0 (2024-11-20)

**Note:** the `bundle generate` command now uses the `.<resource-type>.yml`
sub-extension for the configuration files it writes. Existing configuration
files that do not use this sub-extension are renamed to include it.

Bundles:
 * Make `TableName` field part of quality monitor schema ([#1903](https://github.com/databricks/cli/pull/1903)).
 * Do not prepend paths starting with ~ or variable reference ([#1905](https://github.com/databricks/cli/pull/1905)).
 * Fix workspace extensions filer accidentally reading notebooks ([#1891](https://github.com/databricks/cli/pull/1891)).
 * Fix template initialization when running on Databricks ([#1912](https://github.com/databricks/cli/pull/1912)).
 * Source-linked deployments for bundles in the workspace ([#1884](https://github.com/databricks/cli/pull/1884)).
 * Added integration test to deploy bundle to /Shared root path ([#1914](https://github.com/databricks/cli/pull/1914)).
 * Update filenames used by bundle generate to use `.<resource-type>.yml` ([#1901](https://github.com/databricks/cli/pull/1901)).

Internal:
 * Extract functionality to detect if the CLI is running on DBR ([#1889](https://github.com/databricks/cli/pull/1889)).
 * Consolidate test helpers for `io/fs` ([#1906](https://github.com/databricks/cli/pull/1906)).
 * Use `fs.FS` interface to read template ([#1910](https://github.com/databricks/cli/pull/1910)).
 * Use `filer.Filer` to write template instantiation ([#1911](https://github.com/databricks/cli/pull/1911)).



## Release v0.234.0 (2024-11-14)

Bundles:
 * Do not execute build on bundle destroy ([#1882](https://github.com/databricks/cli/pull/1882)).
 * Add support for non-Python ipynb notebooks to DABs ([#1827](https://github.com/databricks/cli/pull/1827)).

API Changes:
 * Added `databricks credentials` command group.
 * Changed `databricks lakeview create` command with new required argument order.

OpenAPI commit d25296d2f4aa7bd6195c816fdf82e0f960f775da (2024-11-07)
Dependency updates:
 * Upgrade TF provider to 1.58.0 ([#1900](https://github.com/databricks/cli/pull/1900)).
 * Bump golang.org/x/sync from 0.8.0 to 0.9.0 ([#1892](https://github.com/databricks/cli/pull/1892)).
 * Bump golang.org/x/text from 0.19.0 to 0.20.0 ([#1893](https://github.com/databricks/cli/pull/1893)).
 * Bump golang.org/x/mod from 0.21.0 to 0.22.0 ([#1895](https://github.com/databricks/cli/pull/1895)).
 * Bump golang.org/x/oauth2 from 0.23.0 to 0.24.0 ([#1894](https://github.com/databricks/cli/pull/1894)).
 * Bump github.com/databricks/databricks-sdk-go from 0.49.0 to 0.51.0 ([#1878](https://github.com/databricks/cli/pull/1878)).

## Release v0.233.0 (2024-11-06)

CLI:
 * Clean host URL in the `auth login` command ([#1879](https://github.com/databricks/cli/pull/1879)).

Bundles:
 * Fix bundle run when run interactively ([#1880](https://github.com/databricks/cli/pull/1880)).
 * Fix relative path resolution for dashboards on Windows ([#1881](https://github.com/databricks/cli/pull/1881)).

Internal:
 * Address goreleaser deprecation warning ([#1872](https://github.com/databricks/cli/pull/1872)).
 * Update actions/github-script to v7 ([#1873](https://github.com/databricks/cli/pull/1873)).
 * Use Go 1.23 ([#1871](https://github.com/databricks/cli/pull/1871)).
 * [Internal] Always write message for manual integration test trigger ([#1874](https://github.com/databricks/cli/pull/1874)).
 * Add `cmd-exec-id` to user agent ([#1808](https://github.com/databricks/cli/pull/1808)).
 * Added E2E test to run Python wheels on interactive cluster created in bundle ([#1864](https://github.com/databricks/cli/pull/1864)).


Dependency updates:
 * Bump github.com/hashicorp/terraform-json from 0.22.1 to 0.23.0 ([#1877](https://github.com/databricks/cli/pull/1877)).

## Release v0.232.1 (2024-10-30)

This patch release fixes the following error observed when deploying to /Shared root folder
"Error: Path (/Shared/.bundle/.../resources) doesn't exist"

Bundles:
 * Fixed adding /Workspace prefix for resource paths ([#1866](https://github.com/databricks/cli/pull/1866)).


## Release v0.232.0 (2024-10-30)

**New features for Databricks Asset Bundles:**

This release adds support for managing AI/BI dashboards as part of your bundle configuration. The `bundle generate` command is updated to support producing dashboard bundle configuration as well as a serialized JSON representation of the dashboard.
You can find an example configuration and walkthrough at https://github.com/databricks/bundle-examples/tree/main/knowledge_base/dashboard_nyc_taxi

CLI:
 * Add privacy notice to README ([#1841](https://github.com/databricks/cli/pull/1841)).

Bundles:
 * Add support for AI/BI dashboards ([#1743](https://github.com/databricks/cli/pull/1743)).
 * Added validator for folder permissions ([#1824](https://github.com/databricks/cli/pull/1824)).
 * Add bundle generate variant for dashboards ([#1847](https://github.com/databricks/cli/pull/1847)).
 * Use SetPermissions instead of UpdatePermissions when setting folder permissions based on top-level ones ([#1822](https://github.com/databricks/cli/pull/1822)).

Internal:
 * Attempt to reduce test flakiness on Windows ([#1845](https://github.com/databricks/cli/pull/1845)).
 * Reuse resource resolution code for the run command ([#1858](https://github.com/databricks/cli/pull/1858)).
 * [Internal] Automatically trigger integration tests on PR ([#1857](https://github.com/databricks/cli/pull/1857)).
 * [Internal] Add test instructions for external contributors ([#1863](https://github.com/databricks/cli/pull/1863)).
 * Add `libs/dyn/jsonsaver` ([#1862](https://github.com/databricks/cli/pull/1862)).


Dependency updates:
 * Bump github.com/fatih/color from 1.17.0 to 1.18.0 ([#1861](https://github.com/databricks/cli/pull/1861)).

## Release v0.231.0 (2024-10-23)

CLI:
 * Added JSON input validation for CLI commands ([#1771](https://github.com/databricks/cli/pull/1771)).
 * Support Git worktrees for `sync` ([#1831](https://github.com/databricks/cli/pull/1831)).

Bundles:
 * Add `bundle summary` to display URLs for deployed resources ([#1731](https://github.com/databricks/cli/pull/1731)).
 * Added a warning when incorrect permissions used for `/Workspace/Shared` bundle root ([#1821](https://github.com/databricks/cli/pull/1821)).
 * Show actionable errors for collaborative deployment scenarios ([#1386](https://github.com/databricks/cli/pull/1386)).
 * Fix path to repository-wide exclude file ([#1837](https://github.com/databricks/cli/pull/1837)).
 * Fixed typo in converting cluster permissions ([#1826](https://github.com/databricks/cli/pull/1826)).
 * Ignore metastore permission error during template generation ([#1819](https://github.com/databricks/cli/pull/1819)).
 * Handle normalization of `dyn.KindTime` into an any type ([#1836](https://github.com/databricks/cli/pull/1836)).
 * Added support for pip options in environment dependencies ([#1842](https://github.com/databricks/cli/pull/1842)).
 * Fix race condition when restarting continuous jobs ([#1849](https://github.com/databricks/cli/pull/1849)).
 * Fix pipeline in default-python template not working for certain workspaces ([#1854](https://github.com/databricks/cli/pull/1854)).
 * Add "output" flag to the bundle sync command ([#1853](https://github.com/databricks/cli/pull/1853)).

Internal:
 * Move utility functions dealing with IAM to libs/iamutil ([#1820](https://github.com/databricks/cli/pull/1820)).
 * Remove unused `IS_OWNER` constant ([#1823](https://github.com/databricks/cli/pull/1823)).
 * Assert SDK version is consistent in the CLI generation process ([#1814](https://github.com/databricks/cli/pull/1814)).
 * Fixed unmarshalling json input into `interface{}` type ([#1832](https://github.com/databricks/cli/pull/1832)).
 * Fix `TestAccFsMkdirWhenFileExistsAtPath` in isolated Azure environments ([#1833](https://github.com/databricks/cli/pull/1833)).
 * Add behavioral tests for examples from the YAML spec ([#1835](https://github.com/databricks/cli/pull/1835)).
 * Remove Terraform conversion function that's no longer used ([#1840](https://github.com/databricks/cli/pull/1840)).
 * Encode assumptions about the dashboards API in a test ([#1839](https://github.com/databricks/cli/pull/1839)).
 * Add script to make testing of code on branches easier ([#1844](https://github.com/databricks/cli/pull/1844)).

API Changes:
 * Added `databricks disable-legacy-dbfs` command group.

OpenAPI commit cf9c61453990df0f9453670f2fe68e1b128647a2 (2024-10-14)
Dependency updates:
 * Upgrade TF provider to 1.54.0 ([#1852](https://github.com/databricks/cli/pull/1852)).
 * Bump github.com/databricks/databricks-sdk-go from 0.48.0 to 0.49.0 ([#1843](https://github.com/databricks/cli/pull/1843)).

## Release v0.230.0 (2024-10-09)

Notable changes for Databricks Asset Bundles:

Workspace paths are automatically prefixed with `/Workspace`. In addition, all usage of path strings such as `/Workspace/${workspace.root_path}/...` in bundle configuration is automatically replaced with `${workspace.root_path}/...` and generates a warning as part of bundle validate.

More details can be found here: https://docs.databricks.com/en/release-notes/dev-tools/bundles.html#workspace-paths

Bundles:
 * Add an error if state files grow bigger than the export limit ([#1795](https://github.com/databricks/cli/pull/1795)).
 * Always prepend bundle remote paths with /Workspace ([#1724](https://github.com/databricks/cli/pull/1724)).
 * Add resource path field to bundle workspace configuration ([#1800](https://github.com/databricks/cli/pull/1800)).
 * Add validation for files with a `.(resource-name).yml` extension ([#1780](https://github.com/databricks/cli/pull/1780)).

Internal:
 * Remove deprecated or readonly fields from the bundle schema ([#1809](https://github.com/databricks/cli/pull/1809)).

API Changes:
 * Changed `databricks git-credentials create`, `databricks git-credentials delete`, `databricks git-credentials get`, `databricks git-credentials list`, `databricks git-credentials update` commands .
 * Changed `databricks repos create`, `databricks repos delete`, `databricks repos get`, `databricks repos update`  command .

OpenAPI commit 0c86ea6dbd9a730c24ff0d4e509603e476955ac5 (2024-10-02)
Dependency updates:
 * Upgrade TF provider to 1.53.0 ([#1815](https://github.com/databricks/cli/pull/1815)).
 * Bump golang.org/x/term from 0.24.0 to 0.25.0 ([#1811](https://github.com/databricks/cli/pull/1811)).
 * Bump golang.org/x/text from 0.18.0 to 0.19.0 ([#1812](https://github.com/databricks/cli/pull/1812)).
 * Bump github.com/databricks/databricks-sdk-go from 0.47.0 to 0.48.0 ([#1810](https://github.com/databricks/cli/pull/1810)).

## Release v0.229.0 (2024-10-01)

Bundles:
 * Added support for creating all-purpose clusters ([#1698](https://github.com/databricks/cli/pull/1698)).
 * Reduce time until the prompt is shown for bundle run ([#1727](https://github.com/databricks/cli/pull/1727)).
 * Use Unity Catalog for pipelines in the default-python template ([#1766](https://github.com/databricks/cli/pull/1766)).
 * Add verbose flag to the "bundle deploy" command ([#1774](https://github.com/databricks/cli/pull/1774)).
 * Fixed full variable override detection ([#1787](https://github.com/databricks/cli/pull/1787)).
 * Add sub-extension to resource files in built-in templates ([#1777](https://github.com/databricks/cli/pull/1777)).
 * Fix panic in `apply_presets.go` ([#1796](https://github.com/databricks/cli/pull/1796)).

Internal:
 * Assert tokens are redacted in origin URL when username is not specified ([#1785](https://github.com/databricks/cli/pull/1785)).
 * Refactor jobs path translation ([#1782](https://github.com/databricks/cli/pull/1782)).
 * Add JobTaskClusterSpec validate mutator ([#1784](https://github.com/databricks/cli/pull/1784)).
 * Pin Go toolchain to 1.22.7 ([#1790](https://github.com/databricks/cli/pull/1790)).
 * Modify SetLocation test utility to take full locations as argument ([#1788](https://github.com/databricks/cli/pull/1788)).
 * Simplified isFullVariableOverrideDef implementation ([#1791](https://github.com/databricks/cli/pull/1791)).
 * Sort tasks by `task_key` before generating the Terraform configuration ([#1776](https://github.com/databricks/cli/pull/1776)).
 * Trim trailing whitespace ([#1794](https://github.com/databricks/cli/pull/1794)).
 * Move trampoline code into trampoline package ([#1793](https://github.com/databricks/cli/pull/1793)).
 * Rename `RootPath` -> `BundleRootPath` ([#1792](https://github.com/databricks/cli/pull/1792)).

API Changes:
 * Changed `databricks apps delete` command to return .
 * Changed `databricks apps deploy` command with new required argument order.
 * Changed `databricks apps start` command to return .
 * Changed `databricks apps stop` command to return .
 * Added `databricks temporary-table-credentials` command group.
 * Added `databricks serving-endpoints put-ai-gateway` command.
 * Added `databricks disable-legacy-access` command group.
 * Added `databricks account disable-legacy-features` command group.

OpenAPI commit 6f6b1371e640f2dfeba72d365ac566368656f6b6 (2024-09-19)
Dependency updates:
 * Upgrade to Go SDK 0.47.0 ([#1799](https://github.com/databricks/cli/pull/1799)).
 * Upgrade to TF provider 1.52 ([#1781](https://github.com/databricks/cli/pull/1781)).
 * Bump golang.org/x/mod from 0.20.0 to 0.21.0 ([#1758](https://github.com/databricks/cli/pull/1758)).
 * Bump github.com/hashicorp/hc-install from 0.7.0 to 0.9.0 ([#1772](https://github.com/databricks/cli/pull/1772)).

## Release v0.228.1 (2024-09-18)

Bundles:
 * Added listing cluster filtering for cluster lookups ([#1754](https://github.com/databricks/cli/pull/1754)).
 * Expand library globs relative to the sync root ([#1756](https://github.com/databricks/cli/pull/1756)).
 * Fixed generated YAML missing 'default' for empty values ([#1765](https://github.com/databricks/cli/pull/1765)).
 * Use periodic triggers in all templates ([#1739](https://github.com/databricks/cli/pull/1739)).
 * Use the friendly name of service principals when shortening their name ([#1770](https://github.com/databricks/cli/pull/1770)).
 * Fixed detecting full syntax variable override which includes type field ([#1775](https://github.com/databricks/cli/pull/1775)).

Internal:
 * Pass copy of `dyn.Path` to callback function ([#1747](https://github.com/databricks/cli/pull/1747)).
 * Make bundle JSON schema modular with `` ([#1700](https://github.com/databricks/cli/pull/1700)).
 * Alias variables block in the `Target` struct ([#1748](https://github.com/databricks/cli/pull/1748)).
 * Add end to end integration tests for bundle JSON schema ([#1726](https://github.com/databricks/cli/pull/1726)).
 * Fix artifact upload integration tests ([#1767](https://github.com/databricks/cli/pull/1767)).

API Changes:
 * Added `databricks quality-monitors regenerate-dashboard` command.

OpenAPI commit d05898328669a3f8ab0c2ecee37db2673d3ea3f7 (2024-09-04)
Dependency updates:
 * Bump golang.org/x/term from 0.23.0 to 0.24.0 ([#1757](https://github.com/databricks/cli/pull/1757)).
 * Bump golang.org/x/oauth2 from 0.22.0 to 0.23.0 ([#1761](https://github.com/databricks/cli/pull/1761)).
 * Bump golang.org/x/text from 0.17.0 to 0.18.0 ([#1759](https://github.com/databricks/cli/pull/1759)).
 * Bump github.com/databricks/databricks-sdk-go from 0.45.0 to 0.46.0 ([#1760](https://github.com/databricks/cli/pull/1760)).

## Release v0.228.0 (2024-09-05)

CLI:
 * Do not error if we cannot prompt for a profile in `auth login` ([#1745](https://github.com/databricks/cli/pull/1745)).

Bundles:

As of this release, the CLI will show a prompt if there are configuration changes that lead to DLT pipeline recreation.
Users can skip the prompt by specifying the `--auto-approve` flag.

 * Pass along  to Terraform process ([#1734](https://github.com/databricks/cli/pull/1734)).
 * Add prompt when a pipeline recreation happens ([#1672](https://github.com/databricks/cli/pull/1672)).
 * Use materialized views in the default-sql template ([#1709](https://github.com/databricks/cli/pull/1709)).
 * Update templates to latest LTS DBR ([#1715](https://github.com/databricks/cli/pull/1715)).
 * Make lock optional in the JSON schema ([#1738](https://github.com/databricks/cli/pull/1738)).
 * Do not suppress normalisation diagnostics for resolving variables ([#1740](https://github.com/databricks/cli/pull/1740)).
 * Include a permissions section in all templates ([#1713](https://github.com/databricks/cli/pull/1713)).
 * Fixed complex variables are not being correctly merged from include files ([#1746](https://github.com/databricks/cli/pull/1746)).
 * Fixed variable override in target with full variable syntax ([#1749](https://github.com/databricks/cli/pull/1749)).

Internal:
 * Consider serverless clusters as compatible for Python wheel tasks ([#1733](https://github.com/databricks/cli/pull/1733)).
 * PythonMutator: explain missing package error ([#1736](https://github.com/databricks/cli/pull/1736)).
 * Add `dyn.Time` to box a timestamp with its original string value ([#1732](https://github.com/databricks/cli/pull/1732)).
 * Fix streaming of stdout, stdin, stderr in cobra test runner ([#1742](https://github.com/databricks/cli/pull/1742)).

Dependency updates:
 * Bump github.com/Masterminds/semver/v3 from 3.2.1 to 3.3.0 ([#1741](https://github.com/databricks/cli/pull/1741)).

## Release v0.227.1 (2024-08-28)

CLI:
 * Disable prompt for storage-credentials get command ([#1723](https://github.com/databricks/cli/pull/1723)).

Bundles:
 * Do not treat empty path as a local path ([#1717](https://github.com/databricks/cli/pull/1717)).
 * Correctly mark PyPI package name specs with multiple specifiers as remote libraries ([#1725](https://github.com/databricks/cli/pull/1725)).
 * Improve error handling for /Volumes paths in mode: development ([#1716](https://github.com/databricks/cli/pull/1716)).

Internal:
 * Ignore CLI version check on development builds of the CLI ([#1714](https://github.com/databricks/cli/pull/1714)).

API Changes:
 * Added `databricks resource-quotas` command group.
 * Added `databricks policy-compliance-for-clusters` command group.
 * Added `databricks policy-compliance-for-jobs` command group.

OpenAPI commit 3eae49b444cac5a0118a3503e5b7ecef7f96527a (2024-08-21)
Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.44.0 to 0.45.0 ([#1719](https://github.com/databricks/cli/pull/1719)).
 * Revert hc-install version to 0.7.0 ([#1711](https://github.com/databricks/cli/pull/1711)).

## Release v0.227.0 (2024-08-22)

CLI:
 * Added filtering flags for cluster list commands ([#1703](https://github.com/databricks/cli/pull/1703)).

Bundles:
 * Allow users to configure paths (including outside of the bundle root) to synchronize to the workspace. ([#1694](https://github.com/databricks/cli/pull/1694)).
 * Add configurable presets for name prefixes, tags, etc. ([#1490](https://github.com/databricks/cli/pull/1490)).
 * Add support for requirements libraries in Job Tasks ([#1543](https://github.com/databricks/cli/pull/1543)).
 * Remove reference to "dbt" in the default-sql template ([#1696](https://github.com/databricks/cli/pull/1696)).
 * Pause continuous pipelines when 'mode: development' is used ([#1590](https://github.com/databricks/cli/pull/1590)).
 * Report all empty resources present in error diagnostic ([#1685](https://github.com/databricks/cli/pull/1685)).
 * Improves detection of PyPI package names in environment dependencies ([#1699](https://github.com/databricks/cli/pull/1699)).

Internal:
 * Add `import` option for PyDABs ([#1693](https://github.com/databricks/cli/pull/1693)).
 * Make fileset take optional list of paths to list ([#1684](https://github.com/databricks/cli/pull/1684)).
 * Pass through paths argument to libs/sync ([#1689](https://github.com/databricks/cli/pull/1689)).
 * Correctly mark package names with versions as remote libraries ([#1697](https://github.com/databricks/cli/pull/1697)).
 * Share test initializer in common helper function ([#1695](https://github.com/databricks/cli/pull/1695)).
 * Make `pydabs/venv_path` optional ([#1687](https://github.com/databricks/cli/pull/1687)).
 * Use API mocks for duplicate path errors in workspace files extensions client ([#1690](https://github.com/databricks/cli/pull/1690)).
 * Fix prefix preset used for UC schemas ([#1704](https://github.com/databricks/cli/pull/1704)).



## Release v0.226.0 (2024-08-19)

CLI:
 * Add command line autocomplete to the fs commands ([#1622](https://github.com/databricks/cli/pull/1622)).
 * Add trailing slash to directory to produce completions for ([#1666](https://github.com/databricks/cli/pull/1666)).
 * Fix ability to import the CLI repository as module ([#1671](https://github.com/databricks/cli/pull/1671)).
 * Fix host resolution order in `auth login` ([#1370](https://github.com/databricks/cli/pull/1370)).
 * Print text logs in `import-dir` and `export-dir` commands ([#1682](https://github.com/databricks/cli/pull/1682)).

Bundles:
 * Expand and upload local wheel libraries for all task types ([#1649](https://github.com/databricks/cli/pull/1649)).
 * Clarify file format required for the `config-file` flag in `bundle init` ([#1651](https://github.com/databricks/cli/pull/1651)).
 * Fixed incorrectly cleaning up python wheel dist folder ([#1656](https://github.com/databricks/cli/pull/1656)).
 * Merge job parameters based on their name ([#1659](https://github.com/databricks/cli/pull/1659)).
 * Fix glob expansion after running a generic build command ([#1662](https://github.com/databricks/cli/pull/1662)).
 * Upload local libraries even if they don't have artifact defined ([#1664](https://github.com/databricks/cli/pull/1664)).

Internal:
 * Fix python wheel task integration tests ([#1648](https://github.com/databricks/cli/pull/1648)).
 * Skip pushing Terraform state after destroy ([#1667](https://github.com/databricks/cli/pull/1667)).
 * Enable Spark JAR task test ([#1658](https://github.com/databricks/cli/pull/1658)).
 * Run Spark JAR task test on multiple DBR versions ([#1665](https://github.com/databricks/cli/pull/1665)).
 * Stop tracking file path locations in bundle resources ([#1673](https://github.com/databricks/cli/pull/1673)).
 * Update VS Code settings to match latest value from IDE plugin ([#1677](https://github.com/databricks/cli/pull/1677)).
 * Use `service.NamedIdMap` to make lookup generation deterministic ([#1678](https://github.com/databricks/cli/pull/1678)).
 * [Internal] Remove dependency to the `openapi` package of the Go SDK ([#1676](https://github.com/databricks/cli/pull/1676)).
 * Upgrade TF provider to 1.50.0 ([#1681](https://github.com/databricks/cli/pull/1681)).
 * Upgrade Go SDK to 0.44.0 ([#1679](https://github.com/databricks/cli/pull/1679)).

API Changes:
 * Changed `databricks account budgets create` command . New request type is .
 * Changed `databricks account budgets create` command to return .
 * Changed `databricks account budgets delete` command . New request type is .
 * Changed `databricks account budgets delete` command to return .
 * Changed `databricks account budgets get` command . New request type is .
 * Changed `databricks account budgets get` command to return .
 * Changed `databricks account budgets list` command to require request of .
 * Changed `databricks account budgets list` command to return .
 * Changed `databricks account budgets update` command . New request type is .
 * Changed `databricks account budgets update` command to return .
 * Added `databricks account usage-dashboards` command group.
 * Changed `databricks model-versions get` command to return .
 * Changed `databricks cluster-policies create` command with new required argument order.
 * Changed `databricks cluster-policies edit` command with new required argument order.
 * Added `databricks clusters update` command.
 * Added `databricks genie` command group.
 * Changed `databricks permission-migration migrate-permissions` command . New request type is .
 * Changed `databricks permission-migration migrate-permissions` command to return .
 * Changed `databricks account workspace-assignment delete` command to return .
 * Changed `databricks account workspace-assignment update` command with new required argument order.
 * Changed `databricks account custom-app-integration create` command with new required argument order.
 * Changed `databricks account custom-app-integration list` command to require request of .
 * Changed `databricks account published-app-integration list` command to require request of .
 * Removed `databricks apps` command group.
 * Added `databricks notification-destinations` command group.
 * Changed `databricks shares list` command to require request of .
 * Changed `databricks alerts create` command . New request type is .
 * Changed `databricks alerts delete` command . New request type is .
 * Changed `databricks alerts delete` command to return .
 * Changed `databricks alerts get` command with new required argument order.
 * Changed `databricks alerts list` command to require request of .
 * Changed `databricks alerts list` command to return .
 * Changed `databricks alerts update` command . New request type is .
 * Changed `databricks alerts update` command to return .
 * Changed `databricks queries create` command . New request type is .
 * Changed `databricks queries delete` command . New request type is .
 * Changed `databricks queries delete` command to return .
 * Changed `databricks queries get` command with new required argument order.
 * Changed `databricks queries list` command to return .
 * Removed `databricks queries restore` command.
 * Changed `databricks queries update` command . New request type is .
 * Added `databricks queries list-visualizations` command.
 * Changed `databricks query-visualizations create` command . New request type is .
 * Changed `databricks query-visualizations delete` command . New request type is .
 * Changed `databricks query-visualizations delete` command to return .
 * Changed `databricks query-visualizations update` command . New request type is .
 * Changed `databricks statement-execution execute-statement` command to return .
 * Changed `databricks statement-execution get-statement` command to return .
 * Added `databricks alerts-legacy` command group.
 * Added `databricks queries-legacy` command group.
 * Added `databricks query-visualizations-legacy` command group.

OpenAPI commit f98c07f9c71f579de65d2587bb0292f83d10e55d (2024-08-12)
Dependency updates:
 * Bump github.com/hashicorp/hc-install from 0.7.0 to 0.8.0 ([#1652](https://github.com/databricks/cli/pull/1652)).
 * Bump golang.org/x/sync from 0.7.0 to 0.8.0 ([#1655](https://github.com/databricks/cli/pull/1655)).
 * Bump golang.org/x/mod from 0.19.0 to 0.20.0 ([#1654](https://github.com/databricks/cli/pull/1654)).
 * Bump golang.org/x/oauth2 from 0.21.0 to 0.22.0 ([#1653](https://github.com/databricks/cli/pull/1653)).
 * Bump golang.org/x/text from 0.16.0 to 0.17.0 ([#1670](https://github.com/databricks/cli/pull/1670)).
 * Bump golang.org/x/term from 0.22.0 to 0.23.0 ([#1669](https://github.com/databricks/cli/pull/1669)).

## Release v0.225.0 (2024-07-31)

Bundles:
 * Add resource for UC schemas to DABs ([#1413](https://github.com/databricks/cli/pull/1413)).

Internal:
 * Use dynamic walking to validate unique resource keys ([#1614](https://github.com/databricks/cli/pull/1614)).
 * Regenerate TF schema ([#1635](https://github.com/databricks/cli/pull/1635)).
 * Add upgrade and upgrade eager flags to pip install call ([#1636](https://github.com/databricks/cli/pull/1636)).
 * Added test for negation pattern in sync include exclude section ([#1637](https://github.com/databricks/cli/pull/1637)).
 * Use precomputed terraform plan for `bundle deploy` ([#1640](https://github.com/databricks/cli/pull/1640)).

## Release v0.224.1 (2024-07-26)

Bundles:
 * Add UUID function to bundle template functions  ([#1612](https://github.com/databricks/cli/pull/1612)).
 * Upgrade TF provider to 1.49.0 ([#1617](https://github.com/databricks/cli/pull/1617)).
 * Upgrade TF provider to 1.49.1 ([#1626](https://github.com/databricks/cli/pull/1626)).
 * Support multiple locations for diagnostics ([#1610](https://github.com/databricks/cli/pull/1610)).
 * Split artifact cleanup into prepare step before build ([#1618](https://github.com/databricks/cli/pull/1618)).
 * Move to a single prompt during bundle destroy ([#1583](https://github.com/databricks/cli/pull/1583)).

Internal:
 * Add tests for the Workspace API readahead cache ([#1605](https://github.com/databricks/cli/pull/1605)).
 * Update Python dependencies before install when upgrading a labs project ([#1624](https://github.com/databricks/cli/pull/1624)).



## Release v0.224.0 (2024-07-18)

CLI:
 * Do not buffer files in memory when downloading ([#1599](https://github.com/databricks/cli/pull/1599)).

Bundles:
 * Allow artifacts (JARs, wheels) to be uploaded to UC Volumes ([#1591](https://github.com/databricks/cli/pull/1591)).
 * Upgrade TF provider to 1.48.3 ([#1600](https://github.com/databricks/cli/pull/1600)).
 * Fixed job name normalisation for bundle generate ([#1601](https://github.com/databricks/cli/pull/1601)).

Internal:
 * Add UUID to uniquely identify a deployment state ([#1595](https://github.com/databricks/cli/pull/1595)).
 * Track multiple locations associated with a `dyn.Value` ([#1510](https://github.com/databricks/cli/pull/1510)).
 * Attribute Terraform API requests the CLI ([#1598](https://github.com/databricks/cli/pull/1598)).
 * Implement readahead cache for Workspace API calls ([#1582](https://github.com/databricks/cli/pull/1582)).
 * Add read-only mode for extension aware workspace filer ([#1609](https://github.com/databricks/cli/pull/1609)).

Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.43.0 to 0.43.2 ([#1594](https://github.com/databricks/cli/pull/1594)).

## Release v0.223.2 (2024-07-10)

Bundles:
 * Override complex variables with target overrides instead of merging ([#1567](https://github.com/databricks/cli/pull/1567)).
 * Rewrite local path for libraries in foreach tasks ([#1569](https://github.com/databricks/cli/pull/1569)).
 * Change SetVariables mutator to mutate dynamic configuration instead ([#1573](https://github.com/databricks/cli/pull/1573)).
 * Return early in bundle destroy if no deployment exists ([#1581](https://github.com/databricks/cli/pull/1581)).
 * Let notebook detection code use underlying metadata if available ([#1574](https://github.com/databricks/cli/pull/1574)).
 * Remove schema override for variable default value ([#1536](https://github.com/databricks/cli/pull/1536)).
 * Print diagnostics in 'bundle deploy' ([#1579](https://github.com/databricks/cli/pull/1579)).

Internal:
 * Update actions/upload-artifact to v4 ([#1559](https://github.com/databricks/cli/pull/1559)).
 * Use Go 1.22 to build and test ([#1562](https://github.com/databricks/cli/pull/1562)).
 * Move bespoke status call to main workspace files filer ([#1570](https://github.com/databricks/cli/pull/1570)).
 * Add new template ([#1578](https://github.com/databricks/cli/pull/1578)).
 * Add regression tests for CLI error output ([#1566](https://github.com/databricks/cli/pull/1566)).

Dependency updates:
 * Bump golang.org/x/mod from 0.18.0 to 0.19.0 ([#1576](https://github.com/databricks/cli/pull/1576)).
 * Bump golang.org/x/term from 0.21.0 to 0.22.0 ([#1577](https://github.com/databricks/cli/pull/1577)).

## Release v0.223.1 (2024-07-03)

This bugfix release fixes missing error messages in v0.223.0.

CLI:
 * Fix logic error in [#1532](https://github.com/databricks/cli/pull/1532) ([#1564](https://github.com/databricks/cli/pull/1564)).


## Release v0.223.0 (2024-07-03)

Bundles:

As of this release you can interact with bundles when running the CLI on DBR (e.g. via the Web Terminal).

 * Fix non-default project names not working in dbt-sql template ([#1500](https://github.com/databricks/cli/pull/1500)).
 * Improve `bundle validate` output ([#1532](https://github.com/databricks/cli/pull/1532)).
 * Fixed resolving variable references inside slice variable ([#1550](https://github.com/databricks/cli/pull/1550)).
 * Fixed bundle not loading when empty variable is defined ([#1552](https://github.com/databricks/cli/pull/1552)).
 * Use `vfs.Path` for filesystem interaction ([#1554](https://github.com/databricks/cli/pull/1554)).
 * Replace `vfs.Path` with extension-aware filer when running on DBR ([#1556](https://github.com/databricks/cli/pull/1556)).

Internal:
 * merge.Override: Fix handling of dyn.NilValue ([#1530](https://github.com/databricks/cli/pull/1530)).
 * Compare `.Kind()` instead of direct equality checks on a `dyn.Value` ([#1520](https://github.com/databricks/cli/pull/1520)).
 * PythonMutator: register product in user agent extra ([#1533](https://github.com/databricks/cli/pull/1533)).
 * Ignore `dyn.NilValue` when traversing value from `dyn.Map` ([#1547](https://github.com/databricks/cli/pull/1547)).
 * Add extra tests for the sync block ([#1548](https://github.com/databricks/cli/pull/1548)).
 * PythonMutator: add diagnostics ([#1531](https://github.com/databricks/cli/pull/1531)).
 * PythonMutator: support omitempty in PyDABs ([#1513](https://github.com/databricks/cli/pull/1513)).
 * PythonMutator: allow insert 'resources' and 'resources.jobs' ([#1555](https://github.com/databricks/cli/pull/1555)).

## Release v0.222.0 (2024-06-26)

CLI:
 * Add link to documentation for Homebrew installation to README ([#1505](https://github.com/databricks/cli/pull/1505)).
 * Fix `databricks configure` to use `DATABRICKS_CONFIG_FILE` environment variable if exists as config file ([#1325](https://github.com/databricks/cli/pull/1325)).

Bundles:

The Terraform upgrade to v1.48.0 includes a fix for library order not being respected.

 * Fix conditional in query in `default-sql` template ([#1479](https://github.com/databricks/cli/pull/1479)).
 * Remove user credentials specified in the Git origin URL ([#1494](https://github.com/databricks/cli/pull/1494)).
 * Serialize dynamic value for `bundle validate` output ([#1499](https://github.com/databricks/cli/pull/1499)).
 * Override variables with lookup value even if values has default value set ([#1504](https://github.com/databricks/cli/pull/1504)).
 * Pause quality monitors when "mode: development" is used ([#1481](https://github.com/databricks/cli/pull/1481)).
 * Return `fs.ModeDir` for Git folders in the workspace ([#1521](https://github.com/databricks/cli/pull/1521)).
 * Upgrade TF provider to 1.48.0 ([#1527](https://github.com/databricks/cli/pull/1527)).
 * Added support for complex variables ([#1467](https://github.com/databricks/cli/pull/1467)).

Internal:
 * Add randIntn function ([#1475](https://github.com/databricks/cli/pull/1475)).
 * Avoid multiple file tree traversals on bundle deploy ([#1493](https://github.com/databricks/cli/pull/1493)).
 * Clean up unused code ([#1502](https://github.com/databricks/cli/pull/1502)).
 * Use `dyn.InvalidValue` to indicate absence ([#1507](https://github.com/databricks/cli/pull/1507)).
 * Add ApplyPythonMutator ([#1430](https://github.com/databricks/cli/pull/1430)).
 * Set bool pointer to disable lock ([#1516](https://github.com/databricks/cli/pull/1516)).
 * Allow the any type to be set to nil in `convert.FromTyped` ([#1518](https://github.com/databricks/cli/pull/1518)).
 * Properly deal with nil values in `convert.FromTyped` ([#1511](https://github.com/databricks/cli/pull/1511)).
 * Return `dyn.InvalidValue` instead of `dyn.NilValue` when errors happen ([#1514](https://github.com/databricks/cli/pull/1514)).
 * PythonMutator: replace stdin/stdout with files ([#1512](https://github.com/databricks/cli/pull/1512)).
 * Add context type and value to path rewriting ([#1525](https://github.com/databricks/cli/pull/1525)).

API Changes:
 * Added schedule CRUD commands to `databricks lakeview`.
 * Added subscription CRUD commands to `databricks lakeview`.
 * Added `databricks apps start` command.

OpenAPI commit 7437dabb9dadee402c1fc060df4c1ce8cc5369f0 (2024-06-24)

Dependency updates:
 * Bump golang.org/x/text from 0.15.0 to 0.16.0 ([#1482](https://github.com/databricks/cli/pull/1482)).
 * Bump golang.org/x/term from 0.20.0 to 0.21.0 ([#1483](https://github.com/databricks/cli/pull/1483)).
 * Bump golang.org/x/mod from 0.17.0 to 0.18.0 ([#1484](https://github.com/databricks/cli/pull/1484)).
 * Bump golang.org/x/oauth2 from 0.20.0 to 0.21.0 ([#1485](https://github.com/databricks/cli/pull/1485)).
 * Bump github.com/briandowns/spinner from 1.23.0 to 1.23.1 ([#1495](https://github.com/databricks/cli/pull/1495)).
 * Bump github.com/spf13/cobra from 1.8.0 to 1.8.1 ([#1496](https://github.com/databricks/cli/pull/1496)).
 * Bump github.com/databricks/databricks-sdk-go from 0.42.0 to 0.43.0 ([#1522](https://github.com/databricks/cli/pull/1522)).

## Release v0.221.1 (2024-06-05)

Bundles:

This releases fixes an issue introduced in v0.221.0 where managing jobs with a single-node cluster would fail.

 * Fix SQL schema selection in default-sql template ([#1471](https://github.com/databricks/cli/pull/1471)).
 * Copy-editing for SQL templates ([#1474](https://github.com/databricks/cli/pull/1474)).
 * Upgrade TF provider to 1.47.0 ([#1476](https://github.com/databricks/cli/pull/1476)).

Internal:
 * Use latest version of goreleaser action ([#1477](https://github.com/databricks/cli/pull/1477)).



## Release v0.221.0 (2024-06-04)

CLI:
 * Update OpenAPI spec ([#1466](https://github.com/databricks/cli/pull/1466)).

Bundles:
 * Upgrade TF provider to 1.46.0 ([#1460](https://github.com/databricks/cli/pull/1460)).
 * Add support for Lakehouse monitoring ([#1307](https://github.com/databricks/cli/pull/1307)).
 * Make dbt-sql and default-sql templates public ([#1463](https://github.com/databricks/cli/pull/1463)).

Internal:
 * Abstract over filesystem interaction with libs/vfs ([#1452](https://github.com/databricks/cli/pull/1452)).
 * Add `filer.Filer` to read notebooks from WSFS without omitting their extension ([#1457](https://github.com/databricks/cli/pull/1457)).
 * Fix listing notebooks in a subdirectory ([#1468](https://github.com/databricks/cli/pull/1468)).

API Changes:
 * Changed `databricks account storage-credentials list` command to return .
 * Added `databricks consumer-listings batch-get` command.
 * Added `databricks consumer-providers batch-get` command.
 * Removed `databricks apps create-deployment` command.
 * Added `databricks apps deploy` command.

OpenAPI commit 37b925eba37dfb3d7e05b6ba2d458454ce62d3a0 (2024-06-03)

Dependency updates:
 * Bump github.com/hashicorp/go-version from 1.6.0 to 1.7.0 ([#1454](https://github.com/databricks/cli/pull/1454)).
 * Bump github.com/hashicorp/hc-install from 0.6.4 to 0.7.0 ([#1453](https://github.com/databricks/cli/pull/1453)).

## Release v0.220.0 (2024-05-22)

CLI:
 * Add line about Docker installation to README.md ([#1363](https://github.com/databricks/cli/pull/1363)).
 * Improve token refresh flow ([#1434](https://github.com/databricks/cli/pull/1434)).

Bundles:
 * Upgrade Terraform provider to v1.42.0 ([#1418](https://github.com/databricks/cli/pull/1418)).
 * Upgrade Terraform provider to v1.43.0 ([#1429](https://github.com/databricks/cli/pull/1429)).
 * Don't merge-in remote resources during deployments ([#1432](https://github.com/databricks/cli/pull/1432)).
 * Remove dependency on `ConfigFilePath` from path translation mutator ([#1437](https://github.com/databricks/cli/pull/1437)).
 * Add `merge.Override` transform ([#1428](https://github.com/databricks/cli/pull/1428)).
 * Fixed panic when loading incorrectly defined jobs ([#1402](https://github.com/databricks/cli/pull/1402)).
 * Add more tests for `merge.Override` ([#1439](https://github.com/databricks/cli/pull/1439)).
 * Fixed seg fault when specifying environment key for tasks ([#1443](https://github.com/databricks/cli/pull/1443)).
 * Fix conversion of zero valued scalar pointers to a dynamic value ([#1433](https://github.com/databricks/cli/pull/1433)).

Internal:
 * Don't hide commands of services that are already hidden ([#1438](https://github.com/databricks/cli/pull/1438)).

API Changes:
 * Renamed `lakehouse-monitors` command group to `quality-monitors`.
 * Added `apps` command group.
 * Renamed `csp-enablement` command group to `compliance-security-profile`.
 * Renamed `esm-enablement` command group to `enhanced-security-monitoring`.
 * Added `databricks vector-search-indexes scan-index` command.

OpenAPI commit 7eb5ad9a2ed3e3f1055968a2d1014ac92c06fe92 (2024-05-21)

Dependency updates:
 * Bump golang.org/x/text from 0.14.0 to 0.15.0 ([#1419](https://github.com/databricks/cli/pull/1419)).
 * Bump golang.org/x/oauth2 from 0.19.0 to 0.20.0 ([#1421](https://github.com/databricks/cli/pull/1421)).
 * Bump golang.org/x/term from 0.19.0 to 0.20.0 ([#1422](https://github.com/databricks/cli/pull/1422)).
 * Bump github.com/databricks/databricks-sdk-go from 0.39.0 to 0.40.1 ([#1431](https://github.com/databricks/cli/pull/1431)).
 * Bump github.com/fatih/color from 1.16.0 to 1.17.0 ([#1441](https://github.com/databricks/cli/pull/1441)).
 * Bump github.com/hashicorp/terraform-json from 0.21.0 to 0.22.1 ([#1440](https://github.com/databricks/cli/pull/1440)).
 * Bump github.com/hashicorp/terraform-exec from 0.20.0 to 0.21.0 ([#1442](https://github.com/databricks/cli/pull/1442)).
 * Update Go SDK to v0.41.0 ([#1445](https://github.com/databricks/cli/pull/1445)).

## Release v0.219.0 (2024-05-01)

Bundles:
 * Don't fail while parsing outdated terraform state ([#1404](https://github.com/databricks/cli/pull/1404)).
 * Annotate DLT pipelines when deployed using DABs ([#1410](https://github.com/databricks/cli/pull/1410)).


API Changes:
 * Changed `databricks libraries cluster-status` command. New request type is compute.ClusterStatus.
 * Changed `databricks libraries cluster-status` command to return .
 * Added `databricks serving-endpoints get-open-api` command.

OpenAPI commit 21f9f1482f9d0d15228da59f2cd9f0863d2a6d55 (2024-04-23)
Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.38.0 to 0.39.0 ([#1405](https://github.com/databricks/cli/pull/1405)).

## Release v0.218.1 (2024-04-25)

This is a bugfix release.

CLI:
 * Pass `DATABRICKS_CONFIG_FILE` for `auth profiles` ([#1394](https://github.com/databricks/cli/pull/1394)).

Bundles:
 * Show a better error message for using wheel tasks with older DBR versions ([#1373](https://github.com/databricks/cli/pull/1373)).
 * Allow variable references in non-string fields in the JSON schema ([#1398](https://github.com/databricks/cli/pull/1398)).
 * Fix variable overrides in targets for non-string variables ([#1397](https://github.com/databricks/cli/pull/1397)).
 * Fix bundle schema for variables ([#1396](https://github.com/databricks/cli/pull/1396)).
 * Fix bundle documentation URL ([#1399](https://github.com/databricks/cli/pull/1399)).

Internal:
 * Removed autogenerated docs for the CLI commands ([#1392](https://github.com/databricks/cli/pull/1392)).
 * Remove `JSON.parse` call from homebrew-tap action ([#1393](https://github.com/databricks/cli/pull/1393)).
 * Ensure that Python dependencies are installed during upgrade ([#1390](https://github.com/databricks/cli/pull/1390)).



## Release v0.218.0 (2024-04-23)

This release marks the general availability of Databricks Asset Bundles.

CLI:
 * Publish Docker images ([#1353](https://github.com/databricks/cli/pull/1353)).
 * Add support for multi-arch Docker images ([#1362](https://github.com/databricks/cli/pull/1362)).
 * Do not prefill https:// in prompt for Databricks Host ([#1364](https://github.com/databricks/cli/pull/1364)).
 * Add better documentation for the `auth login` command ([#1366](https://github.com/databricks/cli/pull/1366)).
 * Add URLs for authentication documentation to the auth command help ([#1365](https://github.com/databricks/cli/pull/1365)).

Bundles:
 * Fix compute override for foreach tasks ([#1357](https://github.com/databricks/cli/pull/1357)).
 * Transform artifact files source patterns in build not upload stage ([#1359](https://github.com/databricks/cli/pull/1359)).
 * Convert between integer and float in normalization ([#1371](https://github.com/databricks/cli/pull/1371)).
 * Disable locking for development mode ([#1302](https://github.com/databricks/cli/pull/1302)).
 * Resolve variable references inside variable lookup fields ([#1368](https://github.com/databricks/cli/pull/1368)).
 * Added validate mutator to surface additional bundle warnings ([#1352](https://github.com/databricks/cli/pull/1352)).
 * Upgrade terraform-provider-databricks to 1.40.0 ([#1376](https://github.com/databricks/cli/pull/1376)).
 * Print host in `bundle validate` when passed via profile or environment variables ([#1378](https://github.com/databricks/cli/pull/1378)).
 * Cleanup remote file path on bundle destroy ([#1374](https://github.com/databricks/cli/pull/1374)).
 * Add docs URL for `run_as` in error message ([#1381](https://github.com/databricks/cli/pull/1381)).
 * Enable job queueing by default ([#1385](https://github.com/databricks/cli/pull/1385)).
 * Added support for job environments ([#1379](https://github.com/databricks/cli/pull/1379)).
 * Processing and completion of positional args to bundle run ([#1120](https://github.com/databricks/cli/pull/1120)).
 * Add legacy option for `run_as` ([#1384](https://github.com/databricks/cli/pull/1384)).

API Changes:
 * Changed `databricks lakehouse-monitors cancel-refresh` command with new required argument order.
 * Changed `databricks lakehouse-monitors create` command with new required argument order.
 * Changed `databricks lakehouse-monitors delete` command with new required argument order.
 * Changed `databricks lakehouse-monitors get` command with new required argument order.
 * Changed `databricks lakehouse-monitors get-refresh` command with new required argument order.
 * Changed `databricks lakehouse-monitors list-refreshes` command with new required argument order.
 * Changed `databricks lakehouse-monitors run-refresh` command with new required argument order.
 * Changed `databricks lakehouse-monitors update` command with new required argument order.
 * Changed `databricks account workspace-assignment update` command to return response.

OpenAPI commit 94684175b8bd65f8701f89729351f8069e8309c9 (2024-04-11)

Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.37.0 to 0.38.0 ([#1361](https://github.com/databricks/cli/pull/1361)).
 * Bump golang.org/x/net from 0.22.0 to 0.23.0 ([#1380](https://github.com/databricks/cli/pull/1380)).

## Release v0.217.1 (2024-04-10)

CLI:
 * Don't attempt auth in `auth profiles --skip-validate` ([#1282](https://github.com/databricks/cli/pull/1282)).
 * Fixed typo in error template for auth describe ([#1341](https://github.com/databricks/cli/pull/1341)).

Bundles:
 * Correctly transform libraries in for_each_task block ([#1340](https://github.com/databricks/cli/pull/1340)).
 * Do not emit warning on YAML anchor blocks ([#1354](https://github.com/databricks/cli/pull/1354)).
 * Fixed pre-init script order ([#1348](https://github.com/databricks/cli/pull/1348)).
 * Execute preinit after entry point to make sure scripts are loaded ([#1351](https://github.com/databricks/cli/pull/1351)).


Dependency updates:
 * Bump internal terraform provider version to `1.39` ([#1339](https://github.com/databricks/cli/pull/1339)).
 * Bump golang.org/x/term from 0.18.0 to 0.19.0 ([#1343](https://github.com/databricks/cli/pull/1343)).
 * Bump github.com/hashicorp/hc-install from 0.6.3 to 0.6.4 ([#1344](https://github.com/databricks/cli/pull/1344)).
 * Bump golang.org/x/mod from 0.16.0 to 0.17.0 ([#1345](https://github.com/databricks/cli/pull/1345)).
 * Bump golang.org/x/oauth2 from 0.18.0 to 0.19.0 ([#1347](https://github.com/databricks/cli/pull/1347)).
 * Bump golang.org/x/sync from 0.6.0 to 0.7.0 ([#1346](https://github.com/databricks/cli/pull/1346)).

## Release v0.217.0 (2024-04-03)

Breaking Change:
 * Add allow list for resources when bundle `run_as` is set ([#1233](https://github.com/databricks/cli/pull/1233)).
 * Make bundle validation print text output by default ([#1335](https://github.com/databricks/cli/pull/1335)).

CLI:
 * Added `auth describe` command ([#1244](https://github.com/databricks/cli/pull/1244)).
 * Fixed message for successful auth describe run ([#1336](https://github.com/databricks/cli/pull/1336)).

Bundles:
 * Use UserName field to identify if service principal is used ([#1310](https://github.com/databricks/cli/pull/1310)).
 * Allow unknown properties in the config file for template initialization ([#1315](https://github.com/databricks/cli/pull/1315)).
 * Remove support for DATABRICKS_BUNDLE_INCLUDES ([#1317](https://github.com/databricks/cli/pull/1317)).
 * Make `bundle.deployment` optional in the bundle schema ([#1321](https://github.com/databricks/cli/pull/1321)).
 * Fix the generated DABs JSON schema ([#1322](https://github.com/databricks/cli/pull/1322)).
 * Make bundle loaders return diagnostics ([#1319](https://github.com/databricks/cli/pull/1319)).
 * Add `bundle debug terraform` command ([#1294](https://github.com/databricks/cli/pull/1294)).
 * Allow specifying CLI version constraints required to run the bundle ([#1320](https://github.com/databricks/cli/pull/1320)).

Internal:
 * Retain location information of variable reference ([#1333](https://github.com/databricks/cli/pull/1333)).
 * Define `dyn.Mapping` to represent maps ([#1301](https://github.com/databricks/cli/pull/1301)).
 * Return `diag.Diagnostics` from mutators ([#1305](https://github.com/databricks/cli/pull/1305)).
 * Fix flaky test in `libs/process` ([#1314](https://github.com/databricks/cli/pull/1314)).
 * Move path field to bundle type ([#1316](https://github.com/databricks/cli/pull/1316)).
 * Load bundle configuration from mutator ([#1318](https://github.com/databricks/cli/pull/1318)).
 * Return diagnostics from `config.Load` ([#1324](https://github.com/databricks/cli/pull/1324)).
 * Return warning for nil primitive types during normalization ([#1329](https://github.com/databricks/cli/pull/1329)).
 * Include `dyn.Path` in normalization warnings and errors ([#1332](https://github.com/databricks/cli/pull/1332)).
 * Make normalization return warnings instead of errors ([#1334](https://github.com/databricks/cli/pull/1334)).

API Changes:
 * Added `databricks lakeview migrate` command.
 * Added `databricks lakeview unpublish` command.
 * Changed `databricks ip-access-lists get` command . New request type is .

OpenAPI commit e316cc3d78d087522a74650e26586088da9ac8cb (2024-04-03)
Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.36.0 to 0.37.0 ([#1326](https://github.com/databricks/cli/pull/1326)).

## Release v0.216.0 (2024-03-25)

CLI:
 * Propagate correct `User-Agent` for CLI during OAuth flow ([#1264](https://github.com/databricks/cli/pull/1264)).
 * Add usage string when command fails with incorrect arguments ([#1276](https://github.com/databricks/cli/pull/1276)).

Bundles:
 * Include `dyn.Path` as argument to the visit callback function ([#1260](https://github.com/databricks/cli/pull/1260)).
 * Inline logic to set a value in `dyn.SetByPath` ([#1261](https://github.com/databricks/cli/pull/1261)).
 * Add assertions for the `dyn.Path` argument to the visit callback ([#1265](https://github.com/databricks/cli/pull/1265)).
 * Add `dyn.MapByPattern` to map a function to values with matching paths ([#1266](https://github.com/databricks/cli/pull/1266)).
 * Filter current user from resource permissions ([#1262](https://github.com/databricks/cli/pull/1262)).
 * Retain location annotation when expanding globs for pipeline libraries ([#1274](https://github.com/databricks/cli/pull/1274)).
 * Added deployment state for bundles ([#1267](https://github.com/databricks/cli/pull/1267)).
 * Do CheckRunningResource only after terraform.Write ([#1292](https://github.com/databricks/cli/pull/1292)).
 * Rewrite relative paths using `dyn.Location` of the underlying value ([#1273](https://github.com/databricks/cli/pull/1273)).
 * Push deployment state right after files upload ([#1293](https://github.com/databricks/cli/pull/1293)).
 * Make `Append` function to `dyn.Path` return independent slice ([#1295](https://github.com/databricks/cli/pull/1295)).
 * Move bundle tests into bundle/tests ([#1299](https://github.com/databricks/cli/pull/1299)).
 * Upgrade Terraform provider to 1.38.0 ([#1308](https://github.com/databricks/cli/pull/1308)).

Internal:
 * Add integration test for mlops-stacks initialization ([#1155](https://github.com/databricks/cli/pull/1155)).
 * Update actions/setup-python to v5 ([#1290](https://github.com/databricks/cli/pull/1290)).
 * Update codecov/codecov-action to v4 ([#1291](https://github.com/databricks/cli/pull/1291)).

API Changes:
 * Changed `databricks catalogs list` command.
 * Changed `databricks online-tables create` command.
 * Changed `databricks lakeview publish` command.
 * Added `databricks lakeview create` command.
 * Added `databricks lakeview get` command.
 * Added `databricks lakeview get-published` command.
 * Added `databricks lakeview trash` command.
 * Added `databricks lakeview update` command.
 * Moved settings related commands to `databricks settings` and `databricks account settings`.

OpenAPI commit 93763b0d7ae908520c229c786fff28b8fd623261 (2024-03-20)

Dependency updates:
 * Bump golang.org/x/oauth2 from 0.17.0 to 0.18.0 ([#1270](https://github.com/databricks/cli/pull/1270)).
 * Bump golang.org/x/mod from 0.15.0 to 0.16.0 ([#1271](https://github.com/databricks/cli/pull/1271)).
 * Update Go SDK to v0.35.0 ([#1300](https://github.com/databricks/cli/pull/1300)).
 * Update Go SDK to v0.36.0 ([#1304](https://github.com/databricks/cli/pull/1304)).

## Release v0.215.0 (2024-03-06)

CLI:
* The SDK update fixes `fs cp` calls timing out when copying large files.

Bundles:
* Fix summary command when internal Terraform config doesn't exist ([#1242](https://github.com/databricks/cli/pull/1242)).
* Configure cobra.NoArgs for bundle commands where applicable ([#1250](https://github.com/databricks/cli/pull/1250)).
* Fixed building Python artifacts on Windows with WSL ([#1249](https://github.com/databricks/cli/pull/1249)).
* Add `--validate-only` flag to run validate-only pipeline update ([#1251](https://github.com/databricks/cli/pull/1251)).
* Only transform wheel libraries when using trampoline ([#1248](https://github.com/databricks/cli/pull/1248)).
* Return `application_id` for service principal lookups ([#1245](https://github.com/databricks/cli/pull/1245)).
* Support relative paths in artifact files source section and always upload all artifact files ([#1247](https://github.com/databricks/cli/pull/1247)).
* Fix DBConnect support in VS Code ([#1253](https://github.com/databricks/cli/pull/1253)).

Internal:
* Added test to verify scripts.Execute mutator works correctly ([#1237](https://github.com/databricks/cli/pull/1237)).

API Changes:
* Added `databricks permission-migration` command group.
* Updated nesting of the `databricks settings` and `databricks account settings commands`
* Changed `databricks vector-search-endpoints delete-endpoint` command with new required argument order.
* Changed `databricks vector-search-indexes create-index` command with new required argument order.
* Changed `databricks vector-search-indexes delete-data-vector-index` command with new required argument order.
* Changed `databricks vector-search-indexes upsert-data-vector-index` command with new required argument order.

OpenAPI commit d855b30f25a06fe84f25214efa20e7f1fffcdf9e (2024-03-04)

Dependency updates:
* Bump github.com/stretchr/testify from 1.8.4 to 1.9.0 ([#1252](https://github.com/databricks/cli/pull/1252)).
* Update Go SDK to v0.34.0 ([#1256](https://github.com/databricks/cli/pull/1256)).
## Release v0.214.1 (2024-02-23)

CLI:
 * Improved error message when no .databrickscfg ([#1223](https://github.com/databricks/cli/pull/1223)).
 * Use Go SDK Iterators when listing resources with the CLI ([#1202](https://github.com/databricks/cli/pull/1202)).

Bundles:
 * Only set ComputeID value when `--compute-id` flag provided ([#1229](https://github.com/databricks/cli/pull/1229)).
 * Add correct tag value for models in dev mode ([#1230](https://github.com/databricks/cli/pull/1230)).
 * Upgrade Terraform provider to 1.37.0 ([#1235](https://github.com/databricks/cli/pull/1235)).

Internal:
 * Fix CLI nightlies on our UC workspaces ([#1225](https://github.com/databricks/cli/pull/1225)).
 * Handle alias types for map keys in toTyped conversion ([#1232](https://github.com/databricks/cli/pull/1232)).



## Release v0.214.0 (2024-02-20)

CLI:
 * Add support for UC Volumes to the `databricks fs` commands ([#1209](https://github.com/databricks/cli/pull/1209)).

Bundles:
 * Use dynamic configuration model in bundles ([#1098](https://github.com/databricks/cli/pull/1098)).
 * Allow use of variables references in primitive non-string fields ([#1219](https://github.com/databricks/cli/pull/1219)).
 * Add an experimental default-sql template ([#1051](https://github.com/databricks/cli/pull/1051)).
 * Add an experimental dbt-sql template ([#1059](https://github.com/databricks/cli/pull/1059)).

Internal:
 * Add fork-user to winget release workflow ([#1214](https://github.com/databricks/cli/pull/1214)).
 * Use `any` as type for data sources and resources in `tf/schema` ([#1216](https://github.com/databricks/cli/pull/1216)).
 * Avoid infinite recursion when normalizing a recursive type ([#1213](https://github.com/databricks/cli/pull/1213)).
 * Fix issue where interpolating a new ref would rewrite unrelated fields ([#1217](https://github.com/databricks/cli/pull/1217)).
 * Use `dyn.Value` as input to generating Terraform JSON ([#1218](https://github.com/databricks/cli/pull/1218)).

API Changes:
 * Changed `databricks lakehouse-monitors update` command with new required argument order.
 * Added `databricks online-tables` command group.

OpenAPI commit cdd76a98a4fca7008572b3a94427566dd286c63b (2024-02-19)
Dependency updates:
 * Bump Terraform provider to v1.36.2 ([#1215](https://github.com/databricks/cli/pull/1215)).
 * Bump github.com/databricks/databricks-sdk-go from 0.32.0 to 0.33.0 ([#1222](https://github.com/databricks/cli/pull/1222)).

## Release v0.213.0 (2024-02-15)

CLI:
 * Ignore environment variables for `auth profiles` ([#1189](https://github.com/databricks/cli/pull/1189)).
 * Update LICENSE file to match Databricks license language ([#1013](https://github.com/databricks/cli/pull/1013)).

Bundles:
 * Added `bundle deployment bind` and `unbind` command ([#1131](https://github.com/databricks/cli/pull/1131)).
 * Use allowlist for Git-related fields to include in metadata ([#1187](https://github.com/databricks/cli/pull/1187)).
 * Added `--restart` flag for `bundle run` command ([#1191](https://github.com/databricks/cli/pull/1191)).
 * Generate correct YAML if `custom_tags` or `spark_conf` is used for pipeline or job cluster configuration ([#1210](https://github.com/databricks/cli/pull/1210)).

Internal:
 * Move folders package into libs ([#1184](https://github.com/databricks/cli/pull/1184)).
 * Log time it takes for profile to load ([#1186](https://github.com/databricks/cli/pull/1186)).
 * Use mockery to generate mocks compatible with testify/mock ([#1190](https://github.com/databricks/cli/pull/1190)).
 * Retain partially valid structs in `convert.Normalize` ([#1203](https://github.com/databricks/cli/pull/1203)).
 * Skip `for_each_task` when generating the bundle schema ([#1204](https://github.com/databricks/cli/pull/1204)).
 * Regenerate the CLI using the same OpenAPI spec as the SDK ([#1205](https://github.com/databricks/cli/pull/1205)).
 * Avoid race-conditions while executing sub-commands ([#1201](https://github.com/databricks/cli/pull/1201)).

API Changes:
 * Added `databricks tables exists` command.
 * Added `databricks lakehouse-monitors` command group.
 * Removed `databricks files get-status` command.
 * Added `databricks files create-directory` command.
 * Added `databricks files delete-directory` command.
 * Added `databricks files get-directory-metadata` command.
 * Added `databricks files get-metadata` command.
 * Added `databricks files list-directory-contents` command.
 * Removed `databricks pipelines reset` command.
 * Changed `databricks account settings delete-personal-compute-setting` command with new required argument order.
 * Removed `databricks account settings read-personal-compute-setting` command.
 * Changed `databricks account settings update-personal-compute-setting` command with new required argument order.
 * Added `databricks account settings get-personal-compute-setting` command.
 * Removed `databricks settings delete-default-workspace-namespace` command.
 * Removed `databricks settings read-default-workspace-namespace` command.
 * Removed `databricks settings update-default-workspace-namespace` command.
 * Added `databricks settings delete-default-namespace-setting` command.
 * Added `databricks settings delete-restrict-workspace-admins-setting` command.
 * Added `databricks settings get-default-namespace-setting` command.
 * Added `databricks settings get-restrict-workspace-admins-setting` command.
 * Added `databricks settings update-default-namespace-setting` command.
 * Added `databricks settings update-restrict-workspace-admins-setting` command.
 * Changed `databricks token-management create-obo-token` command with new required argument order.
 * Changed `databricks token-management get` command to return .
 * Changed `databricks dashboards create` command . New request type is .
 * Added `databricks dashboards update` command.

OpenAPI commit c40670f5a2055c92cf0a6aac92a5bccebfb80866 (2024-02-14)
Dependency updates:
 * Bump github.com/hashicorp/hc-install from 0.6.2 to 0.6.3 ([#1200](https://github.com/databricks/cli/pull/1200)).
 * Bump golang.org/x/term from 0.16.0 to 0.17.0 ([#1197](https://github.com/databricks/cli/pull/1197)).
 * Bump golang.org/x/oauth2 from 0.16.0 to 0.17.0 ([#1198](https://github.com/databricks/cli/pull/1198)).
 * Bump github.com/databricks/databricks-sdk-go from 0.30.1 to 0.32.0 ([#1199](https://github.com/databricks/cli/pull/1199)).

## Release v0.212.4 (2024-02-07)

Bundles:
 * Allow specifying executable in artifact section and skip bash from WSL ([#1169](https://github.com/databricks/cli/pull/1169)).
 * Added warning when trying to deploy bundle with `--fail-on-active-runs` and running resources ([#1163](https://github.com/databricks/cli/pull/1163)).
 * Group bundle run flags by job and pipeline types ([#1174](https://github.com/databricks/cli/pull/1174)).
 * Make sure grouped flags are added to the command flag set ([#1180](https://github.com/databricks/cli/pull/1180)).
 * Add short_name helper function to bundle init templates ([#1167](https://github.com/databricks/cli/pull/1167)).

Internal:
 * Fix dynamic representation of zero values in maps and slices ([#1154](https://github.com/databricks/cli/pull/1154)).
 * Refactor library to artifact matching to not use pointers ([#1172](https://github.com/databricks/cli/pull/1172)).
 * Harden `dyn.Value` equality check ([#1173](https://github.com/databricks/cli/pull/1173)).
 * Ensure every variable reference is passed to lookup function ([#1176](https://github.com/databricks/cli/pull/1176)).
 * Empty struct should yield empty map in `convert.FromTyped` ([#1177](https://github.com/databricks/cli/pull/1177)).
 * Zero destination struct in `convert.ToTyped` ([#1178](https://github.com/databricks/cli/pull/1178)).
 * Fix integration test with invalid configuration ([#1182](https://github.com/databricks/cli/pull/1182)).
 * Use `acc.WorkspaceTest` helper from bundle integration tests ([#1181](https://github.com/databricks/cli/pull/1181)).

## Release v0.212.3 (2024-01-31)

CLI:
 * Release Windows packages to winget-pkgs ([#1144](https://github.com/databricks/cli/pull/1144)).

Bundles:
 * Add `--key` flag for generate commands to specify resource key ([#1165](https://github.com/databricks/cli/pull/1165)).


Dependency updates:
 * Bump github.com/google/uuid from 1.5.0 to 1.6.0 ([#1160](https://github.com/databricks/cli/pull/1160)).
 * Update Go SDK to v0.30.1 ([#1162](https://github.com/databricks/cli/pull/1162)).

## Release v0.212.2 (2024-01-25)

CLI:
 * Prompt for account profile only for account-level command execution instead of during `databricks labs install` flow ([#1128](https://github.com/databricks/cli/pull/1128)).
 * Bring back `--json` flag for workspace-conf set-status command ([#1151](https://github.com/databricks/cli/pull/1151)).

Bundles:
 * Set `run_as` permissions after variable interpolation ([#1141](https://github.com/databricks/cli/pull/1141)).
 * Add functionality to visit values in `dyn.Value` tree ([#1142](https://github.com/databricks/cli/pull/1142)).
 * Add `dynvar` package for variable resolution with a `dyn.Value` tree ([#1143](https://github.com/databricks/cli/pull/1143)).
 * Add support for `anyOf` to `skip_prompt_if` ([#1133](https://github.com/databricks/cli/pull/1133)).
 * Added `bundle generate pipeline` command ([#1139](https://github.com/databricks/cli/pull/1139)).

Internal:
 * Use MockWorkspaceClient from SDK instead of WithImpl mocking ([#1134](https://github.com/databricks/cli/pull/1134)).

Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.29.0 to 0.29.1 ([#1137](https://github.com/databricks/cli/pull/1137)).
 * Bump github.com/hashicorp/terraform-json from 0.20.0 to 0.21.0 ([#1138](https://github.com/databricks/cli/pull/1138)).
 * Update actions/setup-go to v5 ([#1148](https://github.com/databricks/cli/pull/1148)).
 * Update codecov/codecov-action to v3 ([#1149](https://github.com/databricks/cli/pull/1149)).
 * Use latest patch release of Go toolchain ([#1152](https://github.com/databricks/cli/pull/1152)).

## Release v0.212.1 (2024-01-17)

CLI:
 * Fix windows style file paths in fs cp command ([#1118](https://github.com/databricks/cli/pull/1118)).
 * Do not require positional arguments if they should be provided in JSON ([#1125](https://github.com/databricks/cli/pull/1125)).
 * Always require path parameters as positional arguments ([#1129](https://github.com/databricks/cli/pull/1129)).

Bundles:
 * Add debug log line for when bundle init is run from non-TTY interface ([#1117](https://github.com/databricks/cli/pull/1117)).
 * Added `databricks bundle generate job` command ([#1043](https://github.com/databricks/cli/pull/1043)).
 * Support passing job parameters to bundle run ([#1115](https://github.com/databricks/cli/pull/1115)).

Dependency updates:
 * Bump golang.org/x/oauth2 from 0.15.0 to 0.16.0 ([#1124](https://github.com/databricks/cli/pull/1124)).

## Release v0.212.0 (2024-01-11)

CLI:
 * Tweak command groups in CLI help ([#1092](https://github.com/databricks/cli/pull/1092)).
 * Fixed storage-credentials list command in text output ([#1094](https://github.com/databricks/cli/pull/1094)).
 * Allow account client auth with environment variables when no `.databrickscfg` file present ([#1097](https://github.com/databricks/cli/pull/1097)).
 * Always log with text format by default ([#1096](https://github.com/databricks/cli/pull/1096)).

Bundles:
 * Added exec.NewCommandExecutor to execute commands with correct interpreter ([#1075](https://github.com/databricks/cli/pull/1075)).
 * Use resource key as name in permissions code ([#1087](https://github.com/databricks/cli/pull/1087)).
 * Add support for reprompts if user input does not match template schema ([#946](https://github.com/databricks/cli/pull/946)).
 * Improve experience for multiple builtin templates ([#1052](https://github.com/databricks/cli/pull/1052)).
 * Improve error when bundle root is not writable ([#1093](https://github.com/databricks/cli/pull/1093)).
 * Change recommended production deployment path from `/Shared` to `/Users` ([#1091](https://github.com/databricks/cli/pull/1091)).
 * Allow referencing bundle resources by name ([#872](https://github.com/databricks/cli/pull/872)).
 * Make libs/exec fallback to `sh` if `bash` cannot be found ([#1114](https://github.com/databricks/cli/pull/1114)).

Internal:
 * Functionality to walk a `config.Value` tree ([#1081](https://github.com/databricks/cli/pull/1081)).
 * Rename libs/config -> libs/dyn ([#1086](https://github.com/databricks/cli/pull/1086)).
 * Added codecov integration on code push ([#1095](https://github.com/databricks/cli/pull/1095)).
 * Consolidate functions to convert `dyn.Value` to native types ([#1100](https://github.com/databricks/cli/pull/1100)).
 * Define constant for the invalid `dyn.Value` ([#1101](https://github.com/databricks/cli/pull/1101)).

API Changes:
 * Changed `databricks serving-endpoints update-config` command with new required argument order.
 * Changed `databricks account ip-access-lists create` command with new required argument order.
 * Changed `databricks account ip-access-lists replace` command with new required argument order.
 * Changed `databricks account ip-access-lists update` command with new required argument order.
 * Changed `databricks ip-access-lists create` command with new required argument order.
 * Changed `databricks ip-access-lists replace` command with new required argument order.
 * Changed `databricks ip-access-lists update` command with new required argument order.

OpenAPI commit a7a9dc025bb80303e676bf3708942c6aa06689f1 (2024-01-04)

Dependency updates:
 * Bump github.com/hashicorp/terraform-exec from 0.19.0 to 0.20.0 ([#1088](https://github.com/databricks/cli/pull/1088)).
 * Bump go.uber.org/mock from 0.3.0 to 0.4.0 ([#1089](https://github.com/databricks/cli/pull/1089)).
 * Bump github.com/hashicorp/terraform-json from 0.18.0 to 0.20.0 ([#1090](https://github.com/databricks/cli/pull/1090)).
 * Bump golang.org/x/term from 0.15.0 to 0.16.0 ([#1103](https://github.com/databricks/cli/pull/1103)).
 * Bump github.com/cloudflare/circl from 1.3.3 to 1.3.7 ([#1105](https://github.com/databricks/cli/pull/1105)).
 * Bump golang.org/x/sync from 0.5.0 to 0.6.0 ([#1104](https://github.com/databricks/cli/pull/1104)).
 * Upgrade golang.org/x/crypto to v0.17.0 in internal module ([#1110](https://github.com/databricks/cli/pull/1110)).
 * Upgrade Go SDK to v0.29.0 ([#1111](https://github.com/databricks/cli/pull/1111)).
## Release v0.211.0 (2023-12-21)

CLI:
 * Upgrade Go SDK to 0.27.0 ([#1064](https://github.com/databricks/cli/pull/1064)).
 * Skip profile resolution if `DATABRICKS_AUTH_TYPE` is set ([#1068](https://github.com/databricks/cli/pull/1068)).
 * Do not allow input prompts in Git Bash terminal ([#1069](https://github.com/databricks/cli/pull/1069)).
 * Added output template for list-secrets command ([#1074](https://github.com/databricks/cli/pull/1074)).

Bundles:
* Set metadata fields required to enable break-glass UI for jobs ([#880](https://github.com/databricks/cli/pull/880)).
* Do not prompt for template values in Git Bash ([#1082](https://github.com/databricks/cli/pull/1082)).
* Tune output of bundle deploy command ([#1047](https://github.com/databricks/cli/pull/1047)).

API Changes:
 * Changed `databricks connections update` command with new required argument order.
 * Changed `databricks serving-endpoints update-config` command with new required argument order.
 * Added `databricks serving-endpoints put` command.
 * Removed `databricks account network-policy` command group.

OpenAPI commit 63caa3cb0c05045e81d3dcf2451fa990d8670f36 (2023-12-12)

Dependency updates:
 * Bump github.com/google/uuid from 1.4.0 to 1.5.0 ([#1073](https://github.com/databricks/cli/pull/1073)).
 * Bump golang.org/x/crypto from 0.16.0 to 0.17.0 ([#1076](https://github.com/databricks/cli/pull/1076)).

## Release v0.210.3 (2023-12-13)

Bundles:
 * Improve default template ([#1046](https://github.com/databricks/cli/pull/1046)).
 * Fix passthrough of pipeline notifications ([#1058](https://github.com/databricks/cli/pull/1058)).

Internal:
 * Stub out Python virtual environment installation for `labs` commands ([#1057](https://github.com/databricks/cli/pull/1057)).
 * Upgrade Terraform schema version to v1.31.1 ([#1055](https://github.com/databricks/cli/pull/1055)).


Dependency updates:
 * Bump github.com/hashicorp/hc-install from 0.6.1 to 0.6.2 ([#1054](https://github.com/databricks/cli/pull/1054)).
 * Bump github.com/databricks/databricks-sdk-go from 0.26.1 to 0.26.2 ([#1053](https://github.com/databricks/cli/pull/1053)).

## Release v0.210.2 (2023-12-06)

CLI:
 * Add documentation for positional args in commands generated from the Databricks OpenAPI specification ([#1033](https://github.com/databricks/cli/pull/1033)).
 * Ask for host when .databrickscfg doesn't exist ([#1041](https://github.com/databricks/cli/pull/1041)).
 * Add list of supported values for flags that represent an enum field ([#1036](https://github.com/databricks/cli/pull/1036)).

Bundles:
 * Fix panic when bundle auth resolution fails ([#1002](https://github.com/databricks/cli/pull/1002)).
 * Add versioning for bundle templates ([#972](https://github.com/databricks/cli/pull/972)).
 * Add support for conditional prompting in bundle init ([#971](https://github.com/databricks/cli/pull/971)).
 * Pass parameters to task when run with `--python-params` and `python_wheel_wrapper` is true ([#1037](https://github.com/databricks/cli/pull/1037)).
 * Change default_python template to auto-update version on each wheel build ([#1034](https://github.com/databricks/cli/pull/1034)).

Internal:
 * Rewrite the friendly log handler ([#1038](https://github.com/databricks/cli/pull/1038)).
 * Move bundle schema update to an internal module ([#1012](https://github.com/databricks/cli/pull/1012)).


Dependency updates:
 * Bump github.com/databricks/databricks-sdk-go from 0.26.0 to 0.26.1 ([#1040](https://github.com/databricks/cli/pull/1040)).

## Release v0.210.1 (2023-11-30)

This is a bugfix release to address issues with v0.210.0.

CLI:
 * Fix `panic:  is not set` ([#1027](https://github.com/databricks/cli/pull/1027)).
 * Fix `databricks configure` if new profile is specified ([#1030](https://github.com/databricks/cli/pull/1030)).
 * Filter out system clusters for `--configure-cluster` ([#1031](https://github.com/databricks/cli/pull/1031)).

Bundles:
 * Fixed panic when job has trigger and in development mode ([#1026](https://github.com/databricks/cli/pull/1026)).

Internal:
 * Use `fetch-tags` option in release workflows ([#1025](https://github.com/databricks/cli/pull/1025)).



## Release v0.210.0 (2023-11-29)

This release includes the new `databricks labs` command to install, manage, and run Databricks Labs projects.

CLI:
 * Add `--debug` as shortcut for `--log-level debug` ([#964](https://github.com/databricks/cli/pull/964)).
 * Improved usability of `databricks auth login ... --configure-cluster` ([#956](https://github.com/databricks/cli/pull/956)).
 * Make `databricks configure` save only explicit fields ([#973](https://github.com/databricks/cli/pull/973)).
 * Add `databricks labs` command group ([#914](https://github.com/databricks/cli/pull/914)).
 * Tolerate missing .databrickscfg file during `databricks auth login` ([#1003](https://github.com/databricks/cli/pull/1003)).
 * Add `--configure-cluster` flag to configure command ([#1005](https://github.com/databricks/cli/pull/1005)).
 * Fix bug where the account or workspace client could be `nil` ([#1020](https://github.com/databricks/cli/pull/1020)).

Bundles:
 * Do not allow empty descriptions for bundle template inputs ([#967](https://github.com/databricks/cli/pull/967)).
 * Added support for top-level permissions ([#928](https://github.com/databricks/cli/pull/928)).
 * Allow jobs to be manually unpaused in development mode ([#885](https://github.com/databricks/cli/pull/885)).
 * Fix template initialization from current working directory ([#976](https://github.com/databricks/cli/pull/976)).
 * Add `--tag` and `--branch` options to bundle init command ([#975](https://github.com/databricks/cli/pull/975)).
 * Work around DLT issue with `` not being set correctly ([#999](https://github.com/databricks/cli/pull/999)).
 * Enable `spark_jar_task` with local JAR libraries ([#993](https://github.com/databricks/cli/pull/993)).
 * Pass `USERPROFILE` environment variable to Terraform ([#1001](https://github.com/databricks/cli/pull/1001)).
 * Improve error message when path is not a bundle template ([#985](https://github.com/databricks/cli/pull/985)).
 * Correctly overwrite local state if remote state is newer ([#1008](https://github.com/databricks/cli/pull/1008)).
 * Add mlops-stacks to the default `databricks bundle init` prompt ([#988](https://github.com/databricks/cli/pull/988)).
 * Do not add wheel content hash in uploaded Python wheel path ([#1015](https://github.com/databricks/cli/pull/1015)).
 * Do not replace pipeline libraries if there are no matches for pattern ([#1021](https://github.com/databricks/cli/pull/1021)).

Internal:
 * Update CLI version in the VS Code extension during release ([#1014](https://github.com/databricks/cli/pull/1014)).

API Changes:
 * Changed `databricks functions create` command.
 * Changed `databricks metastores create` command with new required argument order.
 * Removed `databricks metastores enable-optimization` command.
 * Removed `databricks account o-auth-enrollment` command group.
 * Removed `databricks apps delete` command.
 * Removed `databricks apps get` command.
 * Added `databricks apps delete-app` command.
 * Added `databricks apps get-app` command.
 * Added `databricks apps get-app-deployment-status` command.
 * Added `databricks apps get-apps` command.
 * Added `databricks apps get-events` command.
 * Added `databricks account network-connectivity` command group.

OpenAPI commit 22f09783eb8a84d52026f856be3b2068f9498db3 (2023-11-23)

Dependency updates:
 * Bump golang.org/x/term from 0.13.0 to 0.14.0 ([#981](https://github.com/databricks/cli/pull/981)).
 * Bump github.com/hashicorp/terraform-json from 0.17.1 to 0.18.0 ([#979](https://github.com/databricks/cli/pull/979)).
 * Bump golang.org/x/oauth2 from 0.13.0 to 0.14.0 ([#982](https://github.com/databricks/cli/pull/982)).
 * Bump github.com/databricks/databricks-sdk-go from 0.24.0 to 0.25.0 ([#980](https://github.com/databricks/cli/pull/980)).
 * Bump github.com/databricks/databricks-sdk-go from 0.25.0 to 0.26.0 ([#1019](https://github.com/databricks/cli/pull/1019)).

## Release v0.209.1 (2023-11-08)

CLI:
 * Hide `--progress-format` global flag ([#965](https://github.com/databricks/cli/pull/965)).
 * Make configure command visible + fix bundle command description ([#961](https://github.com/databricks/cli/pull/961)).
 * Log process ID in each log entry ([#949](https://github.com/databricks/cli/pull/949)).
 * Improve error message when `--json` flag is specified ([#933](https://github.com/databricks/cli/pull/933)).

Bundles:
 * Remove validation for default value against pattern ([#959](https://github.com/databricks/cli/pull/959)).
 * Bundle path rewrites for dbt and SQL file tasks ([#962](https://github.com/databricks/cli/pull/962)).
 * Initialize variable definitions that are defined without properties ([#966](https://github.com/databricks/cli/pull/966)).

Internal:
 * Function to merge two instances of `config.Value` ([#938](https://github.com/databricks/cli/pull/938)).
 * Make to/from string methods private to the jsonschema package ([#942](https://github.com/databricks/cli/pull/942)).
 * Make Cobra runner compatible with testing interactive flows ([#957](https://github.com/databricks/cli/pull/957)).
 * Added `env.UserHomeDir(ctx)` for parallel-friendly tests ([#955](https://github.com/databricks/cli/pull/955)).


Dependency updates:
 * Bump golang.org/x/mod from 0.13.0 to 0.14.0 ([#954](https://github.com/databricks/cli/pull/954)).
 * Bump golang.org/x/text from 0.13.0 to 0.14.0 ([#953](https://github.com/databricks/cli/pull/953)).
 * Bump golang.org/x/sync from 0.4.0 to 0.5.0 ([#951](https://github.com/databricks/cli/pull/951)).
 * Bump github.com/spf13/cobra from 1.7.0 to 1.8.0 ([#950](https://github.com/databricks/cli/pull/950)).
 * Bump github.com/fatih/color from 1.15.0 to 1.16.0 ([#952](https://github.com/databricks/cli/pull/952)).

## Release v0.209.0 (2023-11-02)

CLI:
 * Added GitHub issue templates for CLI and DABs issues ([#925](https://github.com/databricks/cli/pull/925)).
 * Simplified code generation logic for handling path and request body parameters and JSON input ([#905](https://github.com/databricks/cli/pull/905)).


Bundles:
 * Fixed URL for bundle template documentation in init command help docs ([#903](https://github.com/databricks/cli/pull/903)).
 * Fixed pattern validation for input parameters in a bundle template ([#912](https://github.com/databricks/cli/pull/912)).
 * Fixed multiline description rendering for enum input parameters in bundle templates ([#916](https://github.com/databricks/cli/pull/916)).
 * Changed production mode check for whether identity used is a service principal to use UserName  ([#924](https://github.com/databricks/cli/pull/924)).
 * Changed bundle deploy to upload partial terraform state even if deployment fails ([#923](https://github.com/databricks/cli/pull/923)).
 * Added support for welcome messages to bundle templates ([#907](https://github.com/databricks/cli/pull/907)).
 * Added support for uploading bundle deployment metadata to WSFS ([#845](https://github.com/databricks/cli/pull/845)).


Internal:
 * Loading an empty yaml file yields a nil ([#906](https://github.com/databricks/cli/pull/906)).
 * Library to convert config.Value to Go struct ([#904](https://github.com/databricks/cli/pull/904)).
 * Remove default resolution of repo names against the Databricks Github account([#940](https://github.com/databricks/cli/pull/940)).
 * Run make fmt from fmt job ([#929](https://github.com/databricks/cli/pull/929)).
 * `make snapshot` to build file in `.databricks/databricks` ([#927](https://github.com/databricks/cli/pull/927)).
 * Add configuration normalization code ([#915](https://github.com/databricks/cli/pull/915)).

API Changes:
 * Added `databricks account network-policy` command group.

Dependency updates:
 * Bump Terraform provider from v1.28.0 to v1.29.0 ([#926](https://github.com/databricks/cli/pull/926)).
 * Bump the Go SDK in the CLI from v0.23 to v0.24 ([#919](https://github.com/databricks/cli/pull/919)).
 * Bump google.golang.org/grpc from 1.58.2 to 1.58.3 ([#920](https://github.com/databricks/cli/pull/920)).
 * Bump github.com/google/uuid from 1.3.1 to 1.4.0 ([#932](https://github.com/databricks/cli/pull/932)).

OpenAPI commit 5903bb39137fd76ac384b2044e425f9c56840e00 (2023-10-23)

## Release v0.208.2 (2023-10-23)

CLI:
 * Never load authentication configuration from bundle for sync command ([#889](https://github.com/databricks/cli/pull/889)).
 * Fixed requiring positional arguments for API URL parameters ([#878](https://github.com/databricks/cli/pull/878)).

Bundles:
 * Add support for validating CLI version when loading a jsonschema object ([#883](https://github.com/databricks/cli/pull/883)).
 * Do not emit wheel wrapper error when python_wheel_wrapper setting is true ([#894](https://github.com/databricks/cli/pull/894)).
 * Resolve configuration before performing verification ([#890](https://github.com/databricks/cli/pull/890)).
 * Fix wheel task not working with with 13.x clusters ([#898](https://github.com/databricks/cli/pull/898)).

Internal:
 * Skip prompt on completion hook ([#888](https://github.com/databricks/cli/pull/888)).
 * New YAML loader to support configuration location ([#828](https://github.com/databricks/cli/pull/828)).

Dependency updates:
 * Bump github.com/mattn/go-isatty from 0.0.19 to 0.0.20 ([#896](https://github.com/databricks/cli/pull/896)).

## Release v0.208.1 (2023-10-19)

CLI:
 * Fix rendering of streaming response ([#876](https://github.com/databricks/cli/pull/876)).

Bundles:
 * Rename MLOps Stack to MLOps Stacks ([#881](https://github.com/databricks/cli/pull/881)).
 * Support Python wheels larger than 10MB ([#879](https://github.com/databricks/cli/pull/879)).
 * Improve the output of the `databricks bundle init` command ([#795](https://github.com/databricks/cli/pull/795)).



## Release v0.208.0 (2023-10-16)

Note: this release includes a fix for the issue where zero values (for example
`num_workers: 0`) were not included in the request body.

CLI:
 * Use already instantiated WorkspaceClient in sync command ([#867](https://github.com/databricks/cli/pull/867)).

Bundles:
 * Support Unity Catalog Registered Models in bundles ([#846](https://github.com/databricks/cli/pull/846)).
 * Fixed merging task libraries from targets ([#868](https://github.com/databricks/cli/pull/868)).
 * Add alias for mlops-stack template URL ([#869](https://github.com/databricks/cli/pull/869)).

API Changes:
 * Changed `databricks account billable-usage download` command to start returning output.
 * Changed `databricks account storage-credentials delete` command with new required argument order.
 * Changed `databricks account storage-credentials get` command with new required argument order.
 * Changed `databricks account storage-credentials update` command with new required argument order.
 * Added `databricks workspace-bindings get-bindings` command.
 * Added `databricks workspace-bindings update-bindings` command.
 * Removed `databricks account network-policy` command group.
 * Changed `databricks ip-access-lists list` command to return output.

OpenAPI commit 493a76554afd3afdd15dc858773d01643f80352a (2023-10-12)

Dependency updates:
 * Update Go SDK to 0.23.0 and use custom marshaller ([#772](https://github.com/databricks/cli/pull/772)).
 * Bump Terraform provider to v1.28.0 ([#871](https://github.com/databricks/cli/pull/871)).
 * Bump golang.org/x/net from 0.16.0 to 0.17.0 ([#863](https://github.com/databricks/cli/pull/863)).
 * Bump github.com/hashicorp/hc-install from 0.6.0 to 0.6.1 ([#870](https://github.com/databricks/cli/pull/870)).

## Release v0.207.1 (2023-10-11)

CLI:
 * Improve `workspace import` command by allowing references to local files for content ([#793](https://github.com/databricks/cli/pull/793)).
 * Add `--file` flag to workspace export command ([#794](https://github.com/databricks/cli/pull/794)).
 * Ensure profile flag is respected for sync command ([#837](https://github.com/databricks/cli/pull/837)).
 * Add hint to delete sync snapshot if parsing fails ([#853](https://github.com/databricks/cli/pull/853)).
 * Use profile information when getting a token using the CLI ([#855](https://github.com/databricks/cli/pull/855)).

Bundles:
 * Minor template tweaks ([#832](https://github.com/databricks/cli/pull/832)).
 * Fixed using repo files as pipeline libraries ([#847](https://github.com/databricks/cli/pull/847)).
 * Support .gitignore syntax in sync section and make sure it works recursively ([#854](https://github.com/databricks/cli/pull/854)).
 * Allow target overrides for sync section ([#856](https://github.com/databricks/cli/pull/856)).

Internal:
 * Fix import export integration tests on windows ([#842](https://github.com/databricks/cli/pull/842)).
 * Fix workspace import test ([#844](https://github.com/databricks/cli/pull/844)).
 * Automatically create a release PR in homebrew-tap repo ([#841](https://github.com/databricks/cli/pull/841)).


Dependency updates:
 * Bump golang.org/x/term from 0.12.0 to 0.13.0 ([#852](https://github.com/databricks/cli/pull/852)).
 * Bump golang.org/x/mod from 0.12.0 to 0.13.0 ([#851](https://github.com/databricks/cli/pull/851)).
 * Bump golang.org/x/sync from 0.3.0 to 0.4.0 ([#849](https://github.com/databricks/cli/pull/849)).
 * Bump golang.org/x/oauth2 from 0.12.0 to 0.13.0 ([#850](https://github.com/databricks/cli/pull/850)).

## Release v0.207.0 (2023-10-04)

CLI:
 * Refactor change computation for sync ([#785](https://github.com/databricks/cli/pull/785)).

Bundles:
 * Allow digits in the generated short name ([#820](https://github.com/databricks/cli/pull/820)).
 * Emit an error when incompatible all purpose cluster used with Python wheel tasks ([#823](https://github.com/databricks/cli/pull/823)).
 * Use normalized short name for tag value in development mode ([#821](https://github.com/databricks/cli/pull/821)).
 * Added `python.DetectInterpreters` and other utils ([#805](https://github.com/databricks/cli/pull/805)).
 * Mark artifacts properties as optional ([#834](https://github.com/databricks/cli/pull/834)).
 * Added support for glob patterns in pipeline libraries section ([#833](https://github.com/databricks/cli/pull/833)).

Internal:
 * Run tests to verify backend tag validation behavior ([#814](https://github.com/databricks/cli/pull/814)).
 * Library to validate and normalize cloud specific tags ([#819](https://github.com/databricks/cli/pull/819)).
 * Added test to submit and run various Python tasks on multiple DBR versions ([#806](https://github.com/databricks/cli/pull/806)).
 * Create a release PR in setup-cli repo on tag push ([#827](https://github.com/databricks/cli/pull/827)).

API Changes:
 * Changed `databricks account metastore-assignments list` command to return .
 * Changed `databricks jobs cancel-all-runs` command with new required argument order.
 * Added `databricks account o-auth-published-apps` command group.
 * Changed `databricks serving-endpoints query` command . New request type is .
 * Added `databricks serving-endpoints patch` command.
 * Added `databricks credentials-manager` command group.
 * Added `databricks settings` command group.
 * Changed `databricks clean-rooms list` command to require request of .
 * Changed `databricks statement-execution execute-statement` command with new required argument order.

OpenAPI commit bcbf6e851e3d82fd910940910dd31c10c059746c (2023-10-02)
Dependency updates:
 * Bump github.com/google/uuid from 1.3.0 to 1.3.1 ([#825](https://github.com/databricks/cli/pull/825)).
 * Updated Go SDK to 0.22.0 ([#831](https://github.com/databricks/cli/pull/831)).

## Release v0.206.0 (2023-09-27)

Bundles:
 * Enable target overrides for pipeline clusters ([#792](https://github.com/databricks/cli/pull/792)).
 * Add support for regex patterns in template schema ([#768](https://github.com/databricks/cli/pull/768)).
 * Make the default `databricks bundle init` template more self-explanatory ([#796](https://github.com/databricks/cli/pull/796)).
 * Make a notebook wrapper for Python wheel tasks optional ([#797](https://github.com/databricks/cli/pull/797)).
 * Added a warning when Python wheel wrapper needs to be used ([#807](https://github.com/databricks/cli/pull/807)).

Internal:
 * Added `process.Background()` and `process.Forwarded()` ([#804](https://github.com/databricks/cli/pull/804)).

Dependency updates:
 * Bump golang.org/x/term from 0.11.0 to 0.12.0 ([#798](https://github.com/databricks/cli/pull/798)).
 * Bump github.com/hashicorp/terraform-exec from 0.18.1 to 0.19.0 ([#801](https://github.com/databricks/cli/pull/801)).
 * Bump golang.org/x/oauth2 from 0.11.0 to 0.12.0 ([#802](https://github.com/databricks/cli/pull/802)).

## Release v0.205.2 (2023-09-21)

CLI:
 * Prompt for profile only in interactive mode ([#788](https://github.com/databricks/cli/pull/788)).

Internal:
 * Added setup Python action ([#789](https://github.com/databricks/cli/pull/789)).


## Release v0.205.1 (2023-09-20)

Bundles:
 * Use enums for default python template ([#765](https://github.com/databricks/cli/pull/765)).
 * Make bundle deploy work if no resources are defined ([#767](https://github.com/databricks/cli/pull/767)).
 * Added support for experimental scripts section ([#632](https://github.com/databricks/cli/pull/632)).
 * Error when unknown keys are encounters during template execution ([#766](https://github.com/databricks/cli/pull/766)).
 * Fall back to full Git clone if shallow clone is not supported ([#775](https://github.com/databricks/cli/pull/775)).
 * Enable environment overrides for job tasks ([#779](https://github.com/databricks/cli/pull/779)).
 * Increase timeout waiting for job run to 1 day ([#786](https://github.com/databricks/cli/pull/786)).

Internal:
 * Update Go SDK to v0.19.3 (unreleased) ([#778](https://github.com/databricks/cli/pull/778)).



## Release v0.205.0 (2023-09-12)

This release marks the public preview phase of Databricks Asset Bundles.

For more information, please refer to our online documentation at
https://docs.databricks.com/en/dev-tools/bundles/.

CLI:
 * Prompt once for a client profile ([#727](https://github.com/databricks/cli/pull/727)).

Bundles:
 * Use clearer error message when no interpolation value is found. ([#764](https://github.com/databricks/cli/pull/764)).
 * Use interactive prompt to select resource to run if not specified ([#762](https://github.com/databricks/cli/pull/762)).
 * Add documentation link bundle command group description ([#770](https://github.com/databricks/cli/pull/770)).


## Release v0.204.1 (2023-09-11)

Bundles:
 * Fix conversion of job parameters ([#744](https://github.com/databricks/cli/pull/744)).
 * Add schema and config validation to jsonschema package ([#740](https://github.com/databricks/cli/pull/740)).
 * Support Model Serving Endpoints in bundles ([#682](https://github.com/databricks/cli/pull/682)).
 * Do not include empty output in job run output ([#749](https://github.com/databricks/cli/pull/749)).
 * Fixed marking libraries from DBFS as remote ([#750](https://github.com/databricks/cli/pull/750)).
 * Process only Python wheel tasks which have local libraries used ([#751](https://github.com/databricks/cli/pull/751)).
 * Add enum support for bundle templates ([#668](https://github.com/databricks/cli/pull/668)).
 * Apply Python wheel trampoline if workspace library is used ([#755](https://github.com/databricks/cli/pull/755)).
 * List available targets when incorrect target passed ([#756](https://github.com/databricks/cli/pull/756)).
 * Make bundle and sync fields optional ([#757](https://github.com/databricks/cli/pull/757)).
 * Consolidate environment variable interaction ([#747](https://github.com/databricks/cli/pull/747)).

Internal:
 * Update Go SDK to v0.19.1 ([#759](https://github.com/databricks/cli/pull/759)).



## Release v0.204.0 (2023-09-06)

This release includes permission related commands for a subset of workspace
services where they apply. These complement the `permissions` command and
do not require specification of the object type to work with, as that is
implied by the command they are nested under.

CLI:
 * Group permission related commands ([#730](https://github.com/databricks/cli/pull/730)).

Bundles:
 * Fixed artifact file uploading on Windows and wheel execution on DBR 13.3 ([#722](https://github.com/databricks/cli/pull/722)).
 * Make resource and artifact paths in bundle config relative to config folder ([#708](https://github.com/databricks/cli/pull/708)).
 * Add support for ordering of input prompts ([#662](https://github.com/databricks/cli/pull/662)).
 * Fix IsServicePrincipal() only working for workspace admins ([#732](https://github.com/databricks/cli/pull/732)).
 * databricks bundle init template v1 ([#686](https://github.com/databricks/cli/pull/686)).
 * databricks bundle init template v2: optional stubs, DLT support ([#700](https://github.com/databricks/cli/pull/700)).
 * Show 'databricks bundle init' template in CLI prompt ([#725](https://github.com/databricks/cli/pull/725)).
 * Include  in set of environment variables to pass along. ([#736](https://github.com/databricks/cli/pull/736)).

Internal:
 * Update Go SDK to v0.19.0 ([#729](https://github.com/databricks/cli/pull/729)).
 * Replace API call to test configuration with dummy authenticate call ([#728](https://github.com/databricks/cli/pull/728)).

API Changes:
 * Changed `databricks account storage-credentials create` command to return .
 * Changed `databricks account storage-credentials get` command to return .
 * Changed `databricks account storage-credentials list` command to return .
 * Changed `databricks account storage-credentials update` command to return .
 * Changed `databricks connections create` command with new required argument order.
 * Changed `databricks connections update` command with new required argument order.
 * Changed `databricks volumes create` command with new required argument order.
 * Added `databricks artifact-allowlists` command group.
 * Added `databricks model-versions` command group.
 * Added `databricks registered-models` command group.
 * Added `databricks cluster-policies get-permission-levels` command.
 * Added `databricks cluster-policies get-permissions` command.
 * Added `databricks cluster-policies set-permissions` command.
 * Added `databricks cluster-policies update-permissions` command.
 * Added `databricks clusters get-permission-levels` command.
 * Added `databricks clusters get-permissions` command.
 * Added `databricks clusters set-permissions` command.
 * Added `databricks clusters update-permissions` command.
 * Added `databricks instance-pools get-permission-levels` command.
 * Added `databricks instance-pools get-permissions` command.
 * Added `databricks instance-pools set-permissions` command.
 * Added `databricks instance-pools update-permissions` command.
 * Added `databricks files` command group.
 * Changed `databricks permissions set` command to start returning .
 * Changed `databricks permissions update` command to start returning .
 * Added `databricks users get-permission-levels` command.
 * Added `databricks users get-permissions` command.
 * Added `databricks users set-permissions` command.
 * Added `databricks users update-permissions` command.
 * Added `databricks jobs get-permission-levels` command.
 * Added `databricks jobs get-permissions` command.
 * Added `databricks jobs set-permissions` command.
 * Added `databricks jobs update-permissions` command.
 * Changed `databricks experiments get-by-name` command to return .
 * Changed `databricks experiments get-experiment` command to return .
 * Added `databricks experiments delete-runs` command.
 * Added `databricks experiments get-permission-levels` command.
 * Added `databricks experiments get-permissions` command.
 * Added `databricks experiments restore-runs` command.
 * Added `databricks experiments set-permissions` command.
 * Added `databricks experiments update-permissions` command.
 * Added `databricks model-registry get-permission-levels` command.
 * Added `databricks model-registry get-permissions` command.
 * Added `databricks model-registry set-permissions` command.
 * Added `databricks model-registry update-permissions` command.
 * Added `databricks pipelines get-permission-levels` command.
 * Added `databricks pipelines get-permissions` command.
 * Added `databricks pipelines set-permissions` command.
 * Added `databricks pipelines update-permissions` command.
 * Added `databricks serving-endpoints get-permission-levels` command.
 * Added `databricks serving-endpoints get-permissions` command.
 * Added `databricks serving-endpoints set-permissions` command.
 * Added `databricks serving-endpoints update-permissions` command.
 * Added `databricks token-management get-permission-levels` command.
 * Added `databricks token-management get-permissions` command.
 * Added `databricks token-management set-permissions` command.
 * Added `databricks token-management update-permissions` command.
 * Changed `databricks dashboards create` command with new required argument order.
 * Added `databricks warehouses get-permission-levels` command.
 * Added `databricks warehouses get-permissions` command.
 * Added `databricks warehouses set-permissions` command.
 * Added `databricks warehouses update-permissions` command.
 * Added `databricks dashboard-widgets` command group.
 * Added `databricks query-visualizations` command group.
 * Added `databricks repos get-permission-levels` command.
 * Added `databricks repos get-permissions` command.
 * Added `databricks repos set-permissions` command.
 * Added `databricks repos update-permissions` command.
 * Added `databricks secrets get-secret` command.
 * Added `databricks workspace get-permission-levels` command.
 * Added `databricks workspace get-permissions` command.
 * Added `databricks workspace set-permissions` command.
 * Added `databricks workspace update-permissions` command.

OpenAPI commit 09a7fa63d9ae243e5407941f200960ca14d48b07 (2023-09-04)

## Release v0.203.3 (2023-08-30)

Bundles:
 * Support cluster overrides with cluster_key and compute_key ([#696](https://github.com/databricks/cli/pull/696)).
 * Allow referencing local Python wheels without artifacts section defined ([#703](https://github.com/databricks/cli/pull/703)).
 * Fixed --environment flag ([#705](https://github.com/databricks/cli/pull/705)).
 * Correctly identify local paths in libraries section ([#702](https://github.com/databricks/cli/pull/702)).
 * Fixed path joining in FindFilesWithSuffixInPath ([#704](https://github.com/databricks/cli/pull/704)).
 *  Added transformation mutator for Python wheel task for them to work on DBR <13.1 ([#635](https://github.com/databricks/cli/pull/635)).

Internal:
 * Add a foundation for built-in templates ([#685](https://github.com/databricks/cli/pull/685)).
 * Test transform when no Python wheel tasks defined ([#714](https://github.com/databricks/cli/pull/714)).
 * Pin Terraform binary version to 1.5.5 ([#715](https://github.com/databricks/cli/pull/715)).
 * Cleanup after "Add a foundation for built-in templates" ([#707](https://github.com/databricks/cli/pull/707)).
 * Filter down to Python wheel tasks only for trampoline ([#712](https://github.com/databricks/cli/pull/712)).
 * Update Terraform provider schema structs from 1.23.0 ([#713](https://github.com/databricks/cli/pull/713)).

## Release v0.203.2 (2023-08-24)

CLI:
 * Added `databricks account o-auth-enrollment enable` command ([#687](https://github.com/databricks/cli/pull/687)).

Bundles:
 * Do not try auto detect Python package if no Python wheel tasks defined ([#674](https://github.com/databricks/cli/pull/674)).
 * Renamed `environments` to `targets` in bundle configuration ([#670](https://github.com/databricks/cli/pull/670)).
 * Rename init project-dir flag to output-dir ([#676](https://github.com/databricks/cli/pull/676)).
 * Added support for sync.include and sync.exclude sections ([#671](https://github.com/databricks/cli/pull/671)).
 * Add template directory flag for bundle templates ([#675](https://github.com/databricks/cli/pull/675)).
 * Never ignore root directory when enumerating files in a repository ([#683](https://github.com/databricks/cli/pull/683)).
 * Improve 'mode' error message ([#681](https://github.com/databricks/cli/pull/681)).
 * Added run_as section for bundle configuration ([#692](https://github.com/databricks/cli/pull/692)).

## Release v0.203.1 (2023-08-16)

CLI:
 * Always resolve .databrickscfg file ([#659](https://github.com/databricks/cli/pull/659)).

Bundles:
 * Add internal tag for bundle fields to be skipped from schema ([#636](https://github.com/databricks/cli/pull/636)).
 * Log the bundle root configuration file if applicable ([#657](https://github.com/databricks/cli/pull/657)).
 * Execute paths without the .tmpl extension as templates ([#654](https://github.com/databricks/cli/pull/654)).
 * Enable environment overrides for job clusters ([#658](https://github.com/databricks/cli/pull/658)).
 * Merge artifacts and resources block with overrides enabled ([#660](https://github.com/databricks/cli/pull/660)).
 * Locked terraform binary version to <= 1.5.5 ([#666](https://github.com/databricks/cli/pull/666)).
 * Return better error messages for invalid JSON schema types in templates ([#661](https://github.com/databricks/cli/pull/661)).
 * Use custom prompter for bundle template inputs ([#663](https://github.com/databricks/cli/pull/663)).
 * Add map and pair helper functions for bundle templates ([#665](https://github.com/databricks/cli/pull/665)).
 * Correct name for force acquire deploy flag ([#656](https://github.com/databricks/cli/pull/656)).
 * Confirm that override with a zero value doesn't work ([#669](https://github.com/databricks/cli/pull/669)).

Internal:
 * Consolidate functions in libs/git ([#652](https://github.com/databricks/cli/pull/652)).
 * Upgraded Go version to 1.21 ([#664](https://github.com/databricks/cli/pull/664)).

## Release v0.203.0 (2023-08-10)

CLI:
 * Infer host from profile during `auth login` ([#629](https://github.com/databricks/cli/pull/629)).

Bundles:
 * Extend deployment mode support ([#577](https://github.com/databricks/cli/pull/577)).
 * Add validation for Git settings in bundles ([#578](https://github.com/databricks/cli/pull/578)).
 * Only treat files with .tmpl extension as templates ([#594](https://github.com/databricks/cli/pull/594)).
 * Add JSON schema validation for input template parameters ([#598](https://github.com/databricks/cli/pull/598)).
 * Add DATABRICKS_BUNDLE_INCLUDE_PATHS to specify include paths through env vars ([#591](https://github.com/databricks/cli/pull/591)).
 * Initialise a empty default bundle if BUNDLE_ROOT and DATABRICKS_BUNDLE_INCLUDES env vars are present ([#604](https://github.com/databricks/cli/pull/604)).
 * Regenerate bundle resource structs from latest Terraform provider ([#633](https://github.com/databricks/cli/pull/633)).
 * Fixed processing jobs libraries with remote path ([#638](https://github.com/databricks/cli/pull/638)).
 * Add unit test for file name execution during rendering ([#640](https://github.com/databricks/cli/pull/640)).
 * Add bundle init command and support for prompting user for input values ([#631](https://github.com/databricks/cli/pull/631)).
 * Fix bundle git branch validation ([#645](https://github.com/databricks/cli/pull/645)).

Internal:
 * Fix mkdir integration test on GCP ([#620](https://github.com/databricks/cli/pull/620)).
 * Fix git clone integration test for non-existing repo ([#610](https://github.com/databricks/cli/pull/610)).
 * Remove push to main trigger for build workflow ([#621](https://github.com/databricks/cli/pull/621)).
 * Remove workflow to publish binaries to S3 ([#622](https://github.com/databricks/cli/pull/622)).
 * Fix failing fs mkdir test on azure ([#627](https://github.com/databricks/cli/pull/627)).
 * Print y/n options when displaying prompts using cmdio.Ask ([#650](https://github.com/databricks/cli/pull/650)).

API Changes:
 * Changed `databricks account metastore-assignments create` command to not return anything.
 * Added `databricks account network-policy` command group.

OpenAPI commit 7b57ba3a53f4de3d049b6a24391fe5474212daf8 (2023-07-28)

Dependency updates:
 * Bump OpenAPI specification & Go SDK Version ([#624](https://github.com/databricks/cli/pull/624)).
 * Bump golang.org/x/term from 0.10.0 to 0.11.0 ([#643](https://github.com/databricks/cli/pull/643)).
 * Bump golang.org/x/text from 0.11.0 to 0.12.0 ([#642](https://github.com/databricks/cli/pull/642)).
 * Bump golang.org/x/oauth2 from 0.10.0 to 0.11.0 ([#641](https://github.com/databricks/cli/pull/641)).

## Release v0.202.0 (2023-07-27)

Breaking Change:
 * Require include glob patterns to be explicitly defined ([#602](https://github.com/databricks/cli/pull/602)).

Bundles:
 * Add support for more SDK config options ([#587](https://github.com/databricks/cli/pull/587)).
 * Add template renderer for Databricks templates ([#589](https://github.com/databricks/cli/pull/589)).
 * Fix formatting in renderer.go ([#593](https://github.com/databricks/cli/pull/593)).
 * Fixed python wheel test ([#608](https://github.com/databricks/cli/pull/608)).
 * Auto detect Python wheel packages and infer build command ([#603](https://github.com/databricks/cli/pull/603)).
 * Added support for artifacts building for bundles ([#583](https://github.com/databricks/cli/pull/583)).
 * Add support for cloning repositories ([#544](https://github.com/databricks/cli/pull/544)).
 * Add regexp compile helper function for templates ([#601](https://github.com/databricks/cli/pull/601)).
 * Add unit test that raw strings are printed as is ([#599](https://github.com/databricks/cli/pull/599)).

Internal:
 * Fix tests under ./cmd/configure if DATABRICKS_TOKEN is set ([#605](https://github.com/databricks/cli/pull/605)).
 * Remove dependency on global state in generated commands ([#595](https://github.com/databricks/cli/pull/595)).
 * Remove dependency on global state for the root command ([#606](https://github.com/databricks/cli/pull/606)).
 * Add merge_group trigger for build ([#612](https://github.com/databricks/cli/pull/612)).
 * Added support for build command chaining and error on missing wheel ([#607](https://github.com/databricks/cli/pull/607)).
 * Add TestAcc prefix to filer test and fix any failing tests ([#611](https://github.com/databricks/cli/pull/611)).
 * Add url parse helper function for templates ([#600](https://github.com/databricks/cli/pull/600)).
 * Remove dependency on global state for remaining commands ([#613](https://github.com/databricks/cli/pull/613)).
 * Update CHANGELOG template ([#588](https://github.com/databricks/cli/pull/588)).



## Release v0.201.0 (2023-07-18)

CLI:
 * Support tab completion for profiles ([#572](https://github.com/databricks/cli/pull/572)).
 * Improve auth login experience ([#570](https://github.com/databricks/cli/pull/570)).
 * Integrate with auto-release infra ([#581](https://github.com/databricks/cli/pull/581)).

Bundles:
 * Add development runs ([#522](https://github.com/databricks/cli/pull/522)).
 * Correctly use --profile flag passed for all bundle commands ([#571](https://github.com/databricks/cli/pull/571)).
 * Disallow notebooks in paths where files are expected ([#573](https://github.com/databricks/cli/pull/573)).
 * Remove base path checks during sync ([#576](https://github.com/databricks/cli/pull/576)).
 * First look for databricks.yml before falling back to bundle.yml ([#580](https://github.com/databricks/cli/pull/580)).

API Changes:
 * Removed `databricks metastores maintenance` command.
 * Added `databricks metastores enable-optimization` command.
 * Added `databricks tables update` command.
 * Changed `databricks account settings delete-personal-compute-setting` command with new required argument order.
 * Changed `databricks account settings read-personal-compute-setting` command with new required argument order.
 * Added `databricks clean-rooms` command group.

OpenAPI commit 850a075ed9758d21a6bc4409506b48c8b9f93ab4 (2023-07-18)

Dependency updates:
 * Bump golang.org/x/term from 0.9.0 to 0.10.0 ([#567](https://github.com/databricks/cli/pull/567)).
 * Bump golang.org/x/oauth2 from 0.9.0 to 0.10.0 ([#566](https://github.com/databricks/cli/pull/566)).
 * Bump golang.org/x/mod from 0.11.0 to 0.12.0 ([#568](https://github.com/databricks/cli/pull/568)).
 * Bump github.com/databricks/databricks-sdk-go from 0.12.0 to 0.13.0 ([#585](https://github.com/databricks/cli/pull/585)).

## Release v0.200.2 (2023-07-10)

CLI:
* Fix secrets put-secret command ([#545](https://github.com/databricks/cli/pull/545)).
* Fixed ignoring required positional parameters when --json flag is provided ([#535](https://github.com/databricks/cli/pull/535)).
* Update cp help message to not require file scheme ([#554](https://github.com/databricks/cli/pull/554)).

Bundles:
* Fix: bundle destroy fails when bundle.tf.json file is deleted ([#519](https://github.com/databricks/cli/pull/519)).
* Fixed error reporting when included invalid files in include section ([#543](https://github.com/databricks/cli/pull/543)).
* Make top level workspace optional in JSON schema ([#562](https://github.com/databricks/cli/pull/562)).
* Propagate TF_CLI_CONFIG_FILE env variable ([#555](https://github.com/databricks/cli/pull/555)).
* Update Terraform provider schema structs ([#563](https://github.com/databricks/cli/pull/563)).
* Update inline JSON schema documentation ([#557](https://github.com/databricks/cli/pull/557)).

Dependencies:
* Bump Go SDK to v0.12.0 ([#540](https://github.com/databricks/cli/pull/540)).
* Bump github.com/hashicorp/terraform-json from 0.17.0 to 0.17.1 ([#541](https://github.com/databricks/cli/pull/541)).

## Release v0.200.1 (2023-06-28)

CLI:
* Add --absolute flag for ls command ([#508](https://github.com/databricks/cli/pull/508)).
* Add dbfs scheme prefix to paths in cp command output ([#516](https://github.com/databricks/cli/pull/516)).
* Add provider detection to the repos create command ([#528](https://github.com/databricks/cli/pull/528)).
* Added configure-cluster flag for auth login ([#500](https://github.com/databricks/cli/pull/500)).
* Added prompts for Databricks profile for auth login command ([#502](https://github.com/databricks/cli/pull/502)).
* Allow specifying repo by path for repos commands ([#526](https://github.com/databricks/cli/pull/526)).
* Decode contents by default in workspace export command ([#531](https://github.com/databricks/cli/pull/531)).
* Fixed jobs create command to only accept JSON payload ([#498](https://github.com/databricks/cli/pull/498)).
* Make local files default for fs commands ([#506](https://github.com/databricks/cli/pull/506)).
* Remove \r from new line print statments ([#509](https://github.com/databricks/cli/pull/509)).
* Remove extra call to filer.Stat in dbfs filer.Read ([#515](https://github.com/databricks/cli/pull/515)).
* Update alerts command integration test ([#512](https://github.com/databricks/cli/pull/512)).
* Update variable regex to support hyphens ([#503](https://github.com/databricks/cli/pull/503)).

Bundles:
* Add DATABRICKS_BUNDLE_TMP env variable ([#462](https://github.com/databricks/cli/pull/462)).
* Update Terraform provider schema structs ([#504](https://github.com/databricks/cli/pull/504)).

Dependencies:
* Bump github.com/databricks/databricks-sdk-go from 0.9.1-0.20230614092458-b5bbc1c8dabb to 0.10.0 ([#497](https://github.com/databricks/cli/pull/497)).

Internal:
* Use direct download for workspace filer read ([#514](https://github.com/databricks/cli/pull/514)).

## Release v0.200.0 (2023-06-20)

This version marks the first version available as public preview.

The minor bump to 200 better disambiguates between Databricks CLI "v1" (the Python version)
and this version, Databricks CLI "v2". The minor version of 0.100 may look lower than 0.17
to some, whereas 200 does not. This bump has no other significance.

CLI:
 * Add filer.Filer implementation backed by the Files API ([#474](https://github.com/databricks/cli/pull/474)).
 * Add fs cp command ([#463](https://github.com/databricks/cli/pull/463)).
 * Correctly set ExactArgs if generated command has positional arguments ([#488](https://github.com/databricks/cli/pull/488)).
 * Do not use white color as string output ([#489](https://github.com/databricks/cli/pull/489)).
 * Update README to reflect public preview status ([#491](https://github.com/databricks/cli/pull/491)).

Bundles:
 * Fix force flag not working for bundle destroy ([#434](https://github.com/databricks/cli/pull/434)).
 * Fix locker unlock for destroy ([#492](https://github.com/databricks/cli/pull/492)).
 * Use better error assertions and clean up locker API ([#490](https://github.com/databricks/cli/pull/490)).

Dependencies:
 * Bump golang.org/x/mod from 0.10.0 to 0.11.0 ([#496](https://github.com/databricks/cli/pull/496)).
 * Bump golang.org/x/sync from 0.2.0 to 0.3.0 ([#495](https://github.com/databricks/cli/pull/495)).

## Release v0.100.4 (2023-06-15)

CLI:
 * Add workspace import-dir command ([#456](https://github.com/databricks/cli/pull/456)).
 * Annotate generated commands with OpenAPI package name ([#466](https://github.com/databricks/cli/pull/466)).
 * Associate generated commands with command groups ([#475](https://github.com/databricks/cli/pull/475)).
 * Disable shell completions for generated commands ([#483](https://github.com/databricks/cli/pull/483)).
 * Include [DEFAULT] section header when writing ~/.databrickscfg ([#464](https://github.com/databricks/cli/pull/464)).
 * Pass through proxy related environment variables ([#465](https://github.com/databricks/cli/pull/465)).
 * Restore flags to original values on test completion ([#470](https://github.com/databricks/cli/pull/470)).
 * Update configure command ([#482](https://github.com/databricks/cli/pull/482)).

Dependencies:
 * Bump SDK to latest ([#473](https://github.com/databricks/cli/pull/473)).

## Release v0.100.3 (2023-06-12)

CLI:
 * Add directory tracking to sync ([#425](https://github.com/databricks/cli/pull/425)).
 * Add fs cat command for dbfs files ([#430](https://github.com/databricks/cli/pull/430)).
 * Add fs ls command for dbfs ([#429](https://github.com/databricks/cli/pull/429)).
 * Add fs mkdirs command for dbfs ([#432](https://github.com/databricks/cli/pull/432)).
 * Add fs rm command for dbfs ([#433](https://github.com/databricks/cli/pull/433)).
 * Add installation instructions ([#458](https://github.com/databricks/cli/pull/458)).
 * Add new line to cmdio JSON rendering ([#443](https://github.com/databricks/cli/pull/443)).
 * Add profile on `databricks auth login` ([#423](https://github.com/databricks/cli/pull/423)).
 * Add readable console logger ([#370](https://github.com/databricks/cli/pull/370)).
 * Add workspace export-dir command ([#449](https://github.com/databricks/cli/pull/449)).
 * Added secrets input prompt for secrets put-secret command ([#413](https://github.com/databricks/cli/pull/413)).
 * Added spinner when loading command prompts ([#420](https://github.com/databricks/cli/pull/420)).
 * Better error message if can not load prompts ([#437](https://github.com/databricks/cli/pull/437)).
 * Changed service template to correctly handle required positional arguments ([#405](https://github.com/databricks/cli/pull/405)).
 * Do not generate prompts for certain commands ([#438](https://github.com/databricks/cli/pull/438)).
 * Do not prompt for List methods ([#411](https://github.com/databricks/cli/pull/411)).
 * Do not use FgWhite and FgBlack for terminal output ([#435](https://github.com/databricks/cli/pull/435)).
 * Skip path translation of job task for jobs with a Git source ([#404](https://github.com/databricks/cli/pull/404)).
 * Tweak profile prompt ([#454](https://github.com/databricks/cli/pull/454)).
 * Update with the latest Go SDK ([#457](https://github.com/databricks/cli/pull/457)).
 * Use cmdio in version command for `--output` flag ([#419](https://github.com/databricks/cli/pull/419)).

Bundles:
 * Check for nil environment before accessing it ([#453](https://github.com/databricks/cli/pull/453)).

Dependencies:
 * Bump github.com/hashicorp/terraform-json from 0.16.0 to 0.17.0 ([#459](https://github.com/databricks/cli/pull/459)).
 * Bump github.com/mattn/go-isatty from 0.0.18 to 0.0.19 ([#412](https://github.com/databricks/cli/pull/412)).

Internal:
 * Add Mkdir and ReadDir functions to filer.Filer interface ([#414](https://github.com/databricks/cli/pull/414)).
 * Add Stat function to filer.Filer interface ([#421](https://github.com/databricks/cli/pull/421)).
 * Add check for path is a directory in filer.ReadDir ([#426](https://github.com/databricks/cli/pull/426)).
 * Add fs.FS adapter for the filer interface ([#422](https://github.com/databricks/cli/pull/422)).
 * Add implementation of filer.Filer for local filesystem ([#460](https://github.com/databricks/cli/pull/460)).
 * Allow equivalence checking of filer errors to fs errors ([#416](https://github.com/databricks/cli/pull/416)).
 * Fix locker integration test ([#417](https://github.com/databricks/cli/pull/417)).
 * Implement DBFS filer ([#139](https://github.com/databricks/cli/pull/139)).
 * Include recursive deletion in filer interface ([#442](https://github.com/databricks/cli/pull/442)).
 * Make filer.Filer return fs.DirEntry from ReadDir ([#415](https://github.com/databricks/cli/pull/415)).
 * Speed up sync integration tests ([#428](https://github.com/databricks/cli/pull/428)).

## Release v0.100.2 (2023-05-26)

CLI:
* Reduce parallellism in locker integration test ([#407](https://github.com/databricks/bricks/pull/407)).

Bundles:
* Don't pass synthesized TMPDIR if not already set ([#409](https://github.com/databricks/bricks/pull/409)).
* Added support for bundle.Seq, simplified Mutator.Apply interface ([#403](https://github.com/databricks/bricks/pull/403)).
* Regenerated internal schema structs based on Terraform provider schemas ([#401](https://github.com/databricks/bricks/pull/401)).

## Release v0.100.1 (2023-05-23)

CLI:
* Sync: Gracefully handle broken notebook files ([#398](https://github.com/databricks/cli/pull/398)).
* Add version flag to print version and exit ([#394](https://github.com/databricks/cli/pull/394)).
* Pass temporary directory environment variables to subprocesses ([#395](https://github.com/databricks/cli/pull/395)).
* Rename environment variables `BRICKS_` -> `DATABRICKS_` ([#393](https://github.com/databricks/cli/pull/393)).
* Update to Go SDK v0.9.0 ([#396](https://github.com/databricks/cli/pull/396)).

## Release v0.100.0 (2023-05-16)

This release bumps the minor version to 100 to disambiguate between Databricks CLI "v1" (the Python version)
and this version, Databricks CLI "v2". This release is a major rewrite of the CLI, and is not backwards compatible.

CLI:
* Rename bricks -> databricks ([#389](https://github.com/databricks/cli/pull/389)).

Bundles:
* Added ability for deferred mutator execution ([#380](https://github.com/databricks/cli/pull/380)).
* Do not truncate local state file when pulling remote changes ([#382](https://github.com/databricks/cli/pull/382)).

## Release v0.0.32 (2023-05-15)

* Add support for variables in bundle config. Introduces 4 ways of setting variable values, which in decreasing order of priority are: ([#383](https://github.com/databricks/cli/pull/383))([#359](https://github.com/databricks/cli/pull/359)).
  1. Command line flag. For example: `--var="foo=bar"`
  2. Environment variable. eg: BUNDLE_VAR_foo=bar
  3. Default value as defined in the applicable environments block
  4. Default value defined in variable definition
* Make the git details bundle config block optional ([#372](https://github.com/databricks/cli/pull/372)).
* Fix api post integration tests ([#371](https://github.com/databricks/cli/pull/371)).
* Fix table of content by removing not required top-level item ([#366](https://github.com/databricks/cli/pull/366)).
* Fix printing the tasks in job output in DAG execution order ([#377](https://github.com/databricks/cli/pull/377)).
* Improved error message when 'bricks bundle run' is executed before 'bricks bundle deploy' ([#378](https://github.com/databricks/cli/pull/378)).

## Release v0.0.31 (2023-04-26)

* Add OpenAPI command coverage (both workspace and account level APIs).

### Bundles

* Automatically populate a bundle's Git repository details in its configuration tree.

## Release v0.0.30 (2023-04-21)

* Initial preview release of the Databricks CLI.
