# Auth Resolution Precedence Specification

This document specifies the intended behavior for resolving authentication configuration in the Databricks CLI, covering how each auth variable (host, token, auth_type, workspace_id, account_id, profile) is selected from available sources (command-line flags, environment variables, and config file).

## Desired Invariant

**Auth resolution should be: Flag > Env > File**, resolved *vertically* per variable. Each variable is resolved independently through that precedence order:
- **Flag** (command-line flag, if available)
- **Env** (environment variable)
- **File** (config file / profile)

The desired outcome is that values are never "cross-pollinated" — the source chosen for one variable should not change which source is used for another variable.

## Prototype Implementation: EnvFirstWithProfileDefaults

The `EnvFirstWithProfileDefaults` loader chain in `libs/databrickscfg/loader.go` demonstrates how to fix the skip-gate issue:

1. **ConfigAttributes**: Reads all env vars (env-wins for all attributes)
2. **EnvFirstProfileLoader**: A custom loader that:
   - Resolves which profile to use (default_profile from [__settings__], or [DEFAULT] as fallback)
   - Loads the resolved profile's attributes that are still zero
   - Never skips the config file, unlike SDK's config.ConfigFile

This implementation bypasses the SDK's skip gate (which suppresses the config file when env auth is set) by directly loading and applying profile defaults per-attribute, maintaining env-first precedence.

**Not wired in:** This loader is a prototype available for adoption. Existing behavior is unchanged. To use it, replace config.ConfigFile in the loader chain with EnvFirstProfileLoader, or adopt the full EnvFirstWithProfileDefaults chain.

## Current vs. Intended Behavior

### Contexts

This table covers resolution across different configuration contexts:

| Context | Current Behavior | Intended Behavior |
|---------|-----------------|-------------------|
| No profile set; no env | SDK default (env > file) | Env > File |
| `--profile` flag | File > Env for auth/host; env gaps fill | Env > File (vertical) with profile as default |
| `DATABRICKS_CONFIG_PROFILE` env var | Env > File | Env > File |
| `default_profile` in config | File-based profile but skipped if `DATABRICKS_HOST` set | Profile applied unless overridden by flag/env |
| Bundle with `workspace.profile` | File > Env for auth | Env > File (vertical) with profile as default |
| Bundle with `workspace.host` | Env-first chain + profile resolution | Env > File with host as config source |

### Per-Variable Resolution

#### `host`
- **Flag availability**: `--host` only on `auth` command subtree, not on data-plane commands (jobs, bundle deploy, etc.)
- **Env**: `DATABRICKS_HOST`
- **File**: `host` in profile

**Current behavior**:
- No profile: SDK env-first (Env > File) ✓
- `--profile`: File wins, gap-filled from Env
- **Issue**: Env host with no profile skips entire `.databrickscfg` (SDK skip gate)

**Intended behavior**:
- Env > File for all contexts, with profile as fallback default
- Fix: New loader chain that is always env-first but merges profile defaults

#### `token` / Credential attributes
- **Flag availability**: None for most commands
- **Env**: `DATABRICKS_TOKEN`, `DATABRICKS_USERNAME`, `DATABRICKS_PASSWORD`, etc.
- **File**: Credentials in profile (`token`, `username`, `password`, etc.)

**Current behavior**:
- No profile: Env > File ✓
- `--profile`: File wins, gap-filled from Env
- **Issue**: Gap-fill can conflict (OAuth profile + `DATABRICKS_TOKEN` → hard error)

**Intended behavior**:
- Env > File for all contexts
- Profile provides defaults when env vars not set
- Gap-fill behavior preserved to surface conflicts early

#### `auth_type` / `discovery_url` / `audience` / `cloud`
- **Flag availability**: None
- **Env**: `DATABRICKS_AUTH_TYPE`, `DATABRICKS_DISCOVERY_URL`, `DATABRICKS_TOKEN_AUDIENCE`, `DATABRICKS_CLOUD`
- **File**: Auth-steering config in profile (tagged `auth:"-"`)

**Current behavior**:
- No profile: Env > File ✓
- `--profile`: Env vars skipped entirely (not even gap-filled)
- **Issue**: Inconsistent treatment vs. `host`/`token` (some gap-fill, some not)

**Intended behavior**:
- Env > File (vertical) — env vars always available for override/steering
- If profile sets auth_type, env `DATABRICKS_AUTH_TYPE` only matters if profile didn't

#### `workspace_id` / `account_id`
- **Flag availability**: `--workspace-id`/`--account-id` on `auth`, `api` commands only
- **Env**: `DATABRICKS_WORKSPACE_ID`, `DATABRICKS_ACCOUNT_ID`
- **File**: `workspace_id` / `account_id` in profile

**Current behavior**:
- No profile: Env > File ✓
- `--profile`: Env vars skipped (not read in profile chain)
- **Issue**: Routing identifiers from env ignored when profile set

**Intended behavior**:
- Env > File for all contexts
- User can override profile routing with `DATABRICKS_WORKSPACE_ID`

#### `profile` (meta-variable controlling config source)
- **Flag availability**: `--profile` global flag
- **Env**: `DATABRICKS_CONFIG_PROFILE`
- **File**: `[__settings__].default_profile` in config

**Current behavior**:
- `--profile` > `DATABRICKS_CONFIG_PROFILE` > `default_profile` ✓
- **Issue**: `default_profile` ignored if `DATABRICKS_HOST` set (ResolveDefaultProfile check)

**Intended behavior**:
- `--profile` > `DATABRICKS_CONFIG_PROFILE` > `default_profile`
- `default_profile` applied even if `DATABRICKS_HOST` set (profile provides defaults, not forced values)

## Cross-Pollination Call-Outs (Current Issues)

1. **SDK config-file skip gate** (`config/config_file.go:72`):
   - When `cfg.Profile == ""` and (any auth configured OR Host set OR AzureResourceID set), skip entire `.databrickscfg`
   - Effect: Env host suppresses file-token (not vertical)
   - Fix: Env-first loader chain in CLI that always merges profile defaults

2. **Env host disables `default_profile`**:
   - `ResolveDefaultProfile` in `cmd/root/auth.go` skips if `DATABRICKS_HOST` set
   - Effect: User can't use `default_profile` + `DATABRICKS_HOST` together
   - Fix: Remove the `DATABRICKS_HOST` check; env-first semantics already handle it

3. **`--profile` silently ignores routing/steering env vars**:
   - `ProfileAuthLoaders` skips `workspace_id`, `account_id`, `auth_type`, `discovery_url`, `audience`, `cloud`
   - Effect: User's `DATABRICKS_WORKSPACE_ID` ignored when `--profile` set
   - Fix: Include these in the gap-fill pass so env > profile

4. **`--profile` ≠ `DATABRICKS_CONFIG_PROFILE` semantics**:
   - `--profile` triggers `ProfileAuthLoaders` (file > env)
   - `DATABRICKS_CONFIG_PROFILE` keeps env-first (env > file)
   - Same input (`profile` choice), opposite precedence
   - Fix: Treat both the same way (env-first with profile as default)

5. **Host→profile auto-select not universal**:
   - Only in bundle `ResolveProfileFromHost`, `auth describe`, `auth token/resolve`
   - Not in SDK default chain
   - Effect: `DATABRICKS_HOST`+matching profile doesn't auto-select outside those contexts
   - Fix: Consistent with env-first — profile auto-select is optional enhancement

## Test Coverage

See `loader_test.go` for table-driven tests encoding this spec. Each test case covers:
- Context (no profile / --profile / DATABRICKS_CONFIG_PROFILE / bundle)
- Input (env vars, config file, flags)
- Expected output per variable
- Cross-pollination verification (e.g., setting host doesn't suppress profile auth)
