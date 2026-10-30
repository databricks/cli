# Auth resolution: per-variable precedence

## Goal

Auth configuration should resolve as **Flag > Env > File**, independently for each variable (host, token and other credentials, auth_type, workspace_id, account_id, profile). The source chosen for one variable must not change which source is used for another ("cross-pollination").

Sub-cases to cover: an explicit profile vs. the default profile, automatic profile selection when the host is set, and combinations such as a token in the environment plus `--host`.

`libs/databrickscfg/AUTH_PRECEDENCE.md` on this branch has the per-variable and per-context tables of current vs. intended winners. This file records the audit behind it, the branch status, and the open decisions.

## Audit findings

Audited against SDK v0.154.0. The skip gate (finding 1) is unchanged in v0.188.0, the version on this branch; the CLI references below were re-checked on this branch.

### There is no flag tier for most variables

The only global auth flag is `--profile` (`cmd/root/auth.go`). `--host`, `--account-id` and `--workspace-id` are persistent flags only on the `auth` command subtree (`cmd/auth/auth.go`). `databricks api` has only `--workspace-id` and `--account`. Ordinary commands (`jobs list`, `bundle deploy`) have no `--host`, `--token` or `--auth-type` flag, so "Flag > Env" can't apply to host, token or auth_type there.

### The four loader chains

- **A. No profile:** the SDK default chain `[ConfigAttributes, ConfigFile]`. It is env-first per attribute and never overwrites an attribute that is already set (SDK `config/config_attributes.go`).
- **B. `--profile` flag:** `ProfileAuthLoaders = [ResolveNonAuthFromEnv, ConfigFile, resolveAuthGapFromEnv]` (`libs/databrickscfg/loader.go`). The file wins over env for auth attributes and host; env only fills what the profile leaves empty. The routing and steering variables in `envAlwaysSkipAttrs` (workspace_id, account_id, auth_type, discovery_url, audience, cloud) are never read from env.
- **C. `DATABRICKS_CONFIG_PROFILE` without the flag:** the SDK default chain (env-first).
- **D. Bundles** (`bundle/config/workspace.go`):
  - `workspace.profile` set: `ProfileAuthLoaders` ("An explicit profile wins over auth env vars", #5096).
  - Only `workspace.host` set: `[ConfigAttributes, ResolveProfileFromHost]`.
  - Neither set: the SDK default chain.

### Cross-pollination

1. **The SDK's config-file skip gate is the root cause.** SDK `config/config_file.go:72` (rationale in SDK issue #304):

   ```go
   if cfg.Profile == "" && (isAnyAuthConfigured || cfg.Host != "" || cfg.AzureResourceID != "") { return nil }
   ```

   An env host or credential with no pinned profile skips the whole `.databrickscfg`, so an env host suppresses a token from the file.
2. **An env host disables `default_profile`.** `ResolveDefaultProfile` (`cmd/root/auth.go`) pins `[__settings__].default_profile` only when `DATABRICKS_HOST` is unset. Otherwise the merge fails with "more than one authorization method configured" (#5616).
3. **`--profile` gap-fill can mix auth families.** An OAuth profile plus `DATABRICKS_TOKEN` gets the token filled in by `resolveAuthGapFromEnv`, then fails with "more than one authorization method configured: oauth and pat" unless `auth_type` is set. This surfaces the conflict instead of dropping it silently, which is intentional, but it isn't per-variable.
4. **`--profile` ignores routing and steering env vars** (`envAlwaysSkipAttrs`). `DATABRICKS_WORKSPACE_ID` is dropped when `--profile` is set, while `DATABRICKS_TOKEN` and `DATABRICKS_HOST` are gap-filled, so variables are treated inconsistently.
5. **The `--profile` flag and `DATABRICKS_CONFIG_PROFILE` behave differently** in three places:
   - Loader chain: profile-wins vs. env-first. `applyProfileAuthPrecedence` checks only the flag.
   - Prompting: `allowPrompt := !hasProfileFlag && ...`.
   - Skipping bundle loading.

   `default_profile` behaves like the env var.
6. **Bundles change what `DATABRICKS_CONFIG_PROFILE` means.** In bundle commands, both the flag and the env var end up in `Workspace.Profile` (`cmd/root/bundle.go`) and therefore in `ProfileAuthLoaders`. That contradicts the env-first contract documented in `loader.go`. The same env var gets the opposite precedence depending on whether a `databricks.yml` is present.
7. **Automatic host-to-profile selection exists in only three places:** bundles (`ResolveProfileFromHost`), `auth describe`, and `auth token` / `auth resolve`. It isn't in the SDK default chain, so a plain command with `DATABRICKS_HOST` and a matching profile doesn't select the profile; the skip gate drops the file.
8. **`auth token` has its own order** (`resolveNoArgsToken` in `cmd/auth/token.go`): `DATABRICKS_HOST` > `DATABRICKS_CONFIG_PROFILE` > `default_profile` > interactive prompt.

### Other SDK facts

- Credential strategy order when `auth_type` is unset: PAT, basic, M2M, U2M (databricks-cli), metadata service, OIDC (GitHub, Azure DevOps, env, file), Azure (GitHub OIDC, MSI, client secret, CLI), Google (`config/auth_default.go`). With `auth_type` set, only the matching strategy is tried.
- Config attributes and their env and auth tags are in `config/config.go`. `workspace_id` maps to `DATABRICKS_WORKSPACE_ID` and has no auth tag. `auth_type`, `discovery_url`, `audience` and `cloud` are tagged `auth:"-"` (internal).
- `NormalizeDatabricksConfigFromEnv` (`libs/auth/host_env.go`) moves `?o=` and `?a=` from `DATABRICKS_HOST` into workspace_id and account_id when there's no `--profile`. It's a stopgap for SDK #1699.

## Status on this branch

8c7b0a415 (draft, not wired in, no behavior change):

- `EnvFirstProfileLoader` and the chain `EnvFirstWithProfileDefaults = [config.ConfigAttributes, EnvFirstProfileLoader]` in `libs/databrickscfg/loader.go`. The loader reads the config file itself instead of going through the SDK's `ConfigFile`, so the skip gate doesn't apply. It resolves `default_profile`, falling back to `[DEFAULT]`, and fills only the attributes that are still unset.
- Four tests in `libs/databrickscfg/loader_test.go`, including one where the SDK default chain leaves the token empty and the new chain loads it from the profile.
- `libs/databrickscfg/AUTH_PRECEDENCE.md`.

Tests: `libs/databrickscfg` passes. `cmd/root` (1 test) and `cmd/auth` (10 tests) have failures that also occur on an unmodified worktree at the same base, so they come from the local environment.

Open:

- 8c7b0a415 rewrote the existing comment on `ResolveDefaultProfile` in `cmd/root/auth.go`. It replaced the documented reason (#5616) with a guessed one and described a fix that isn't wired in. Revert that hunk.
- `AUTH_PRECEDENCE.md` says `loader_test.go` has table-driven tests encoding the spec. There are four targeted tests; either write the table or correct the text.
- No `.nextchanges` fragment yet. Add one when the chain is wired in, since that changes user-visible behavior.

## Decisions needed

1. Where to wire in `EnvFirstWithProfileDefaults`: the default chain only (fixes findings 1 and 2), or also in place of `ProfileAuthLoaders` for `--profile` and bundles. The latter would undo #5096, where an explicit profile was made to win over auth env vars on purpose. `AUTH_PRECEDENCE.md`'s "intended" column assumes the latter.
2. Whether to drop the `DATABRICKS_HOST` check in `ResolveDefaultProfile` once the file is always merged per attribute (finding 2).
3. Whether `--profile` should read the routing env vars in `envAlwaysSkipAttrs` (finding 4), and whether the flag and `DATABRICKS_CONFIG_PROFILE` should behave the same (findings 5 and 6).

## Tests to extend

- `libs/databrickscfg/loader_test.go` (loader chain behavior).
- `bundle/config/workspace_test.go`: `TestWorkspaceClientHostAndProfileOverridesAuthEnv`, `TestWorkspaceClientProfileFillsAuthFromEnv`.
- SDK `config/auth_permutations_test.go`, for reference.
- Acceptance tests under `acceptance/auth/` and the auth/profile tests under `acceptance/bundle/`.
