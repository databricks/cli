---
description: How to review a change to the bundle config spec (bundle/spec/initialize.dspec) and a change to its engine or a step against the spec
paths:
  - "bundle/spec/**"
---

# Reviewing the bundle config spec

`bundle/spec/README.md` says what the spec is, what a Δ is and how the tools are run; `bundle/spec/LANG.md` defines the rule language. Read both before reviewing.

## A change to `initialize.dspec`

**RULE: Run `./task generate-spec`, `./task spec-lint` and `go test ./bundle/spec/...`; the generator must leave no diff.** A rule the generator skips is listed in `bundle/spec/uncovered.txt` in the same change.

**RULE: Run the corpus tool with `-side interp` at the three stages on both corpora, and compare with the base branch.** `go run ./bundle/spec/corpus -stage load|target|init -side interp`, then the same with `-bundles bundle/spec/testdata`, and `-stage init -side interp -encoder`. No pair may move from clean to differ, and the expected differences by Δ marker may change only for the markers the change names. Then run `./task spec-firing`: a rule that no bundle fires fails it.

**RULE: Every new or changed rule has a test bundle under `bundle/spec/testdata/` that fires it, and Go evidence: a comment with `file.go:line`, or a Δ.** A difference from the Go pipeline carries a `Δn` marker, says what Go does, and has an entry with a compatibility class (C0 to C4, README) in `bundle/spec/corpus/expected.go`. Message text, detail text and diagnostic paths are Go's: `detail:` where Go's diagnostic has a detail, `path: none` where it has no path, `location: none` where it has no location. A rule of the steps Go runs before the workspace root is written out carries its `stop:` point (spec G5).

**RULE: A rule that exists only so that another rule can run is a finding.** A `fill` with an entry to add creates the blocks above its field (`LANG.md`, "Existence"): no `default {}` on the parent. Go's first-match order over several fields is one helper that names the match, not a guard that repeats the earlier cases in every rule.

**RULE: A field has one value verb (`default`, `fill`, `rewrite`, `drop`, `managed`); a second one needs an entry in `bundle/spec/lint_allow.txt` with its reason, and a `managed` field is tagged `readonly` or `internal` in Go.** `./task spec-lint` checks both, and that a header type says more than the Go type of its field.

**RULE: A rule taken from a step of `resourcemutator.applyInitializeMutators` carries `python: skip`.** Such a rule does not apply to a value a Python mutator wrote (spec section 9).

**RULE: Do not rename, remove or reorder a rule that a step claims or a test names without changing the step in the same PR.** A rule id is header, kind and position (`jobs.*.name#default#1`): a new rule goes after the rules of its kind under its header. `grep -rn 'spec:claims\|stepRule(' bundle/spec/engine` lists the claimed ids.

**RULE: A change to the language changes `LANG.md`, `check.py`, `lint.py`, `render.py`, `bundle/spec/dspec`, `bundle/spec/interp` and `bundle/spec/gen` together.** A kernel clause (L, N, X, Y, K, E, G) is named by a rule or tested by a bundle.

## A change to the engine or a step (`bundle/spec/gen`, `engine`, `rt`)

**RULE: Compare the typed engine with the interpreter and with the old pipeline.** `go run ./bundle/spec/corpus -stage init -side vs-typed` compares the fields the engine owns with the interpreter; `-side typed` compares it with the old pipeline; run both on both corpora and compare the counts with the base branch. A pair that differs in `vs-typed` is a bug of the engine or of the spec: say which.

**RULE: A step claims the rules it implements (`//spec:claims <rule id>`) and reports with their ids.** Read the claimed rules next to the step's code: guard, value, message, path and severity must be those of the rule. A step that does more than its rules, or a rule changed to fit a step, is a finding.

**RULE: Run the bundle acceptance tests.** `go test ./acceptance -run TestAccept/bundle`; the bundle commands run on the typed engine. A golden file that changes needs the Δ that explains it; without one the engine is wrong.

**Review severity:** a rule without a test bundle or without Go evidence, a Δ without a class, a corpus pair that newly differs, and a claimed rule changed without its step are blocking findings.
