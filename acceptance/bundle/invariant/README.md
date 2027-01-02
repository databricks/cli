Invariant tests check properties that must hold for every config in `configs/`, rather than comparing
output with a recorded golden. For example, `no_drift` checks that a deploy leaves nothing to plan,
`destroy_idempotent` that a second destroy succeeds, and `interrupted_create` that a
create interrupted by a lasting backend error is finished by the next deploy with the same end
state (`interrupted_update` does the same for an update), and `crashed_create` and `crashed_update` that a deploy or an update whose process dies
between any two of its writes and WAL lines is too. When an invariant fails, the test prints the
plan or command output that shows why.

They run as `TestInvariant` in `acceptance/invariant_test.go` (and the `acceptance/invariant_*_test.go` files next to it; see DESIGN.md): the CLI runs in the test process,
against an in-memory fake server locally or a real workspace on cloud. Each subdir here is one
suite and holds its `test.toml` and its code, a Go package whose `init` registers it (see
`invariant.go`); `configs/`, `data/` and `fixtures/` are shared by all of them.

    go test ./acceptance -run TestInvariant                     # all suites
    go test ./acceptance -run TestInvariant/no_drift             # one suite
    go test ./acceptance -run TestInvariant -clipath=<databricks> # a CLI binary instead
    go test ./acceptance -run TestInvariant -faultcount 1        # each variant again with one request failed
    go test ./acceptance -run TestInvariant -invariantcoverage=<dir> # field ops the plans apply, see coverage.go

`TestInvariantRealCrash` (`acceptance/invariant_realcrash_test.go`, `realcrash.go`) checks the crashed
suites' invariant with real crashes, on their configs: it runs a CLI binary (-clipath, or built from
this checkout) against the loopback testserver with the WAL on disk, and SIGKILLs its process group
before or after the testserver handles a write of the reference deploy, or at a random time. Then it
deploys with --force-lock, up to 3 times, and classifies the case as ok, diverged (deployed, but the
plan isn't empty or the end differs), undeployable (every deploy failed) or harness, or not-killed when the deploy finished before the kill point. It is opt-in,
as it spawns a process per command:

    INVARIANT_REALCRASH=5 go test ./acceptance -timeout 0 -run TestInvariantRealCrash   # 5 cases per variant
    INVARIANT_REALCRASH=1 INVARIANT_REALCRASH_CASE=<seed> go test ./acceptance -run 'TestInvariantRealCrash/<variant>$'

Every case appends a line to `results.jsonl` in INVARIANT_REALCRASH_RECORDS, and one that is neither
ok nor not-killed also gets a directory with the CLI output, `.databricks` and the testserver workspace at the crash,
the recovery output, the plan and the end diff. A random-time seed picks a fraction of the reference
deploy's duration, so its replay kills at about the same point, not the same instruction. A random-time case
whose deploy finished first runs again at the same fraction of that run's duration, up to twice.
Every killed case records the crashed suites' cut it is nearest to (`event`: the last write the
backend applied, `<node>/wal` or `deploy/finalized` after a WAL line or Finalize, `deploy/start`, or
nothing when a write was in flight) and the rule that excludes that cut as a known bug (`known`).

`concurrent` (`interleave.go`, `interleave_sched.go`) runs two commands at once, from two checkouts
of the bundle on one workspace, and orders their requests with a deterministic scheduler: each
command's transport blocks before every request until the schedule gives its command the turn, and
the in-memory server handles a request whole, so the workspace sees exactly the scheduled order. A
schedule is A<i>.B*.A*: A takes i steps, B runs to the end, A finishes (and the mirror); depth 2
adds A<i>.B<j>.A*.B*. The pair is `PAIR` in `concurrent/test.toml`, with the deploy lock on or off
(`LOCK=off`, as in development mode) and the state in `resources.json` or in the deployment history
service (`STATE=dms`). Each schedule checks exclusion (no write without the lock or the history
version), clean errors, atomic view for plan and summary, no lost update, and that a deploy
afterwards converges with no duplicate. Known bugs (`knownBugsByKind`) skip their schedules;
INVARIANT_INTERLEAVE_STRICT=1 fails them.

    go test ./acceptance -run TestInvariant/concurrent                                # depth 1
    INVARIANT_INTERLEAVE_DEPTH=2 go test ./acceptance -run TestInvariant/concurrent -timeout 0
    go test ./acceptance -run 'TestInvariant/concurrent/DMS=/.*/PAIR=deploy-deploy/.*/A3.B\*.A\*$'   # one schedule

`concurrent_faults` (`interleave_fault.go`) runs the same pairs and fails one request of one
command: rejected (400), 500, 503 or 429 before the server handles it, 500 or a connection reset
after it is applied, a kill (the command stops there and the other one goes on), a lease that lapses
(`stall`), or a CreateDeployment that stops between the workspace node and the record (`dms-node`).
The SDK and the CLI retry as they do for real. A schedule is named after the request, its
occurrence and the kind: `A@POST-state-deploy.lock#2=500-after+B*` fails A's second lock write and
then runs B to the end. Besides the checks of `concurrent`, each schedule checks that the lock and
the history version are not left held, that the faulted command recovers from its checkout (or
with --force-lock after a kill), and with the state in the service that the history records
exactly the jobs in the workspace. Known bugs are `knownFaultBugs`. The default run covers a subset
of the variants; INVARIANT_FAULT_ALL=1 runs all of them, INVARIANT_FAULT_DEPTH=2 also lets B stop at
every step, and INVARIANT_FAULT_KINDS=kill,500-after picks the kinds.

    go test ./acceptance -run TestInvariant/concurrent_faults
    INVARIANT_FAULT_ALL=1 go test ./acceptance -run TestInvariant/concurrent_faults -timeout 0

To add a test, add a config to `configs/` and list it in `test.toml`. A config that needs setup
before its deploy or cleanup after it (a table, an env var) gets a file in `configs/` named after
it, whose `init` registers its hooks with `invariant.RegisterConfigHooks` (see `configs/feature.go`).

The no_drift test additionally exercises removing non-required fields. Tag a field with a
`# CAN_REMOVE` comment on each of its lines; after the baseline no-drift check the test strips those
lines, then asserts the resulting plan is an update and that deploying it leaves no drift. This
guards the class of bug where a field the config stops declaring is dropped from the update request
instead of being cleared. Configs without `# CAN_REMOVE` only run the baseline. If a field's removal
does not converge, tag it `# CANNOT_REMOVE` with a comment explaining the error or drift, rather than
leaving a failing `# CAN_REMOVE`. The marker is matched with its `# ` prefix, so `# CANNOT_REMOVE`
and prose that mentions the marker are neither stripped nor treated as a tag. `crashed_update` crashes
the same update at every cut; a field whose update cuts fail there gets an `EnvMatrixExclude` in
`crashed_update/test.toml`, not `# CANNOT_REMOVE`.

`field_ops` applies the field-op markers after the first deploy, one step at a time: `# CHANGE_TO: <value>`
replaces the line's value, `# ADD: <line>` inserts a line after it at its indent, and markers with one group
id (`# CHANGE_TO[g]: ...`) apply together. Each step must plan a change and deploy without drift. A marker
that fails stays in the config, disabled by a short reason in parentheses right before it:
`foo: v1 # (stale state)CHANGE_TO: v2`. A marker that fails only on cloud stays enabled and gets an
`EnvMatrixExclude` with `CONFIG_Cloud=true` in `field_ops/test.toml`. `-invariantcoverage` lists every
marker and its reason in `markers.tsv` (see `markers.go`).
