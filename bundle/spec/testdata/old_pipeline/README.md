# What the old pipeline gave

The bundle commands load and initialize the configuration with the spec engine. The pipeline they
used before (`phases.Load*` and `phases.Initialize`: the loader and the mutators over the dynamic
tree) is deleted. Its answers were recorded first, so the comparisons that held the engine and the
interpreter to it keep working:

| file | what | read by |
|---|---|---|
| `acceptance.tar.gz` | the old side of every (bundle, target) pair of `acceptance/bundle`, at the stages load, target and init, for the default and the `-encoder` comparison | `go run ./bundle/spec/corpus` |
| `testdata.tar.gz` | the same for the bundles of `bundle/spec/testdata` | `go run ./bundle/spec/corpus -bundles bundle/spec/testdata` |
| `../old_pipeline.json` | the old side of the cases of `TestDifferential`, `TestStepsThreeWay` and `TestArtifactErrorsMatchGo` | `bundle/spec/engine` tests |

An archive holds one JSON file per pair, under `<stage>-<typed|encoder>/`: the configuration as the
comparison reads it, the diagnostics (severity, summary, detail, paths, locations, id), an error or a
panic of the run, and the files of the Python phases the pair ran. The folder of the copied bundle,
the host of the local workspace, the commit of the copy's repository and the repository are written
as `$ROOT`, `$HOST`, `$COMMIT` and `$REPO`, the version of the build as `$CLI_VERSION`, and in a
recorded panic message the output folder of the
run as `$OUT`. Each file has a hash of the bundle's files (`source`).

They were written by the corpus tool while the old pipeline existed, for each stage with and without
`-encoder`, with no `DATABRICKS_*` variable of a real workspace in the environment:

```
go run ./bundle/spec/corpus -stage <load|target|init> [-encoder] -side old -record <dir>/acceptance
go run ./bundle/spec/corpus -stage <load|target|init> [-encoder] -side old -bundles bundle/spec/testdata -record <dir>/testdata
tar -C <dir>/acceptance -czf acceptance.tar.gz .
```

## A stale or a missing record

A pair whose bundle has no record (a bundle added later) is skipped and counted under its reason.

A pair whose bundle changed since it was recorded is **stale**: the comparison is not made, the pair
is reported as `stale` and the run fails. The old pipeline cannot be run again, so there is no
command that re-records it. What was the old pipeline's answer for the bundle as it is now has to be
decided by hand: review the interpreter's output for the pair (`-side interp -filter <bundle> -dump`)
against the record and the Go code it was taken from, as for a change of the spec. Then either keep
the bundle as it was recorded (move the change to a new bundle, which has no record) or remove the
pair's files from the archive in the same change, saying why.
