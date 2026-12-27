# Configuration rules

A rule is a Go function in this package with `//spec:` directives in its doc comment. The
directives say what the function computes or checks and where its arguments come from. There is
no rule order: `./task generate-rules` (`bundle/internal/rulesgen`) orders the calls by what each
rule reads and writes `rules_generated.go`. The generator fails on a path that is not in the
configuration, on an argument it cannot bind, and on a cycle.

```go
//spec:default workspace.root_path
func defaultRootPath(bundleName, bundleTarget string) (string, diag.Diagnostics)
```

Rules run in groups, one generated function each. A `//spec:group Workspace` line puts the rules
below it, up to the next such line, in the group `Workspace`, generated as
`rules.Workspace(ctx, b)`; `//spec:group Workspace, Git` puts them in both. The function keeps the
order of its rules where dependencies allow: an error of an earlier rule leaves the later fields as
the files wrote them, as an error of an earlier step did. A rule above any `//spec:group` line is in
a group named after its file. Initialize calls each group where the steps it replaces ran, and
`//spec:sequence` (in `root.go`) names the groups in that order: a rule that reads a field another
group writes sees its final value when that group runs before, and the value before it writes when
it runs after. Lets and effects are in no group: each group computes the ones its rules use.

The files follow the configuration: `root.go` for the top-level sections, `presets.go` for the
presets, `resources.go` for the other rules of resources.

## Kinds

| directive | called | returns |
|---|---|---|
| `//spec:default <path>` | when the field is not set | `T`, or `T, diag.Diagnostics` |
| `//spec:rewrite <path>` | when the field is set (always, with a `valuePresent` parameter) | `T`, or `T, bool` (false: not set), or `T, diag.Diagnostics` |
| `//spec:set <path>` | always: the field is the CLI's | as for a rewrite |
| `//spec:check <path>` | for the field, set or not; without a path, once, and its diagnostics stay as they are | `diag.Diagnostics` |
| `//spec:let` | once; its value is named by the function | `T`, or `T, diag.Diagnostics` |
| `//spec:effect` | only if a rule that runs needs it; see Effects | `T, error` |
| `//spec:output <Bundle field>` | once; the value goes to that field of `bundle.Bundle` (`Telemetry.X` for a nested one) | `T`, or `T, bool` (false: left as it is) |

A rule on a field runs where the field's parents exist: below a map, once for every entry, in the
order of the keys. A diagnostic of a check without a path is at the rule's field; one without
locations gets those of its first path. An error ends the run after the rule that reported it, as
an error of a mutator does.

`<path>` is a configuration path (`workspace.root_path`, `resources.jobs.*.deployment`,
`resources.jobs.*.triggers[*].pause_status`). `{a, b}`
stands for each of its alternatives: `workspace.{file_path, state_path}` gives the rule to both
fields.

## Arguments

| parameter | value |
|---|---|
| `value` | the rule's own field: after its default for a rewrite, final for a check |
| `valuePresent`, `<arg>Present` | whether that value is set |
| `key` | the key of the innermost map entry or list index the rule runs on |
| `path`, `location` | the `*structpath.PathNode` of the rule's field, and its `diag.Location` |
| `b` | the `*bundle.Bundle`, for an effect only |
| the name of a let | the let's value |
| `ctx` | the `context.Context` of the run |
| named by `//spec:arg <param> <path>` | the value at that path; `value.x` is field `x` below the rule's own; `b.X` is field `X` of the bundle |
| the name of an effect | its value, waited for; with a `func() (T, error)` parameter, a getter the rule calls if it needs it |
| any other name | the path whose Go field names it spells: `bundleName` is `bundle.name` |

A path below a map is read on the entry the rule runs on; reading another entry is not supported
yet. A path read as an argument is its final value: after its default and its rewrite. A suffix
asks for another stage:

- `<path>@defaulted`: after the default, before the rewrite.
- `<path>@raw`: as it was when the rules of the file started, before any of them wrote it. Read
  into a `string`, a field of another type gives the reference written there (`${var.x}`).

A field is "set" when it is not the zero value of its type.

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
it must not read configuration that the rules write: it takes what it reads as arguments. `//spec:effect sync` runs it on the goroutine of the rules
instead, where it first starts (the workspace client, which reads the whole workspace section).
