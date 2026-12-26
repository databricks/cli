# Configuration rules

A rule is a Go function in this package with `//spec:` directives in its doc comment. The
directives say what the function computes and where its arguments come from. There is no rule
order: `./task generate-rules` (`bundle/internal/rulesgen`) orders the calls by what each rule
reads and writes `rules_generated.go`. The generator fails on a path that is not in the
configuration, on an argument it cannot bind, and on a cycle.

```go
//spec:default workspace.root_path
func defaultRootPath(bundleName, bundleTarget string) (string, diag.Diagnostics)
```

## Kinds

| directive | called | returns |
|---|---|---|
| `//spec:default <path>` | when the field is not set | `T`, or `T, diag.Diagnostics` |
| `//spec:rewrite <path>` | when the field is set (always, with a `valuePresent` parameter) | `T`, or `T, bool` (false: not set), or `T, diag.Diagnostics` |
| `//spec:let` | once; its value is named by the function | `T`, or `T, diag.Diagnostics` |
| `//spec:output <Bundle field>` | once; the value goes to that field of `bundle.Bundle` | `T` |

A rule that reports an error ends the run, as an error of a mutator does.

`<path>` is a configuration path (`workspace.root_path`). `{a, b}` stands for each of its
alternatives: `workspace.{file_path, state_path}` gives the rule to both fields.

## Arguments

| parameter | value |
|---|---|
| `value` | the rule's own field, after its default |
| `valuePresent`, `<arg>Present` | whether that value is set |
| the name of a let | the let's value |
| `ctx` | the `context.Context` of the run |
| named by `//spec:arg <param> <path>` | the value at that path |
| any other name | the path whose Go field names it spells: `bundleName` is `bundle.name` |

A path read as an argument is its final value: after its default and its rewrite. A suffix asks
for another stage:

- `<path>@defaulted`: after the default, before the rewrite.
- `<path>@raw`: as it was when the rules started, before any rule wrote it.

A field is "set" when it is not the zero value of its type.
