# Configuration rules

A rule is a Go function in this package. Its name says what kind of rule it is, and the comment
after each parameter says what the parameter reads. There is no rule order:
`./task generate-rules` (`bundle/internal/rulesgen`) orders the calls by what each rule reads and
writes `rules_generated.go`. The generator fails on a path that is not in the configuration, on
a parameter it cannot bind, and on a cycle.

```go
func defaultRootPath(
	bundleName string, // bundle.name
	bundleTarget string, // bundle.target
) (
	rootPath string, // workspace.root_path
	diags diag.Diagnostics,
)
```

Parameters are what a rule reads, results what it writes.

## Stages

The generator also puts every rule in a stage of initialize, one generated function each, from
the rule's kind, what it writes and what it reads. No rule names its stage, and initialize calls
the five functions around the steps that are not rules:

| stage | runs | its rules |
|---|---|---|
| `RawInput` | before the variables are resolved | the defaults outside resources; the rules that write `bundle.*` and `workspace.*`, which `${...}` references can point to; the rules that read `@raw`, and the checks and outputs that read only effects and lets |
| `ResolvedInput` | after the variables outside resources are resolved | the other rules on fields outside resources |
| `NormalizeResources` | on resources each time some are added or changed, from YAML or Python | the rules on resources that read nothing outside the resource they write, other than defaults |
| `InitializeResources` | on resources once, when they are added | the other rules on resources: those that apply settings of the bundle, such as the presets, and the defaults of resources, after the rewrites and sets of the same field, which run on each normalization |
| `Final` | after all resources are loaded, those of Python included | the checks of resolved values (nothing reads a check, so its error ends the run after everything it does not depend on), the outputs that read resources, and the rules marked `//spec:final` |

A rule runs in the earliest stage its kind allows that comes after the stages of the rules that
write what it reads. A rule that would have to run after the latest stage allowed for it (a
default that reads what a rewrite of `ResolvedInput` writes) is an error. A check that reads a field
`@defaulted` runs in the stage of the field's rewrite, before it. An effect runs in one stage
only: two stages that used it would do its I/O twice. Within a stage, rules keep the order of the
files (by name) and of the rules in them where dependencies allow, and its effects are declared
just before the first rule that needs one, so a check that fails before runs no I/O.

Table lines are checks without a function; the generator writes one per field, with a general
message that names the field by its last key (the diagnostic's path gives the rest):

- `//spec:reject <path>`: an error when the field is set; the CLI sets these fields itself.
- `//spec:deprecated <path> <what to do instead>`: a warning when a file or Python wrote the field.
- `//spec:unresolved <path>`: a warning when the field holds a `${...}` as written: it is read
  before the variables are resolved. For a field the SDK reads from an environment variable,
  the message names the variable.
- `//spec:merge <list> <key> [sorted|lowercase]`: the elements of the list with the same key are
  merged into one (the definitions of several files); `sorted` orders the list by key, `lowercase`
  compares keys in lowercase. It writes the list, so the rules on its elements run after it.
- `//spec:noref <path> <message>`: a warning with that message when the field holds a `${...}`
  as written.

`//spec:entry <Name> <target>, ...` (in `root.go`) generates `rules.<Name>(ctx, b)`, which runs only
the rules that compute its targets, and the rules that write what those read: for a command that
needs some of initialize and not the rest. A target is a configuration path, a field of
`bundle.Bundle` or a check by its function name.

The files follow the configuration: `root.go` for the top-level sections, `presets.go` for the
presets, `resources.go` for the other rules of resources.

## Kinds

| function | called | returns |
|---|---|---|
| `default…` | when the field is not set | `T`, or `T, diag.Diagnostics` |
| `rewrite…` | when the field is present | `T`, or `T, bool` (false: not set), or `T, diag.Diagnostics`; none, to edit the field in place through a pointer |
| `set…` | always, present or not (`value` is then the zero value) | as for a rewrite |
| `check…` | when the field is present | `diag.Diagnostics` |
| `//spec:output <Bundle field>` | once; the value goes to that field of `bundle.Bundle` (`Telemetry.X` for a nested one) | `T`, or `T, bool` (false: left as it is) |

A default, a rewrite or a set names the field it writes in the comment after its result, on a line
of its own. A parameter with the same path is the field's value before the rule: a rewrite or a set
may read it, a default may not (its field is unset). A second `bool` result is named `present`:
false leaves the field unset, and true with a zero sets it to the zero (the generator records that
where the SDK needs it, in `ForceSendFields`); a second `diag.Diagnostics` result is the rule's
diagnostics; a second `sources [][]int` result gives, for each element of a rebuilt list, the old
element it came from, so that the elements keep their locations. No rule reads or writes
`ForceSendFields`.

A check, and a rewrite that edits its field in place (no result, a pointer to the field), name the
field in the comment of their first parameter (after `ctx`), which is the field's value. A check
whose first parameter names no path (a let, an effect, `env.X`) runs once, and its diagnostics
stay as they are; the diagnostics of a check on a field are at that field. A whole map (`resources.jobs`,
no `*`) is not a check's field, though: as a first parameter it is an argument like the others, so the check
runs once, whatever the map holds, and it reads entries of the map by key (a lookup across resources).

A field is present when it is set: not the zero value of its type (a pointer to `false` is
present, a `false` bool is not). A rewrite and a check run on a present field only; a set always
runs. A parameter `// presence(<path>)`, or `hasX bool` next to the parameter `x`, is whether that
path is present. On its own field it is for a set, which may need to know, and for a check, which
it then also runs when the field is not present (`_ bool, // presence` when the check does not
read it); on a rewrite it is an error.

A pointer says nothing about when a rule runs. A `*T` field read into a `T` parameter is its value,
the zero value for nil, and a `T` result for a `*T` field is stored as a pointer: `(T, false)`
leaves it unset. A rewrite in place takes a pointer because it edits the field.

A function whose name gives it no kind and that a rule names as a parameter is a let or an
effect, named by the function and computed once for the rules that need it. One that returns
`T, error` is an effect (see Effects); one that returns `T` or `T, diag.Diagnostics` is a let. Its
parameters are bound like a rule's. A function named like a field (`presets`) is an error: rename
it.

`//spec:final` (on a default, rewrite or set of resources) runs the rule in `Final`, after the Python code, for a
value the Python models must not see, such as a field the CLI fills in: it is the only directive that says where a rule
runs, and it is needed only for that reason.

A rule that depends on the command takes `commandVerb string // b.CommandVerb`, the last word of
the command ("run" for both bundle run and pipelines run, "destroy" for each command that destroys a
bundle), and tests it itself. `//spec:locations exact` gives a check's
diagnostics the locations of their own path only; `//spec:locations effective` only the location of the
value in effect, not also those of the definitions it overrides.

The generator is strict. These are errors: a `//spec:` comment outside the doc comment of a function
(other than a table line or an entry); a doc comment with directives on a function that is
neither a rule nor named by one; `//spec:check`, `//spec:default`, `//spec:rewrite`, `//spec:set`
and `//spec:arg`, which the name and the comments replace; an unknown directive; two rules that
do the same; a parameter the function does not use (other than `_`); a parameter without a
comment that is neither a context name below nor a let or an effect; and two checks of the same
field in the same stage, so that what is valid for a field is read in one function. The field is
the path the rule names: a check of `resources.*.*` and one of `resources.secrets.*` are of
different fields.

A rule on a field runs where the field's parents exist: below a map, once for every entry, in any
order, unless a rule in the loop may end the stage in it (returns an error, merges or waits for an
effect): then in the order of the keys. A stage returns its diagnostics in the order of their first
path. A diagnostic without locations gets those of its first path. An error ends the
run after the rule that reported it, as an error of a mutator does.

`<path>` is a configuration path (`workspace.root_path`, `resources.jobs.*.deployment`,
`resources.jobs.*.triggers[*].pause_status`). `resources.*.*` is every resource of every type, in
the order of the types' names and then of the keys. `{a, b}` stands for each of its alternatives:
`workspace.{file_path, state_path}` gives the rule to both fields.

## Arguments

The comment after a parameter names what it reads; its first word is the source, and the rest
explains it.

| comment or name | value |
|---|---|
| `// <path>` | the value at that path; the rule's own path is its field |
| `// presence(<path>)`, `// presence` | whether that path (the rule's own field) is present |
| `hasX bool`, without a comment | whether what parameter `x` reads is present |
| `// written(<path>)`, `// written` | whether a file or Python wrote that path (the rule's own field): a written zero is written; rules write no locations, so this depends on no rule |
| `// b.X` | field `X` of the bundle |
| `// updates b.X` | a pointer to field `X` of the bundle, which the rule changes: the parameter is `*T`, and the rules that read `X` wait for it (see below) |
| `// env.NAME` | the environment variable `NAME`, a `string` |
| `ctx` | the `context.Context` of the run |
| `key` | the key of the innermost map entry or list index the rule runs on; on a path without either, the name of the field |
| `path`, `location` | the `*structpath.PathNode` of the rule's field, and its `diag.Location` |
| `reference` | the `${...}` written in place of the rule's field, if any: a field that is not a string keeps it apart |
| `b` | the `*bundle.Bundle`, for an effect only |
| the name of a let | the let's value |
| the name of an effect | its value, waited for; with a `func() (T, error)` parameter, a getter the rule calls if it needs it |

A path below a map is read on the entry the rule runs on; reading another entry is not supported
yet. A path read as an argument is its final value: after its default and its rewrite. A suffix
asks for another stage:

- `<path>@defaulted`: after the default, before the rewrite.
- `<path>@raw`: as the user wrote it, before any rule wrote it and before the variables are
  resolved; the rule runs in `RawInput`. Read into a `string`, a field of another type gives the
  reference written there (`${var.x}`). Below a map or a list, `@raw` is only for a field no rule
  writes, which is read where the rule runs.

An `updates b.X` parameter is not an input: rules that update the same field are not ordered among
themselves, since each changes the entries it runs on, while a rule that reads `X` (`// b.X`) runs
after all of them. Only a rule updates a field: a let and an effect cannot.

## Effects

An effect does I/O: reading the current user, the Git repository, a file. It takes its inputs
as arguments, like a let, and other effects as arguments too. Nothing runs when the function
starts. An effect starts when a rule that needs it is about to run (inside the rule's guard, so a
default whose field is set reads nothing), and a rule starts all its effects before it waits for
the first, so that they run at the same time. Where the generator can tell that such a rule will
run (a check, a set, a default whose field nothing before it writes), the effect starts as soon
as its arguments are final, to overlap with the rules in between. An effect's error ends the run
at the rule that waited for it. The function waits for every effect it started before it returns.

An effect whose arguments are fields below a map or a list is created for each entry, inside the
guard of the rule that needs it (a file read per dashboard). An effect runs in the background, so
it must not read configuration that the rules write: it takes what it reads as arguments.
`//spec:effect sync` runs it on the goroutine of the rules instead, where it first starts (the workspace client, which reads the whole workspace section).
