# decodebench

A study of ways to decode `*yaml.Node` (go.yaml.in/yaml/v4) into `config.Root`
together with a side channel and diagnostics, without reflection on the hot
path where possible. Nothing outside this directory depends on it.

Run everything (from the repo root):

```sh
go install golang.org/x/perf/cmd/benchstat@latest   # once
internal/decodebench/run.sh                         # gen equiv bench size cold compile lines safety
FUZZTIME=10m internal/decodebench/run.sh fuzz
```

Results go to `$OUT` (default `/tmp/decodebench-results`).

## What every decoder produces

The same three things, compared by `TestEquivalence` through a common dump on
the benchmark inputs and on `inputs.Malformed()`:

1. The decoded `config.Root`, including `ForceSendFields` for written zeros of
   scalar fields whose declaring struct has one (the rule of
   `libs/dyn/convert`).
2. The side channel (`core.Entry`, one per struct field, sequence element and
   map entry, in document order in one flat slice with parent indexes):
   line/column (file is per result), `FlagNull`, `FlagZero`, `FlagEmpty`, and
   `FlagRef` with the `${...}` text for fields that cannot hold a string (the
   typed field stays zero).
3. Diagnostics: unknown field (warning), duplicate key (warning, first wins),
   wrong kind (`expected string, found map`), lossy numbers (non-integral or
   out-of-range float into int, int beyond 2^53 into float), non-scalar keys,
   alias expansion limit.

Field rules (shared through `schema`): JSON tag names, embedded structs inlined
breadth-first with the shallowest field winning, `json:"-"` and untagged fields
skipped. Not covered: YAML merge keys (`<<` is reported as an unknown field),
the embedded `*iam.User` of `workspace.current_user` (read-only, filled by the
CLI), custom `UnmarshalJSON` methods (none matter for YAML input).

Scalar conversion, key validation and duplicate detection live in `core` and
are shared, so the approaches differ only in how they find a field and write a
value.

## Approaches

| name | package | lookup | writes | reflect on hot path | unsafe |
|---|---|---|---|---|---|
| `refl` | `refl` | `map[string]int` per type, cached lazily in a `sync.Map` | `reflect.Value` | yes | no |
| `gen` | `gen` | generated `switch` on key per type | typed Go | no | no |
| `unsafetab` | `unsafetab` | `map[string]int32` per type, built at init from reflection | `unsafe.Pointer` + offset | allocation, non-`[]string` slices, non-`map[string]string` maps | yes |
| `combin` | `combin` | same, closures composed at init | `unsafe.Pointer` via per-type closures | same as `unsafetab` | yes |
| `table_unsafe` | `table` | binary search in a generated static table | `unsafe.Pointer` + `unsafe.Offsetof` offsets; generated typed helpers for allocation and map inserts | no | yes |
| `table_setters` | `table` | same table | generated typed accessors, pointers passed as `any` | no | no |
| `table_reflect` | `table` | same table | `reflect.Value` | yes | no |

References without a side channel: `ref_node_decode_any` (`yaml.Node.Decode`
into `any`; v4 has no JSON-tag support, so decoding into `config.Root` directly
would silently drop most fields) and `ref_cli_totyped` / `ref_cli_dyn_totyped`
(today's CLI path: `yamlloader` to `dyn.Value`, then `convert.ToTyped`).

Regenerate after SDK or config changes: `go run ./internal/decodebench/cmd/codegen`.
`run.sh gen` fails when the generated code is stale.
