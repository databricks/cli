Invariant tests check properties that must hold for every config in `configs/`, rather than comparing
output with a recorded golden. For example, `no_drift` checks that a deploy leaves nothing to plan,
`destroy_idempotent` that a second destroy succeeds, and `interrupted_create` that a
create interrupted by a lasting backend error is finished by the next deploy with the same end
state (`interrupted_update` and `interrupted_delete` do the same for an update and a delete), and `crashed_create` and `crashed_update` that a deploy or an update whose process dies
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
