# Working on `libs/ssh`

This file provides guidance to AI assistants working on the SSH tunnel. See the
repository root `AGENTS.md` for project-wide rules.

## Testing an `ssh connect` change against real compute

The binary uploaded to the cluster **is** the server: `ssh connect` uploads the
local `databricks` CLI and runs it in server mode on the compute. So a fix only
takes effect if the binary you upload actually contains it. Several ways to
silently test stale code — verify each before trusting a result:

**RULE: Confirm the binary you run is built from your current checkout.** When a
fix lives on a branch (or a git worktree), building or running `./cli` from a
different directory compiles unrelated code. The connection still succeeds and
looks correct, but the server runs the wrong binary. Before connecting:

```sh
go build -o ./cli . && ./cli version
git rev-parse --short=12 HEAD   # the <next release>-dev+<sha> suffix must match this
```

If the version suffix doesn't match `HEAD`, you are running old code — stop and
rebuild from the right directory.

**RULE: For `--releases-dir`, build with `./task snapshot-release`, not `./task build`.**
`./task build` produces only `./cli`; it does not populate `./dist`. The tunnel's
`--releases-dir` loader expects `dist/databricks_cli_linux_{amd64,arm64}.zip`
(see `getLocalRelease` in `internal/client/releases.go`). With a stale `./dist`,
the upload finds nothing new and the cluster reuses an older binary; with an
empty one, the launch fails.
Confirm the archive carries your change before uploading, e.g.:

```sh
unzip -p ./dist/databricks_cli_linux_amd64.zip databricks | strings | grep <a-string-your-change-adds>
```

**RULE: Start a fresh server after rebuilding.** `connect` reuses a server that
is already running for the same version, which still runs the previous binary.
Connect with a fresh `--name` on serverless, or a fresh cluster on dedicated.

`uploadDevelopmentArchive` (`internal/client/releases.go`) re-uploads a dev or
snapshot build unless the workspace already has the binary and a recorded
sha256 that matches the archive. A skip logs only at Info level, so the sign is
that `Uploading binaries...` does not print. Two overlapping launches of
different builds with the same version can still leave one build's hash beside
the other's binary, so a skipped upload is not proof the workspace has your
build. If you rebuilt and `Uploading binaries...` did not print, delete
`databricks.sha256` for the compute's architecture (each has its own; if
unsure, both `amd64` and `arm64`), then launch again with a fresh `--name` or
cluster:

```sh
v=$(./cli version | sed 's/^Databricks CLI v//')   # full version, with +<sha>
./cli workspace delete "/Workspace/Users/<you>/.databricks/ssh-tunnel/$v/databricks_cli_linux_amd64/databricks.sha256"
```

## Server vs. session

The server process and the interactive login session run as the same OS user with
the same `$HOME` on serverless compute (CPU and GPU alike). When a session-level
symptom (wrong `PATH`, a file not seeded, etc.) appears only on one compute type,
check the binary version first — it is far more often a stale upload than a
genuine per-compute difference.
