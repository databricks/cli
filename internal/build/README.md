# CLI Compatibility Manifest

`cli-compat.json` maps Databricks CLI versions to compatible AppKit and Agent Skills versions. The CLI uses this manifest to determine which template version to use for `apps init` and which skills version to use for `aitools install`.

Raw skills track the latest published skills release for the newest CLI range. Plugin installs use the agent's marketplace commands without a version pin; the manifest's skills settings only control raw-file delivery.

## Manifest format

```json
{
  "1.30.0": { "appkit": "0.84.0", "skills": "0.2.47", "use_latest": true, "auto_install": true },
  "1.23.0": { "appkit": "0.84.0", "skills": "0.2.47", "use_latest": true },
  "1.20.0": { "appkit": "0.84.0", "skills": "0.2.30" },
  "1.0.0": { "appkit": "0.76.1", "skills": "0.2.10" },
  "0.299.2": { "appkit": "0.24.0", "skills": "0.1.5" }
}
```

Each key is a CLI version in semver format. Each entry defines a **range floor**: it applies to that CLI version and all versions above it, up to (but not including) the next entry. The manifest should be **sparse** — not every CLI version needs its own entry. Only add a new entry when a compatibility boundary changes.

`skills` is always a concrete release. Without `use_latest` it is an exact pin for its CLI range. With `"use_latest": true` the range installs the skills repository's latest published release, and `skills` is the release to fall back to. CLIs that predate the field ignore it and install the pin, so the published manifest stays valid for every released CLI. Do not write `"skills": "latest"`: CLIs before `1.6.0` reject the whole manifest when any entry uses that sentinel, and CLIs from `1.6.0` to `1.28.0` would look the latest release up through the rate-limited GitHub API. The CLI still reads the sentinel from manifests cached before `use_latest` existed.

A range with `use_latest` receives each skills release as soon as it is published, without a separate eval gate in the CLI. That is a deliberate choice: the skills repository owns the quality of its releases. A skill that needs a newer CLI should set `min_cli_version`, which the CLI enforces. Pinning a range without `use_latest` remains the way to hold CLIs back on a known release.

### Rolling back a bad skills release

A pin older than the installed release does not downgrade it: the CLI keeps the installed release, and `install`, `update`, `version` and `list` agree on that. To roll back machines that already installed a bad release, pin the range to the last good release and set `"allow_downgrade": true` on the entry:

```json
"1.23.0": { "appkit": "0.84.0", "skills": "0.2.56", "allow_downgrade": true }
```

`aitools version` then reports the pin as the update, and `aitools update` and `aitools install` install it. Automatic installation still never downgrades, so machines that only run auto-install keep their release until the user runs `aitools update`. CLIs up to `1.28.0` ignore the field, and they drop it when they rewrite their cache, which then falls back to keeping the installed release. The rollback drops `use_latest` from the newest range, and the manifest test accepts that while the entry sets `allow_downgrade`. Remove the field and restore `use_latest` once the fix has rolled out, so a later pin bump does not downgrade anyone by accident.

### How the latest release is resolved

A CLI whose range tracks latest reads `metaplugin/version.meta.json` from the skills repository's `main` branch on raw.githubusercontent.com, the host that serves the skill files. The skills release workflow records the version it releases there, before it pushes the tag, so the file can name a release whose tag does not exist yet. The CLI uses that release only once the host serves its `manifest.json`; until then the lookup counts as failed. The GitHub REST API is not used: its unauthenticated requests are limited per IP, and shared CI runners exhaust the limit (this failed `aitools list` with HTTP 403 in October 2026).

When that lookup fails, the command does not fail. It uses the newest of four releases: the range's `skills` pin, the embedded manifest's pin, the release that was the latest when the CLI was built, and the installed release. The fallback therefore never downgrades an installation. Commands say so: `aitools install`, `update` and `list` warn and continue, `aitools version` shows no update line, `update --check` reports that nothing could be checked, a plugin installed by `install` is recorded with an unknown version, and `update` keeps the version a plugin record holds. The only exception is an installation the CLI cannot compare with a release (a legacy install without state, or one from a branch), which keeps failing on the lookup rather than overwrite it.

The release known at build time can be injected with `-ldflags -X` into `internal/build/clicompat.go`. A build that injects nothing, and every development build, knows no such release; the fallback is then the manifest pin.

CLIs up to `1.30.0` share the local cache `compat-manifest.json`. CLIs up to `1.28.0` re-encode the manifest when they refresh it and drop the fields they do not know, `use_latest` included, so a CLI from `1.29.0` or `1.30.0` that reads such a cache sees a pin until it refreshes the cache itself, at most an hour later. It does not install a pin older than the installed release unless the entry sets `allow_downgrade` (see above), and a rewritten cache never carries that field. Later CLIs cache the manifest as fetched in `compat-manifest.v2.json`, which older CLIs never read or write, so the field survives and the problem goes away for them.

An entry can also set `"auto_install": true` to turn on automatic installation and updates of Databricks AI tools (checked at most once a day, or on the first run of a new CLI version in its range; `aitools auto-install`). It is off when absent. A change reaches a machine on its next daily check (or on a CLI upgrade) after the change; machines that resolve to a cached or embedded manifest keep the value they have.

An entry can also set `"skills_hints": true` to turn on the hints that point agents at the skills commands. Hints are off when the entry is absent or skills are disabled. Set `DATABRICKS_CLI_DISABLE_AGENT_FEATURES=true` to turn off skills and other agent features. `DATABRICKS_SKILLS_HINTS`, when set, overrides the entry in both directions. Unlike `auto_install`, this field is never fetched, because hints are resolved while help is printed. It is read only from the local cache while that cache is younger than one hour. Without a fresh cache, hints are off: the embedded manifest is not used, so a machine with no cache, a stale cache, `DATABRICKS_CACHE_ENABLED=false` or `DATABRICKS_FORCE_EMBEDDED_COMPAT=true` keeps hints off, and it turns on only after a command that fetches the manifest has written a fresh cache. A machine whose cache goes stale turns hints off again until then. Since the embedded value is never read, a remote `false` turns hints off on every CLI that refreshes its cache, released ones included. A CLI from before this field re-encodes the cache when it refreshes it and drops the field, so on this CLI hints read as off until it refreshes the cache itself. When enabled, help shows detected agents a MUST line naming up to three skills selected from the command and project files. Set `DATABRICKS_SKILLS_HINTS_CONTEXTUAL=false` to turn off contextual agent help; it has no effect while hints are off.

This skills fallback only applies to raw-file delivery. Version checks omit update availability when latest is unknown, and plugin operations don't substitute the fallback version.

Raw-skills updates and reinstalls reject automatic downgrades, including with `--force`: the fallback must be at least as new as the installed release. Existing installs without a comparable release require a successful latest-release fetch. Explicit `DATABRICKS_SKILLS_REF` overrides, and compatibility pins that set `allow_downgrade`, can still select an older release, except in automatic installation: it keeps an installed release newer than the pinned one, which `databricks aitools update` still installs.

For example, with the manifest above:
- CLI `0.299.5` → uses `0.299.2` entry (appkit `0.24.0`)
- CLI `1.19.0` → uses `1.0.0` entry (appkit `0.76.1`)
- CLI `1.21.0` → uses `1.20.0` entry (appkit `0.84.0`, skills `0.2.30`)
- CLI `1.23.0` to `1.28.0` → uses `1.23.0` entry; these CLIs predate `use_latest` and install skills `0.2.47`
- CLI `1.29.0` → uses `1.23.0` entry (appkit `0.84.0`, latest skills, falling back to the newest of `0.2.47` and the release known at build time; automatic installation of Databricks AI tools stays off)
- CLI `1.30.0` and newer → uses `1.30.0` entry (the `1.23.0` values, with automatic installation of Databricks AI tools on)
- CLI `0.0.0-dev+abc` → uses `1.30.0` entry (dev builds use the highest versioned entry)

## How the CLI resolves versions

1. **Dev builds** (`0.0.0-dev*`) → use the highest versioned entry.
2. **Exact match** on CLI version → use that entry.
3. **No exact match**, between two entries → use the nearest lower version's entry.
4. **Newer than all entries** → use the highest versioned entry.
5. **Older than all entries** → use the lowest (oldest) entry.

## Manifest sources (fallback chain)

At runtime, the CLI resolves the manifest from four sources:

1. **Local cache** (`~/.cache/databricks/compat-manifest.v2.json`) — used if fresh (< 1 hour old).
2. **Remote fetch** from GitHub — used when cache is stale or missing. On success, the local cache is updated.
3. **Stale local cache** — if remote fetch fails but a previously cached file exists (even if expired), it is used as-is.
4. **Embedded manifest** — compiled into the binary via `go:embed`. Used as last resort when both remote and local cache fail.

Set `DATABRICKS_FORCE_EMBEDDED_COMPAT=true` to skip all tiers and use only the embedded manifest. This is useful for local development when testing with a locally compiled binary that has a modified `cli-compat.json`.

## When to update

The goal is to **keep the manifest sparse** — only add entries at compatibility boundaries. Routine skills releases do not require a manifest update: keep `"use_latest": true` on the newest range. Its `skills` pin is the fallback, and also what CLIs from before `use_latest` install, so bump it now and then to a tested release.

When updating AppKit or the skills pin:

1. **Run evals** on the new AppKit version. If there is no regression, proceed.
2. **Open a PR** to update `cli-compat.json`. The change depends on the type of release:
   - **No breaking changes**: update the highest entry's `appkit` or `skills` in-place, keeping `"use_latest": true`. Do NOT add a new versioned key.
   - **Breaking changes** (the new AppKit templates require specific `apps init` features, or the new skills version requires CLI commands that older CLIs lack): add a new entry keyed to the **minimum CLI version** that supports the new features. Set `"use_latest": true` and a tested `skills` pin on the new entry. If skills compatibility changed, drop `use_latest` from the affected older ranges and pin them to the last compatible release, with `"allow_downgrade": true` while machines in those ranges still need to move back. Preserve unrelated AppKit and skills compatibility boundaries. If the previous highest entry sets `"auto_install": true`, copy it to the new entry: a new entry without it turns auto-install off for every newer CLI. Do the same for `"skills_hints": true`, which turns skill hints on for its range.

This process is manual for now but can be automated as part of the release workflow in the future. Use the `/bump-cli-compat` Claude Code skill to automate the update and PR creation.

## Validation

The manifest is validated by Go tests in `libs/clicompat/`:

```bash
go test ./libs/clicompat/... -run TestEmbeddedManifest -v
```

This checks: valid JSON, at least one entry, valid semver keys and AppKit versions, a concrete skills version on every entry (never the `"latest"` sentinel), and that the newest entry sets `use_latest`, or `allow_downgrade` while a bad skills release is rolled back.

## Verifying a manifest change against released CLIs

Every CLI that fetches the manifest parses the whole file, so a value form that one released parser rejects freezes that CLI on its cache or embedded copy. Before publishing a change that adds a field or a new value form, build the oldest release that has `libs/clicompat` and the newest release that predates the change, plant the new manifest as a fresh cache, and run a command that resolves it with the skills host pointed at a closed port, so the only question is whether the parser accepts the file:

```bash
git worktree add --detach /tmp/cli-v1.0.0 v1.0.0 && (cd /tmp/cli-v1.0.0 && go build -o /tmp/databricks-v1.0.0 .)
export DATABRICKS_CACHE_DIR=$(mktemp -d) HOME=$(mktemp -d)
mkdir -p "$HOME/.cursor"
cp internal/build/cli-compat.json "$DATABRICKS_CACHE_DIR/compat-manifest.json"
DATABRICKS_SKILLS_BASE_URL=http://127.0.0.1:1 /tmp/databricks-v1.0.0 aitools install --scope=global --agents=cursor --debug 2>&1 | grep -E 'manifest|skills version'
```

Released CLIs up to `1.30.0` read the cache as `compat-manifest.json`; to run the same check on a later build, plant `compat-manifest.v2.json` instead. `Using cached manifest` followed by the expected `Using skills version` means the old parser accepted the file. `Fetching compatibility manifest` followed by `Using embedded manifest` means it rejected it. A manifest with `"skills": "latest"` shows the rejection on v1.0.0 and is a good control.

## Pruning policy

Entries MUST NOT be removed from the manifest. Older CLI binaries use the lowest entry as their floor when the CLI version is older than all entries. Pruning it causes them to silently resolve to a newer entry that may require CLI features they lack. If the manifest grows too large, consider archiving very old entries to a separate file while keeping the oldest entry as a sentinel.

## Bundled skills snapshot

The embedded fallback for skills lives in `libs/skills/snapshot`. Only its empty `manifest.json` is committed. The release build fills it, so release binaries carry the skills release that is current when they are built. No skill files are committed.

`internal/build/skillssnapshot` does the fill. The `before` hook in `.goreleaser.yaml` runs it before the binaries compile, so every release build from GoReleaser fills the snapshot. Development builds (`./task build`, `./task snapshot`) do not, and leave the working tree unchanged. GoReleaser snapshot builds, which main CI runs, pass `-skip` and keep the placeholder, so they need no token and never fail for a rate limit. The release build workflow builds older tags with the current `.goreleaser.yaml`; the hook runs only when the checked-out tree has `internal/build/skillssnapshot`, so rebuilding an older tag skips it and ships the empty snapshot as that release did.

- It bundles the skills release named by `-ref` (for example `go run ./internal/build/skillssnapshot -ref v0.2.54`). Without `-ref` it uses `v$DATABRICKS_SKILLS_FALLBACK_VERSION`, the release that the release workflow resolves once and also links into the binary as its skills fallback, so the snapshot and the fallback match. When that variable is empty (a rebuild of a tag, where the workflow step does not run, or a step that failed open) it looks up the latest release itself. It then downloads its `manifest.json`, applies the manifest path checks of `skills.CheckManifest`, and downloads the catalog rules and every skill file into a staging folder beside the snapshot.
- The snapshot is embedded with `all:`, so files whose names start with `.` or `_` are bundled like any other.
- A file that cannot be downloaded, a manifest that names a path outside the release, a release that lists no skills, or a file that `go:embed` would drop fails the command. The snapshot is replaced only after every file is in place and the staged manifest and rules read back through the bundled source, so a failed run leaves the snapshot as it was.
- To check locally, run the command from the repository root, then build. Restore the committed placeholder afterwards with `git checkout -- libs/skills/snapshot` and `git clean -fd libs/skills/snapshot`.
- That lookup, which only runs without `-ref` and without the variable, sends `GITHUB_TOKEN` as a bearer token when it is set, which the release workflow does. Without a token it shares the GitHub API rate limit of the runner's IP address, so pass `-ref` for local runs.

## Trust model

The live manifest is fetched over HTTPS from GitHub (`raw.githubusercontent.com`). The trust boundary is: TLS certificate validation + GitHub's access controls + write access to the `main` branch of `databricks/cli`. For a range that sets `use_latest`, it also includes write access to the `main` branch of `databricks/databricks-agent-skills`: its `metaplugin/version.meta.json` selects the release such CLIs install, among the published tags. A compromised manifest can steer clients to existing published tags (AppKit or skills), and through `auto_install` make them install those published skills and plugins without a command from the user; it cannot inject arbitrary code. The CLI binary always ships an embedded fallback manifest that limits exposure to cache-TTL windows (1 hour). The local cache (`~/.cache/databricks/compat-manifest.v2.json`) is trust-on-disk: an attacker with user-level write access to the cache directory could swap in a malicious manifest pointing to different tags. Release binaries also embed the latest external skills release as a fallback snapshot, fetched over HTTPS at build time; dev builds and main CI keep an empty placeholder.

## Bundled skills snapshot

A release build fills `libs/skills/snapshot` from the latest skills release through the `before` hook in `.goreleaser.yaml`. The fill rewrites a tracked file and adds untracked ones, so a filled release binary records `vcs.modified=true` in its build info (`go version -m`). The CLI does not read this field, but SBOM and provenance tools can show it.
