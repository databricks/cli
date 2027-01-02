# Configuration rules: design

This is why the rules look the way they do. README.md is the reference for the conventions.

## Goal

The initialize phase computes and checks the bundle configuration. As a list of mutators, its
order is implicit: each mutator reads and writes whatever it likes, and the list order is the only
thing that says what runs before what. Rules make every input and output explicit, so the order is
derived, and a mistake (an unknown path, an input nothing provides, a cycle) is a generator error.

Most of initialize (the target is 90% of its steps) becomes rules. The steps that stay code are
the ones the stages are made of: setting and resolving variables, the Python code, and the loop
over the resources it adds. A step whose port would grow the code is discussed first.

## Principles

1. **Plain Go, no rule language.** A rule is an ordinary function: it type checks, it has tests and
   tooling, and it reads like the rest of the code. A generator writes the code that calls the
   rules: typed field access and loops, no reflection at run time.
2. **The signature is the spec.** The name says what kind of rule it is, the comment after each
   parameter says what it reads, and the comment after the result says what it writes. There is no
   other place that says how a rule is called.
3. **No order to maintain.** A rule runs after the rules that write what it reads. Nothing is
   placed by hand: not a rule, not a group of rules, not a stage.
4. **Declarative where it can be.** What the configuration must not set, what is deprecated, and
   which fields are read before variables are resolved are table lines, not code.
5. **No ceremony the code already says.** A rule's kind comes from its name; whether a function is
   an effect or a value from its result; whether it runs at all from whether a rule needs it.
   Directives are left only for what a signature cannot say.
6. **Strict.** A function that looks like a rule and does not follow the conventions is an error,
   as are an unused parameter, a parameter without a source, an unknown or misplaced directive,
   and two rules that do the same.
7. **Small rules.** A rule decides one thing about one field. A rule that warns unconditionally and
   also warns on a condition is two rules.
8. **Independent of the SDK's representation.** Rules do not read or write `ForceSendFields`, and
   prefer the scalar fields of the configuration over the SDK structs that hold them; typed enums
   are fine. See "Rules and the SDK" below.
9. **Fast.** Minimal work and allocations: generated typed code, effects that run only when a rule
   needs them and in parallel, and (planned) one walk per container for all the rules on it.
10. **Diagnostics need no code.** A check returns a summary and a detail; the generator places the
    diagnostic at the check's field, with its locations, and names the field by its last key in
    general messages.

## How a rule is called

| kind (name prefix) | runs | the field it writes |
|---|---|---|
| `default…` | when the field is not set | named by the comment after its result |
| `rewrite…` | when the field is present | named by the comment after its result |
| `set…` | always | named by the comment after its result |
| `check…` | when the field is present | (writes nothing; its field is its first parameter's, unless that is a whole map) |

A field is present when it is set: not the zero value of its type. A parameter
`hasX bool` (next to a parameter `x`) or `// presence(<path>)` is whether a field is present; on a
check's own field it makes the check run when the field is not present too. Pointers say nothing
about when a rule runs: a `*T` field is read into a `T` parameter, and a `T` result is stored
into a `*T` field.

A rule's second result is `present bool` (false leaves the field unset), `diags diag.Diagnostics`,
or `sources [][]int` (a rebuilt list: the old element each new one came from, so that elements keep
their locations).

A check reads a whole map (`resources.clusters`) as an argument, for lookups across the entries of a
resource type: a reference to another resource, or a name several resources define. It runs once in the
stage its inputs allow, not once per entry, and it is not gated on the map being set.

A function that a rule names as a parameter is computed once for the rules that need it: an
effect if it returns an error (I/O, started only if a rule that needs it runs, in parallel with the
others), a value otherwise.

## Order and stages

A rule runs after every rule that writes a path overlapping what it reads; at most one default and
one rewrite give a field, the default first, and a set excludes both. A parameter may ask for an
earlier version of a field on purpose: `@raw` (as written, before any rule and before variables are
resolved) and `@defaulted` (after the default, before the rewrite). A cycle is an error.

The generator puts each rule in the earliest stage its kind allows after the stages of what it
reads, and fails when a rule would have to run before something it reads. A check of resolved
values goes last, in `Final`: nothing reads a check, and its error then ends the run after the work
it does not depend on, where the validation mutators ran.

| stage | runs |
|---|---|
| `RawInput` | before variables are resolved |
| `ResolvedInput` | after the variables outside resources are resolved |
| `NormalizeResources` | on resources each time some are added, after their references are resolved; not the defaults |
| `InitializeResources` | on resources once, when added: the presets, then the defaults of resources; a rewrite or set of a field with such a default runs before it |
| `Final` | after the Python code, once all resources exist; also the rules marked `//spec:final`, which set what the Python models do not declare |

A rule may change a field of the bundle through a pointer (`// updates b.X`, see README.md). Rules that
read the field run after the rules that update it, and an update is not an input: updates of the same
field are not ordered among themselves.

A command that needs part of initialize gets an entry: a generated function that runs only the
rules that compute its targets.

Within a stage, consecutive rules on the entries of the same map or list share one loop over it,
and of the rules that may run next the generator takes one that shares the loops of the rule
before it. A rule reads only the entry it runs on, so this changes no value. An error of a check
still keeps later rules from seeing an entry that failed it: in a shared loop they skip that entry,
and the stage ends once the loop does. So a loop of checks runs over the entries in any order, and
each stage sorts its diagnostics by their first path, stably, which keeps the output the same from
run to run. Only a loop with a rule that may end the stage in it (one that returns an error, a
merge, or a rule waiting for an effect) keeps the order of the keys, so that the entries before the
error are always the same.

## Rules and the SDK

The configuration types embed SDK structs, and `ForceSendFields` is how the current SDK records "set
to the zero value". The next SDK will not have it, and its structs will change. Rules should not
need to change with them:

- **Read whether a field was written, not `ForceSendFields`.** "The user wrote a zero" is a fact
  about the configuration; the generator answers it from the locations of the field, whatever the
  SDK: `// written(<path>)`, or `// written` for the rule's own field.
- **Write "set to zero" with the `present` result.** `(0, true)` means the field is set to 0. The
  generator records that the way the SDK in use needs: `ForceSendFields` today, an optional field
  later.
- **Prefer scalar fields.** A rule on `resources.jobs.*.tasks[*].new_cluster.node_type_id` keeps
  working when the struct around it changes; one that takes `*compute.ClusterSpec` does not. With
  alternatives (`{clusters.*, jobs.*.tasks[*].new_cluster}.node_type_id`) one rule covers every
  place the field is.
- **Structs where the object is the unit:** replacing, dropping or defaulting a whole
  object (a job's `run_as` is the bundle's only when the job sets none; a paused quality monitor
  drops its schedule), resetting an object to one of its fields (an instance pool keeps only the
  instance profile of `aws_attributes`), a choice among an object's fields (a library sets one
  type), one decision written to several fields (a cluster override replaces a task's compute),
  and changing the elements of a list (preset tags, permissions, served models to served
  entities). Field by field, these would change meaning or need one rule per field of the SDK
  struct.

A struct taken as a unit carries its explicit zeros with it, and no rule names `ForceSendFields`: a
rule that returns the struct it was given (changed or not) keeps them, and one that builds a new
struct starts without any, as a new object has none. Converting between SDK types (served models to
served entities) and the generic tag helper are the SDK-shaped code that remains; they are helpers,
not rules, and change with the SDK.

## Open decisions

- A stage after path translation, or path translation as rules, for the app thumbnail, `Annotate*`
  and `artifacts.Prepare`.
- A check of resources as written after Python: `@raw` on a check of resources runs in `RawInput`,
  before Python's resources exist, so the single node cluster warning cannot be a rule yet.

## Not done, on purpose

These were tried or proposed and replaced; they should not come back:

- Directives for what the signature says: `//spec:default`, `//spec:rewrite`, `//spec:set`,
  `//spec:check`, `//spec:arg`, `//spec:let`, `//spec:effect` (only `//spec:effect sync` stays).
- Binding a parameter by the path its name spells (`bundleName` for `bundle.name`): every parameter
  names its source.
- Marker parameters the body does not read (`valuePresent`); `written` as a magic name.
- Pointers deciding whether a rule runs; rewrites that always run (a set does).
- Outputs on a path, expanded into a loop per resource type.
- Hand-placed rule groups in initialize.
- Sentinel values for references in typed fields: no measured cost to remove (on hold).
