# The bundle config spec

`initialize.dspec` says what the CLI does to a bundle's configuration between reading the files and the
end of the initialize phase: how the files are loaded and merged, how a target is selected and merged
in, and which defaults, rewrites and checks follow. It is written as rules on fields, in a small
expression language, so that a program can run it.

Nothing here is part of the shipped CLI. The packages are used by tests and tools only.

| path | what |
|---|---|
| `initialize.dspec` | the spec |
| `LANG.md` | the language of the rules |
| `check.py`, `dspec/` | the parser of the rule language (Python, and the same in Go) |
| `lint.py`, `lint_allow.txt` | the linter of the spec: every rule is executable, every name is defined and used, a header type says more than the Go type, a field has one value verb, a managed field is tagged, no rules make a cycle; the allowlist names the exceptions with their reasons |
| `render.py` | renders the spec as one HTML page, with the Go type of each field |
| `tools_test.py` | tests of the linter and the renderer (part of `./task spec-lint`) |
| `interp/` | the reference interpreter: runs the spec from its text |
| `corpus/` | runs the interpreter and the typed engine on bundles and compares them with the old pipeline's recorded answers (`testdata/old_pipeline`) |
| `testdata/` | test bundles, one folder each |
| `firing.py`, `unfired.txt` | which rules no bundle exercises |
| `gen/`, `engine/`, `rt/`, `uncovered.txt` | the typed engine generated from the spec, and the rules it does not run yet |
| `engine/gen_fields.json` | written by the generator for the Python tools: the Go type of every path a header names, and the fields tagged readonly or internal |

## Reading the spec

Start with section 0 (the model) of `initialize.dspec`, then read any field in section 8. Sections 1 to 7 are the
contract of the kernel (types, laws, load, merge, references, effects, diagnostics); 9 is Python, 10 the exceptions
to the laws, 11 and 12 the definitions the rules use.

A field has one final value: `rewrite(resolve(default(input)))`. The rules of a field say what each
step is. They are listed under the field's path (the header), one rule per line:

```
jobs.*.max_concurrent_runs
  default   first_nonzero(presets.jobs_max_concurrent_runs, 1)
  rewrite   first_nonzero(value, presets.jobs_max_concurrent_runs, 0)
```

- `input`, `default`, `fill`, `expand`, `rewrite`, `drop`, `managed` give the value; `check` reports an
  error (`E`), a warning (`W`) or advice (`R`) with the message after the letter, and the text after
  `detail:` as the paragraph below it; `alias` names an old name of the field.
- A rule runs where the parent of its field exists and does not create it. A `fill` that has an entry to
  add is the exception: it makes the blocks its header names above its field (`LANG.md`, "Existence").
- `value` is the field's own value, `value.x` a field below it, `parent.x` a field next to it, `key` the
  map key above it. A path such as `presets.tags` reads the final value of that field. There is no rule
  order: a rule runs when its inputs are known.
- Lines that start with a clause id (`L2`, `N7`, `X4`) are the contract of the kernel: loading, merging
  and reference resolution, which are not written per field. `let` lines (section 11) and functions (section 12) define names
  the rules use.
- A comment above a rule names the Go code it was taken from (`file.go:line`).

`LANG.md` defines every rule form, the expression syntax and the builtins. Every rule is executable: its
expression parses with that grammar, and so does everything it calls; `./task spec-lint` fails otherwise.

## What a Δ is

The spec follows the Go pipeline, messages and diagnostic paths included. Where it deliberately does
something else, the rule or the clause carries a marker `Δn` and says what Go does. Examples: a
warning Go does not give (both `compute_id` and `cluster_id` written), an error where Go takes the first
of two matches in the order of a map (a name that two schemas of the bundle have), a bundle that fails in Go
and works here (an included file with `.YML`). A Δ needs a test bundle that shows it and an entry in `corpus/expected.go`,
so that the comparison with the old pipeline counts the difference as expected and nothing else.

A bundle that works today keeps working. Each entry of the table names the compatibility class of
its difference:

| class | what changes for a bundle |
|---|---|
| C0 | diagnostics only: a message, a path, an order |
| C1 | a bundle that failed now works |
| C2 | the resulting config changes; only where the old result was wrong or not deterministic |
| C3 | a new warning; the value is Go's |
| C4 | a new error; only where the old behavior always failed later, or the input is rarely or never used |

## Tools

```
./task spec-lint      # parse and lint the spec (part of ./task checks)
./task spec-render    # write bundle/spec/initialize.html (not committed); -- -o FILE for another place
./task generate-spec  # regenerate the typed engine; run after every spec edit
./task spec-firing    # slow: run all bundles and list the rules that none of them fires
go test ./bundle/spec/...
```

The interpreter is a library (`interp.New(spec, dir, stage, inputs)`, then `Output()`); the corpus tool
is how it is run on a bundle:

```
# old pipeline vs interpreter on the acceptance bundles, at the end of initialize
go run ./bundle/spec/corpus -stage init -side interp -out /tmp/spec-corpus

# one test bundle, every difference printed, both sides dumped as JSON
go run ./bundle/spec/corpus -stage init -side interp -bundles bundle/spec/testdata \
    -filter 105_single_node -v -dump -out /tmp/spec-corpus
```

- `-stage load|target|init` is where both sides stop: after the files are merged, after the target is
  selected, after initialize.
- `-side interp` compares the old pipeline with the interpreter, `-side typed` with the typed engine,
  `-side vs-typed` the interpreter with the typed engine. The old pipeline is deleted: its side is read
  from the records in `testdata/old_pipeline` (`-old` names another). A bundle added since has no
  record and is skipped; a bundle changed since is reported as stale (`testdata/old_pipeline/README.md`).
- `-encoder` compares the JSON that `bundle validate -o json` prints; `-strict` also reports a scalar
  the config types convert; `-error-trees` compares the tree of every pair whose old side fails (by
  default only of those that end at a stop point, spec G5).
- The report (`report.txt`, `report.json`) lists the pairs (bundle, target) that differ, grouped by the
  kind of difference, the expected differences by Δ marker, and the rules that never fired.

Each pair runs in a copy of the bundle, against a local server that serves only the current user.
For a bundle with a `python` section the record holds the files of the two runs of the Python
process, which the interpreter is given (spec section 9). The typed engine is not compared on such a bundle.
A bundle that needs more (a flag, an environment variable, a CLI version, the exit status of a script)
says so in `inputs.json` next to its root file; `corpus/inputs.go` lists the keys.

## Changing the spec

1. Find the Go code and write the rule under its field, with the file and line in a comment. A new
   rule goes after the rules of the same kind under that header: the typed engine names a rule by its
   header, kind and position.
2. Add a test bundle under `testdata/` (the next number, a short name) whose root file starts with a
   comment that says what it shows. Use one target per case. The rule must fire on it.
3. Run the bundle through the corpus tool. The old pipeline and the interpreter must agree, or the
   difference is a Δ: give the rule its marker and add the entry to `corpus/expected.go`. A diagnostic
   is compared by its severity, message, detail and path, and by whether it has a location. A pair
   whose old side fails is compared by its errors only, unless the rule that failed has a `stop:`
   point (spec G5): then the tree and every diagnostic are compared.
4. If the rule needs something the language does not have, add it to `LANG.md`, `check.py`, `dspec/`
   and `interp/` together.
5. Run `./task generate-spec`. The generator compiles the rule for the typed engine or skips it; a
   skipped rule is added to `uncovered.txt`.
6. Run `./task spec-lint` and `go test ./bundle/spec/...`.

A rule taken from a step that Go runs once on a resource (`resourcemutator.applyInitializeMutators`)
carries `python: skip`: it does not apply to a value a Python mutator wrote (spec section 9).

`.agents/rules/bundle-spec.md` is the reviewer's checklist for a change to the spec and for a change
to the engine or a step against the spec.
