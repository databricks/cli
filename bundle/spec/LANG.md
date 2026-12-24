# dspec language

`check.py` decides whether a rule is executable. It is the definition; this file explains it.

## Rule forms

```
<field path> [: <type>]
  alias     <path>                     [severity note]
  input     <expr>                      value before defaults and resolution; `value` and all paths are as written
  default   <expr>   [when <expr>]
  fill      <expr>   [when <expr>]      expr yields a map or a keyed list; missing entries are added
  rewrite   <expr>   [when <expr>]      `value` is the resolved value
  drop               when <expr>
  managed   <expr>   [when <expr>]  [E|W note] the CLI value wins; a user value is reported when the rule has a severity
  check     <expr>   [when <expr>]  [at <expr>]   E|W|R note  [detail: text]     the clauses stand before the severity
  expand    <expr>   [when <expr>]      list only: the list that replaces `value` before the rules of its elements run

let <name> = <expr>
```

- One-line form is allowed: `<field path>    default <expr>`.
- Trailing annotations: two or more spaces, then `E`, `W` or `R` and free message text;
  `deferred: skip|keep`; `phase: plan|validate`; `both: old` (alias); `path: none`; `location: none`;
  `stop: entry|user|root|last`; `python: skip`; `Δn`; `(§10 En)`. They are not part of the expression.
- `path: none` on a `check`, a `managed` rule or an `alias` with a message: the diagnostic is reported without a
  path, as Go reports it. Its location is still that of the field (Go: a diagnostic built with `Locations` and no
  `Paths`). Without the annotation a diagnostic has the path of its field, or the paths of its `at` clause.
- `location: none` on the same rules: the diagnostic names no place in a file, as Go reports it. A diagnostic of a
  Go mutator made with `diag.Errorf`, `diag.Warningf` or `diag.FromErr` has neither a path nor a location, so
  its rule carries both annotations. Without the annotation the location is that of the field, or of the value
  at the first path of the `at` clause; a value no file wrote has none.
- `stop: entry`, `stop: user` or `stop: root` on a `check` or a `managed` rule with a message: the rule is of the
  first steps of Go's Initialize, which run before the others in this order. An error of such a rule ends
  Initialize at that point: the output tree is the tree of the target selection (with the current user, the git
  details and the sync section from `user` on, and the default workspace root at `root`), and no rule past the
  point reports (spec §7, G5). A warning so marked is of those steps: it is still reported after the error.
  `stop: last` on a `managed` rule or an `rewrite` is the other end: the rule is of the steps after Go's last check,
  so after any error it has not run (the field is as the files wrote it, and the rule reports nothing).
- `detail: <text>` after the message of a `check`, a `managed` rule or an `alias`: the detail of the diagnostic,
  the paragraph Go prints below the summary and the location (`diag.Diagnostic.Detail`). The message ends where
  the clause starts (two or more spaces, then `detail:`). The text has the form of a message: `{expr}` holes,
  `\n`. A rule without the clause gives a diagnostic without a detail.
- `python: skip` on a `default`, `fill`, `rewrite` or `drop`: the rule is of the steps a resource gets once, when it
  enters the tree, before the Python mutators see it (Go `resourcemutator.applyInitializeMutators`). It does not
  apply to a value a Python mutator wrote, nor below one (spec §9, Y2): the name a mutator returns gets no second
  prefix, a field it removed no default. For a bundle without Python the annotation changes nothing.
- `phase: plan` or `phase: validate` marks a rule of a later phase of the CLI. The rule
  is stated with its field, and no engine of this spec runs it: the generator does not compile it, no
  step claims it, it is not in `uncovered.txt`, and the generator counts it apart. `deferred: skip` is
  about a value (one that holds a reference to a resource is not known yet), not about a phase.
- A message may hold `{expr}` holes. Each hole is an expression in the rule's own context (the field,
  `value`, the key and the `parent.x` paths of the rule), and its value is written as text, as a reference
  writes a scalar: a string as it is, a bool or a number as its literal. The hole is evaluated only
  when the rule fires. A hole that does not parse is a lint error, like a rule that does not. Example:
  `E no such target. Available targets: {keys(targets)}` (a list is not a scalar: write the
  text with `join`).
- A `check` whose expression is a list reports once per element; `each` is the element in the
  message. An empty list holds. An element that is a value of the field (one of its elements or
  fields, at any depth: `value.map(f, f.source).filter(...)`) is reported at its own path, as Go reports
  the value it visits; so is a value of `value@resolved` or `value@userconfig` (an element of a list before its
  expansion); any other element (a name, a computed value) at the field of the rule. The required fields of a map are reported this way,
  at the map, as Go does: `check ...filter(f, ...)   W  required field "{each}" is not set`.
- `check ... at <expr>`: the check is reported at the paths the expression gives, a path as text or a list of
  them, where it would be reported at its field (or at an element, for a list check; `each` is known in the
  clause). Go gives some diagnostics several paths: every place of a key that is defined twice, every resource of
  a file. An element of the list that is a value of the field (one of its elements, as a `filter` of `value` gives
  them) stands for its own path. The location of the diagnostic is that of the value at the first path. The clause is the text after the
  last ` at ` (spaces on both sides) before the severity; the builtin `at(path)` is a call and is no clause.
- `alias <old> [when <expr>]  [both: old]  [W message]`: the when clause is of the report, the old name is folded in
  any case. `both: old` says what the value is when the field and its old name are both written: the old name's
  (Go's rewrite sets the new key from the old one). Without it both stay, and a check of the field reports them.
- In a message `\n` is a newline: a Go message of several lines is written on the one line of its rule. `\{` and
  `\}` are the braces themselves, where `{` would start a hole (`$\{resources.apps.{key}.id\}`). The spaces at the
  end of a line are not part of a message; a text that ends in spaces writes them as a hole (`{"  "}`).
- A string literal is raw: a backslash is a backslash (`"\["` is the regex `\[`). The one escape is `\n`, a newline,
  as in a message (`l + "\n"`); in a regex it matches the same character either way.
- A `default` whose value is absent writes nothing: the field stays as it was (a job gets no `run_as` key from a
  top-level `run_as:` written with no value).
- Several `default` rules on one field need disjoint `when` guards. To express priority, write one
  default with `??` or a nested ternary.
- A field header may use `*`, `[*]`, `{a,b}`. Expressions may not use `{a,b}`. A header may run over
  several lines while a `{` group is open; the continuation lines are indented.
- A header is a path pattern, or several separated by commas, and an optional ` : type`. There is no
  other header form: a rule about a flag or about a resource in some state is written on the field it
  checks, with a `when` guard. The type is written only where the spec reads the field as something its Go
  type does not say (spec §1: `Tmpl`, `Raw`, `Str` where Go has `any`, `enum(a, b)` where the Go type lists no
  values, `any`); the linter rejects a type that is the Go type again.
- One value verb per field: a field has at most one of `default`, `fill`, `rewrite`, `drop` and `managed`. The
  fields that have two today are listed in `lint_allow.txt`, each with its reason.

## Existence

A rule of field F runs when the parent of F exists, whether F itself is set or not. This holds for every
kind, `check` included. A `default`, an `rewrite`, a `drop`, a `managed` rule and a `check` never create the
parent of their field. A `fill` does, when it has an entry to add (below).

- A field exists when a file wrote it, or a rule of that field gave it a value (`input`, `default`,
  `fill`, `managed`, `rewrite`), or it is a struct field of the schema whose parent exists. Go has a value
  for such a field whether or not a file wrote it: `bundle.git`, `presets`, `workspace`,
  `bundle.deployment.lock`. A field of a pointer type (`jobs.*.schedule`, `clusters.*.workload_type`,
  `run_as`), a map key and a list element exist only with a value.
- So `jobs.*.schedule.pause_status  default "UNPAUSED"` applies only to a job that has a schedule, as
  Go `bundle.SetDefault` does: it visits the parents that match the pattern and sets the key that is
  missing (set_default.go:31-45). `bundle.deployment.lock.enabled  default false` applies to every
  bundle.
- `fill M` on field F adds the entries of M that F does not have. When F is absent and M has an entry,
  F becomes M: the map or list is made for its first entry (Go: `if x == nil { x = make(...) }`,
  apply_presets.go:64-67, 239-241). An empty or absent M adds nothing and makes nothing. For a list, an
  entry is the element with a given key: the key of the merge class of the field, else `key` (a list of
  `{key, value}`).
- A `fill` creates what it needs. When M has an entry and a field above F is absent, the fields the header
  names by a literal key between the nearest existing field and F are made, empty, and F in the last of them:
  `resources.sql_warehouses.*.tags.custom_tags  fill ...` makes the `tags` block of a warehouse that has none
  (Go: `if w.Tags == nil { w.Tags = &sql.EndpointTags{} }`, apply_presets.go:322-325). A map key or a list
  element that a `*` or `[*]` of the header stands for is never made: a resource written with no value stays
  absent (Go skips a nil resource, apply_presets.go:55-61). A `fill` with nothing to add, or whose guard does
  not hold, makes nothing: `when is_present(value)` is how a rule says "only where the field is written"
  (`workload_type.clients`).
- A `check` runs on an absent field too (`bundle.name  check is_present(value)` must). A check that is about a
  written value says so: `check ... when is_present(value)`.
- The fields of a target (`targets.**`) are input only: they are merged into the tree (L9) and dropped
  (L10). They get no default, their references are not resolved there and they have no rewrite; the
  fields they are merged into do. Go selects and merges the target before any reference is resolved.

## Phases

A rule is of one of three phases, by where it stands and what it reads: load (the INPUT section and
the `### input` subsection: the files are read and merged), select (a rule that reads the selected
target: `tgt`, `target_name`, `bundle.target`, the target merge), and post (every other rule:
Initialize). The rules of `bundle.target`, `bundle.environment` and `bundle.mode` are select,
and so are the rules that give `bundle.cluster_id` its input; its `rewrite` and its checks (the cluster
override) are post. A stage of a run ends after its phase. A `check` reads the values at the end of its own
phase: a load check reads the tree as the files give it, before any target is merged in, as Go runs
those checks before it selects a target (mutator.DefaultMutators). So a value that only a target
writes is not seen by a load check.

## Reads

- `keys(F)` and `len(F)` read the final value of F like any other read: a map or a list is final when
  its children are, so a key that a `drop` removes is not counted and a key that a rule adds is. There
  is no separate key-set read. (The targets need none: their fields are input only.)
- A rule does not read its own field by its path; it reads `value`. In a `default` or `fill` (body and
  guard) `value` is the input value, in `rewrite` and `drop` the resolved value, in `check` the final value.
  A read of the own field by path is a cycle (spec §13), and is reported as one. `F@resolved` of
  the own field in a rewrite is `value`.
- A rule of the load that rewrites the value of a file before the files are merged (the shorthand of a target
  variable, L8) reads the paths of that file: Go runs it on the file alone.
- In an `input` rule every path is read as written. A managed field is the exception: it has no
  written value (a user value is rejected), so the read gives the value the CLI sets. The target merge
  reads `bundle.target` this way.
- A path with `*` or `[*]` in the middle is the list of the values under every match:
  `resources.apps.*.source_code_path` is the source code path of every app that has one.
- A function argument that is a path (a name, or a field or an element of one) is passed as the path:
  the body reads its fields, and their accessors, as it reads any path. `has_compute(task)` reads
  `task.new_cluster@userconfig`, and does not need the final value of the whole task. `value` and any
  other expression are passed as their value.
- `F@userconfig` after the load is the input of F: the value the files give it after the target merge,
  with its references as written. A value a rule wrote, a default included, has no location and is
  absent. In an `input` rule it is the value of the files before the target merge.
  The value of an `input` rule is the input of its field, whatever the base files wrote there. It is a user
  value when it comes from a file: the base value (`value`), a value of the target (`tgt.mode`), a merge of the two,
  or a value written under an old name; each keeps the location of the file that wrote it, as Go's merge of the
  target keeps the locations of the target's values (config/root.go MergeTargetOverrides). So a field only the
  target writes has `F@userconfig` (`run_as` written in a target is a section a file wrote). A value the rule
  computes that no file wrote (a literal, the value of a let) has no location, like the value of any other rule,
  and `absent` leaves the field without an input.
  Of a list that an `expand` rule replaced it is the list before the expansion: the elements as the files wrote them.
  `F@resolved` of such a list is the list before the expansion with the references of its strings resolved: the
  `value` of the `expand` rule. A check of what a file asked for reads it (the `**` warning of a pipeline library).
- `res` and `task` are paths: `res.git_source` is that field of the enclosing resource, read as any
  path is. `task` is the innermost task (the task of a `for_each_task`, when the field is in one).

## Expressions

CEL-like. No statements, no assignment.

```
literals    "str"  12  1.5  true  false  absent  ENUM_NAME  [a, b]  {k: v}
paths       bundle.mode   resources.jobs.*   tasks[*].task_key   targets[k].default
this        value        the field's own value          value.x     field x of this value
sibling     parent.x     field x in the same map
context     res  key  group  task       enclosing resource, map key, resource group (jobs, pipelines, ...), enclosing task
accessors   F@userconfig  F@resolved
operators   ?:  ??  ||  &&  !  ==  !=  <  <=  >  >=  in  +  -  *  /
calls       f(a, b)                     f must be a builtin or defined in the FUNCTIONS section
macros      xs.all(v, e)  xs.exists(v, e)  xs.exists_one(v, e)  xs.filter(v, e)  xs.map(v, e)  xs.flat_map(v, e)
            `value.all(v, e)` etc. apply to this value
```

- `value` and `parent` are keywords: `value` is the field's own value (which value is fixed by the kind of the rule:
  as written in `input`, `default` and `fill`, resolved in `rewrite` and `drop`, final in `check`), `value.x` the
  field x below it and `value@userconfig` its accessor; `parent.x` is the field x next to it, and `parent` alone does
  not parse. A field named `value` or `parent` is read after a dot (`value.value` is the field `value` of an app's
  environment entry, `parent.value` the value of the variable next to a rule on `variables.*.default`). The linter
  rejects a let, a function, a parameter or a macro variable of either name, and either keyword in a let or a
  function, which is on no field.
- `F@userconfig` is the value as a file wrote it. A value a rule wrote has no location (Go's
  `Locations()` is empty for it), so the accessor is absent for it. Go's `bundle/config/validate`
  checks that test a user value (`pipeline_development_deprecated.go:33`) read it this way. An
  object path keeps the presence test only; its location is not modeled.
- A path with `*` or `[*]` evaluates to the list of matched values.
- A macro over a map is an error. A macro over an absent list reads it as an empty one ("Absent" below).
- `a ?? b` is `a` if set, else `b`. `absent` is the missing value (null and missing are the same).
  What a written zero, null or empty block is once the files are loaded is decided in one place, the presence
  table of the spec (§4, N7): a zero in a field that does not record it is absent, a zero in a field that does is a
  value (`is_present`), a null block is absent, an empty block is present. A rule reads the tree that table gives.
- Two bare words in a row never parse. That is what makes prose fail.

## Absent

A builtin that reads a list, a map or a string reads an absent one as empty, so a rule does not write `?? []`,
`?? {}` or `?? ""` in front of it:

| builtin | value on absent |
|---|---|
| `len(x)` | `0` |
| `keys(x)`, `values(x)`, `refs_in(x)` | `[]` |
| `v in x` | `false` |
| `x.all(v, e)` | `true` |
| `x.exists(v, e)`, `x.exists_one(v, e)` | `false` |
| `x.filter(v, e)`, `x.map(v, e)`, `x.flat_map(v, e)` | `[]` |
| `x.f` (a field of an absent map) | absent |
| `contains(x, s)`, `starts_with(x, s)`, `ends_with(x, s)` | `false` |
| `matches(x, re)` | `matches("", re)` |

Reading absent as empty does not make a field: when the empty list of a macro over an absent list is the value of a
rule (an `rewrite` of a field that is not written, `sync.include`) or of an entry of a map literal, the field or the
entry stays absent. `matches` reads an absent string as the empty text, so a pattern that the empty text matches
holds for it: `is_blank(value.name)` is true for a name that is not written. Every other builtin
and operator passes absent on (`absent + "x"`, `sort(absent)`), and `a ?? b` is how a rule gives a
value in its place.

## Builtins

`is_present has_ref is_pure_ref refs segments len keys values flag env under is_abs rel abs dir base
slash read exists stat glob to_json is_map is_list is_string contains starts_with ends_with
matches lower upper split join base64 satisfies min max sort unique cluster_get type_of
first_present first_nonzero count sum is_kind path_of`

Meaning where not obvious:

- A config path as text (`field`, an argument of `at`, `defs`, `schema` and `segments`, a path of an `at` clause,
  an element of `ref_sites`) has the syntax of `libs/structs/structpath`, which is what Go prints in a diagnostic:
  keys joined by dots, a list index as `[n]`, and a key that holds a character of the syntax (`.`, `[`, `]`, `'`, a
  space, `,`, `"`, a backquote, `{`, `}`) or is empty as `['key']`, a quote in it doubled:
  `resources.jobs['a.b'].tasks[0]`. A reference (`${a.b[0].c}`) is in the same syntax without quoted keys. A path
  is never built by joining text and never taken apart by `split`: `path_of(base, key)` is the path `base` with
  one more key, whatever the key holds (`path_of("resources.jobs", "a.b")` is `resources.jobs['a.b']`), and
  `segments(p)` is the list of the steps of a path or of a reference, a key as a string and an index as an int
  (`segments("resources.jobs['a.b'].tasks[0]")` is `["resources", "jobs", "a.b", "tasks", 0]`). A literal prefix
  whose keys are plain may be written as text (`"resources." + group`).

- `is_present(x)` x is not absent. `is_nonempty(x)` (a function of the spec) x is present and not `""`. It is
  asked of strings only: every use reads a string field, a flag or an environment variable.
- `under(p, dir)` path p equals dir or is below it. `rel(base, p)`, `abs(p)`, `dir(p)`, `base(p)`.
- Paths. A path in an expression is a slash path on every OS. The builtins that read a path from the
  machine (`bundle_root`, `file_of`, `glob`, `glob_in`, `match_entry`, `abs`, `ancestors`, `git.worktree`)
  return it with `/` separators, so `file_of(x) == bundle_root + "/" + name` and `dir(p) + "/" + q` mean
  the same on Windows and on POSIX. `stat`, `read`, `exists` and `glob` take a slash path. `is_abs(p)` is
  the POSIX test (a leading `/`), as Go `path.IsAbs` on a path the user wrote. `is_os_abs(p)` is the
  test of the machine, as Go `filepath.IsAbs`: on Windows a drive path (`C:/x`, `C:\x`) or a UNC
  path, with either separator; elsewhere a leading `/`. A path a builtin returned from the machine is
  absolute in this sense, so a rule that joins a folder with a path that may already be absolute (an
  artifact source: a default, a glob match) tests it with `is_os_abs`, never with `is_abs`. `abs(p)`
  never joins such a path to a folder. `abs(p)` is the cleaned
  path of p: a p that is absolute for the OS is only cleaned, any other p is taken from the bundle
  folder (from the working directory of the run while the bundle folder is being found, L1) (on Windows a path with a leading `/` has no drive and is such a path). The fields that hold a path
  of the machine in the output (`artifacts.*.path` and `artifacts.*.files[*].source`) are written with
  the separators of the OS, as Go `filepath.Join` and `filepath.Glob` write them (artifacts/prepare.go:
  70, 94; expand_globs.go:70); that is the kernel's last step of Initialize, not a rule: every rule
  and every check reads them as slash paths. `os()` is the OS of the run as Go names it (`windows`,
  `linux`, `darwin`): a rule that depends on it says so (the default wheel build command).
- `flag(name)`, `env(name)` command-line flag and environment variable, absent when not given.
  `flag("target")` is the bundle target flag: the value of the root command's persistent `--target`, else of its
  deprecated `--environment` (Go cmd/root/bundle.go targetFlagValue reads the persistent flags of the root, in
  that order, the first that is not empty). A command that defines a `--target` of its own (`pipelines update`:
  a schema; `experimental postgres query`: an instance) takes the value on the command line for itself: it is
  not the bundle target, and `flag("target")` is absent for that run.
- `stat(p)` one of `absent file notebook dir`. A notebook is a file that `libs/notebook` detects as one: an
  `.ipynb` file, or a `.py`, `.r`, `.scala` or `.sql` file whose first line holds `Databricks notebook source`
  (the header, in the comment syntax of the language). `read(p)` file content. `glob(p)` sorted matches.
- `is_kind(x, k)` k one of `string bool int float map list`.
- `first_present(a, b, ...)` first argument that is set.
- `first_nonzero(a, b, ...)` the first argument that is present and not 0; the last argument when none is.
  Of numbers only: `first_nonzero(presets.jobs_max_concurrent_runs, 1)`, `first_nonzero(value, 0)`.

Lists, maps and text:

- `at(path)` final value at a path given as a string or as the path of a ref; absent if none.
- `flatten(list_of_lists)`, `xs.flat_map(v, e)`, `to_map(pairs)` with pairs `[[k, v], ...]`.
- `replace(s, regex, with)` RE2 regex replace of all matches. `trim(s, chars)` strips chars at both ends.
- `ancestors(p)` the directories containing path p, nearest first, ending at the filesystem root.
- `file_of(x)` the file where value x was written; for a value Python returned, the generated file
  `__generated_by_python__.yml` in the bundle root (spec §9, Y4).
  `dir(file_of(x))` is "the directory of the file where written".
- `version(s)` list of leading numeric components: `"13.3.x-scala2.12"` gives `[13, 3]`. Lists compare
  element-wise with `<`, `>=` and so on.
- `command()` the CLI command being run: `validate deploy destroy summary unbind ...`.
- `schema(path)` schema facts for a field path as a map: `{type, enum, required, required_fields, optional, sensitive, zero, tf_only, internal, readonly}`.
  `optional` is true for a struct field whose JSON tag has `omitempty` or `omitzero` (Go does not send it when empty).
  `internal` and `readonly` are the options of the field's `bundle` tag (`libs/structs/structtag`): a field the CLI sets
  itself, and one the configuration does not set. A map value and a list element have neither.
  `required_fields` are the names of the required fields of a map (the generated table of the schema).
  `path` may be `value` for the current field.
- `merge(a, b)` the kernel merge of §4.

Context, references, JSON and effects:

- `field` (context name, like `key`): this field's own path as a string, e.g. `"resources.jobs.j.name"`.
- `xs.closure(v, e)` transitive closure: start with list `xs`, apply `e` (a list) to every element
  `v`, add results not seen before, repeat until nothing new. Each element is visited once, so it
  always terminates. Result keeps discovery order and includes the start elements.
- `fill` accepts a map or a keyed list (keyed per the merge class of the field).
- `ref_sites(prefix)` paths (strings) of all fields whose as-written string holds an unescaped ref
  starting with `prefix`, embedded or whole. `var.X` counts as `variables.X.value`. Fields under
  `targets` and the `variables.*.value` copies are not sites.
- `refs_in(v)` all refs (as path strings) in every string of the subtree `v`.
- `cli_version()` running CLI version string (`Inputs.CLIVersion` when the caller gives one, else the build's).
  `cli_is_dev()` true for a development build.
- `to_json(v)` the value as JSON, the keys of a map sorted, `<`, `>` and `&` as they are: a text is then what Go's
  `%q` prints (`"~> 1"`), which is what a message uses it for.
- `from_json(s)` parsed JSON value, a failure if `s` is not JSON. `from_json(s, file)`: `file` is the name of the
  file `s` was read from; the failure then has the text of the JSON loader, which names the file and the place. `text(v)` scalar as text; map and
  list as JSON with sorted keys. `parse(s, kind)` string parsed as `bool|int|float`, absent if it
  does not parse.
- `strip_marks(s)` removes Unicode combining marks: NFC(remove(Mn, NFD(s))), see Precise definitions 4.
- `valid_glob(s)` true when `s` is a syntactically valid glob pattern.
- `latest_wheels(paths)` keeps, per wheel distribution name, only the path with the highest version;
  paths that are not wheel file names are kept.
- `script_exit(hook)` exit status of an executed script hook; absent when the hook is not configured. The run
  of the command is the caller's (the effect proc, `Inputs.ScriptExit`); the rules read the status only.
- `defs(path)` number of places (file locations) that define the value at `path` in the tree the rule reads. A
  rule of the load reads the files before any target is merged in: a key written in the section of a target is a
  place of `targets.<target>.<path>`, not of `<path>` (a resource that a target overrides is not defined twice,
  L7). A rule of a later phase reads the tree with the selected target merged in: a key written in that target's
  section is a place of `<path>` too, as it is a key of the tree for Go (`queue:` with no value in a target,
  testdata/131).
  `file_resources(file)` list of `{group, key, path}` for resources defined in that file, targets included; `path`
  is where the resource is written (`resources.jobs.a`, `targets.dev.resources.jobs.a`).
- `list_by_name(kind, name)` ids of workspace objects of that kind with that name (effect).

Added for the content of a file (`read`):

- `loc(x)` the place where value `x` is written, as Go prints a location: `<file>:<line>:<column>`, the file as
  the loader was given it. Absent for a value no file wrote. For a message that ends in a position
  (`...only 'targets' should be used: {loc(environments@userconfig)}`).
- `byte_len(s)` the number of bytes of `s` (`len` of a string counts characters).
- `content_type(s)` the media type of content `s` by its first bytes, as Go `http.DetectContentType`
  (the WHATWG sniffing table): `image/png`, `image/jpeg`, `image/gif`, `text/plain; charset=utf-8`, ...

## Expand

`expand <expr>` on a list field gives the list its elements are taken from. It runs after the input of
the list (the target merge, the fold of a keyed list) and before any rule of an element: the generated
elements get the defaults, the rewrites and the checks of an element. `value` is the list with the references
of its strings resolved and nothing else done. A value the expression writes in place of another
(`merge(a, {path: p})`) keeps the location of the value it replaces (N6), so `file_of` of a generated
path is the file of the path it came from.

## Managed

`managed <expr> [when <expr>]  [E|W message]`. The CLI's value replaces any value of the field. A rule
without a severity is silent, as Go overwrites the field (`bundle.target`, `bundle.git.actual_branch`). A rule
with one reports a value a file wrote, with its severity and its message. A value written as `""` is no user
value. `F@userconfig` of a
field below a managed field is still the value the files wrote there (a check on
`jobs.*.deployment.deployment_id` reads it). A managed
field is not resolved and has no rewrite; it does not wait for the layer of its parent, so an input
rule of the parent may read it.

## Alias

`alias <old path>` on field F: a value written under the old name is the value of F when F itself is
not written, and the old name is then not part of the tree. With a severity and a message the old name
is reported where it is written. Both written is left to a check of F, or the old name's value is the value
when the rule says `both: old`. An old name of a root field is
folded at load (Go DefaultMutators: EnvironmentsToTargets, ComputeIdToClusterId); an old name of a
resource field in Initialize. `var.*` with alias `variables.*.value` is a reference root, read by the
resolver (X2), not a field.

## Effects and failure

Effects are builtins that do I/O: `list_by_name`, `cluster_get`, `stat`, `read`, `glob`, `from_json(read(..))`,
`script_exit`, and the `user` and `git` values of §6. An effect can fail.

- A failure is a value: `fail(msg)` makes one; `failed(x)` tests for one; `reason(x)` is its message.
- Every operation on a failure yields that failure, except `failed`, `reason` and the condition of
  `?:` when it is a `failed(...)` test. `??` does not catch failures.
- A field whose final value is a failure gets an error whose text is the reason (its rule id is `E-effect`) and is
  poisoned. A rule that wants to continue writes `failed(x) ? fallback : x`.
- A failure is reported once. A check that tests an effect with `failed` and reports it gives the diagnostic of that
  failure, with Go's text, path and location; the field that holds the failure then gets no `E-effect` error
  (`variables.*.lookup`: `check !failed(lookup(value))  E  failed to resolve ..., err: {reason(lookup(value))}`).

## Precise definitions

What a builtin does where the Go code it stands for leaves no choice.

1. `satisfies(v, c)`: true when the Masterminds semver v3 constraint c (`semver.NewConstraint(c).Check(semver.NewVersion(v))`) accepts v. A prerelease version satisfies a constraint only when the constraint names a prerelease on the same major.minor.patch (Masterminds v3 rule). Syntax of c is checked first (cli_constraint_re), so satisfies is only called on matching text.
2. `cli_is_dev()`: the prerelease of cli_version() is exactly "dev" (verify_cli_version.go:45 `version.Prerelease() == "dev"`).
3. `list_by_name(kind, name)` (effect): ids of objects of kind with exactly that name, as the resolver of that kind matches (bundle/config/variable/resolve_*.go): cluster: ClusterSources api and ui, cluster_name equal, cluster_id; job: settings name equal, job_id; service_principal: displayName eq filter, application_id; metastore: name equal, metastore_id; notification_destination: display name equal, id; dashboard: ListAll, name equal, id; alert, query, warehouse, pipeline, cluster_policy, instance_pool: SDK GetBy helpers (exact name, the id field); usage_policy: usagepolicy.ResolveIDByName (server partial match, then policy_name equal ignoring case after trimming both sides, policy_id). Note: `list_by_name` returns all matches; lookup decides the failure (service_principal takes the first).
4. `strip_marks(s)`: NFC(remove(Mn, NFD(s))). libs/textutil/transform.go NormalizeMarks is transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC). The NFC step changes the count of "_" for non-Latin1 output (for example Hangul), so it is not optional.
5. `version(s)`: split s on "."; take the longest prefix of components that are all decimal digits; the result is a list of their integers. version("13.3.x-scala2.12") = [13, 3]; version("12.2-scala2.12") = [12]. Lists compare element-wise with the longer list greater on a tie (Go semver of "vX.Y" uses only two parts; the spec uses this list form).
6. `first_present(a, b, ...)` is the first argument that is set (not absent). `first_nonzero(a, b, ...)` is the first argument that is set and is
   not the number 0, else the last argument, whatever it is; the arguments after the one it returns are not evaluated.
7. `ref_sites(prefix)`: segment-boundary match (`variables.X` does not match `variables.XY`); `var.X` counts as `variables.X.value` (dynvar.VariableName, libs/dyn/dynvar/ref.go:198-209).
8. `valid_glob(s)`: true when pathlib.Match(s, "") returns no error (path.Match syntax; Go checks the joined, cleaned, relative pattern: resolve_job_run_file_triggers.go validateFileTriggerPattern).
9. `from_json(s)`: parsed JSON; the JSON literal null is absent (not a failure); a failure when s is not JSON. `from_json(absent)` is a failure, so callers test is_present first. The keys of an object keep their order; a number that is an int64 is an int, any other a float (`1.0` is a float), as libs/dyn/jsonloader reads it. The reason of a failure is `error decoding JSON at <file>:<line>:<column>: <text of the decoder>`; text after the value is `unexpected additional content`.
10. `text(v)`: string as is; bool "true" or "false"; int in decimal; float as strconv 'f' with -1 digits; time as its String(); map and list as JSON with sorted keys (resolve_job_run_value_triggers.go encodeTriggerValue).
11. `defs(path)`: count of file locations that define the value at path (see `defs` above for the selected target); 0 when nowhere. A key written with an explicit null (`key:` with no value) is a definition: its value is absent (K2) but the location counts, so `defs(p) > 0 && !is_present(at(p))` is an explicit null. `sum([])` is 0 (used by key_defs).
12. `schema(p).sensitive`: IsSensitiveResourceField (dresources/redact_config.go:79-93): p is under resources.<type>.<key> and has a sensitive_fields pattern prefix from the type's config (configs/*.yml). `schema(p).type`: string, bool, int, float, map, list, struct-as-"object" or "map" (choose one; the job_runs rule needs struct to be distinguishable from map).
13. `script_exit(hook)`: exit status of the hook; a failure when the hook is not run because DATABRICKS_BUNDLE_RESTRICTED_CODE_EXECUTION is set (scripts.go:92-94).
14. `unique(xs)`: keeps first occurrences in order. `closure(v, e)`: breadth-first: the start elements in order, then the results of each element in the order the elements were added. The order is part of the contract (K1). The spec uses it twice: `reaches` tests membership, and `uc_parents` lists the catalogs and schemas above an object. Go walks those with a LIFO stack and records a parent when it is found (capture_pipeline_dependencies.go:201-226); the list is the same, because only a schema has a parent that has a parent.
15. `schema(p).tf_only`: true when the field exists only in the Terraform provider schema (generated
    table `terraform_dabs_map.TerraformOnlyFields`), for `p` of the form `resources.<type>.<key>.<field path>`.

## Functions

A new function goes into the FUNCTIONS section with a definition. It is acceptable only if

- its body is itself an expression in this language (write it: `name(args) = <expr>`), or
- it is a general, reusable operation with an example table (string normalization, path math,
  permission level ranking), not a wrapper for one rule's prose.

`run_as_ok(value)`, `validate_app(value)` and the like are prose in disguise and are rejected in review.

## Globs and paths

- `escape_glob`, `glob_in`, `match_entry`, `path_join`, `first_nonempty`, `strip_ext` and `lookup` are functions of
  the spec (FUNCTIONS section), not builtins: each has a body in this language. The builtin under them is `glob`.
  `escape_glob` escapes the four characters `filepath.Match` treats as special (`[`, `\`, `*`, `?`); `]`, `^`, `{`,
  `}`, `-` and `!` are literal outside a class. Checked with `filepath.Glob` on folders named `a[1]`, `b*c`, `d?e`,
  `f\g`, `h]i`, `j^k`, `l{m}`, `n-o`: each literal folder matches its file, and its pattern file part keeps its
  meaning.
- `replace(s, regex, with)`: RE2 syntax; `$1` in `with` is the first group. String literals are raw: `"\["` is the regex `\[`, and `"\\"` is the regex `\\` (one backslash).
