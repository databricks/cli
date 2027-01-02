# Local disk cache (`libs/cache/v2`)

`libs/cache/v2` memoizes expensive, idempotent CLI computations (API lookups, metadata probes, throttle markers) across invocations on one machine.
Where this document and the code disagree, the code is authoritative and this document has a bug.

## Invariants

Every change to the package must preserve these:

* **Memoization only.** A hit returns a value stored by a completed `Put` with the same component, key, type fingerprint, and format that is still fresh by the reader's TTL. Any entry may vanish at any time; callers must be correct on a miss.
* **Fail-open data path.** `Get`, `Put`, and `GetOrCompute` never return cache errors; every failure degrades to a miss or a skipped write. Only `compute` and context errors reach the caller.
* **Zero goroutines.** All work, including sweeping, runs synchronously on the caller's goroutine. Each call inspects a bounded number of entries; a due sweep still lists and sorts all of `v1/`.
* **Disabled means zero disk I/O.** `DATABRICKS_CACHE_ENABLED` is read once in `Open` via `env.GetBool` (unset means enabled; `0`/`f`/`false`/`no`/`off`, empty, or unparseable means disabled). When disabled, `Get`, `Put`, and `GetOrCompute` touch no files or directories and emit no observer events.
* **Reads never create.** `Get` and any sweep it triggers never create `databricks-cli-cache/` or `v1/`, and never write `.sweep` when `v1/` does not exist; only `Put` and the miss-write path of `GetOrCompute` create directories.
* **POSIX and Windows.** Identical semantics on both. Sharing violations against handles held by older binaries fail open as a skipped write, skipped deletion, or miss.

Non-goals: durability, cross-process single-flight (the last rename wins), size-based eviction, and confidentiality beyond file modes; do not cache secrets.

## Public API

```go
type Spec struct { Component string; TTL time.Duration; Version string }
type CacheKey struct { ... } // zero value is invalid
type Outcome int             // OutcomeHit, OutcomeMiss, OutcomeComputeError
type Event struct { Component string; Outcome Outcome; ComputeDuration time.Duration }

func Open(ctx context.Context, opts ...Option) *Store // goroutine-safe, no cache-directory I/O
func BaseDir(ctx context.Context) (string, error)     // absolute base dir, no mkdir
func WithBaseDir(dir string) Option                   // overrides DATABRICKS_CACHE_DIR
func WithObserver(fn func(Event)) Option              // nil is ignored
func Key(parts ...string) CacheKey
func Get[T any](ctx context.Context, s *Store, spec Spec, key CacheKey) (T, bool)
func Put[T any](ctx context.Context, s *Store, spec Spec, key CacheKey, value T)
func GetOrCompute[T any](ctx context.Context, s *Store, spec Spec, key CacheKey, compute func(context.Context) (T, error)) (T, error)
```

`GetOrCompute` checks `ctx.Err()` up front and returns it without computing. When enabled, it then invokes the observer (if any) once, synchronously and before any write, with `OutcomeHit`, `OutcomeMiss` (carrying `ComputeDuration`, skipping the write if `ctx` was canceled during `compute` while still returning the computed value), or `OutcomeComputeError` (without caching). `Put` and `GetOrCompute` marshal `&value` so pointer-receiver `MarshalJSON` methods run symmetrically with `json.Unmarshal`.

## On-disk layout and defaults

```text
<base>/                              WithBaseDir > DATABRICKS_CACHE_DIR > os.UserCacheDir()/databricks
├── databricks-cli-cache/            store directory (0700)
│   ├── .sweep                       sweeper state: {"last_run": RFC 3339Nano UTC, "cursor": "<name>"}
│   ├── v1/                          Format 1 entries; sweeper removes only *.json and .*.tmp
│   │   ├── <64 hex>.json            entry envelope
│   │   └── .<name>.<16 hex>.tmp     in-flight write (entries and .sweep)
│   └── v2/ ...                      reserved for future formats; never read or swept by Format 1
├── <semver>/<component>/*.json      legacy libs/cache entries
├── <semver>/skills, skills-pinned   libs/skills
├── compat-manifest.json             libs/clicompat
└── databricks-cli-update-check.lock libs/versioncheck
```

Defaults (in `store.go`): `maxClockSkew = 5m`, `maxSweepSkew = 24h`, `sweepInterval = 1h`, `tempGrace = 10m`, `maxSweepEntries = 256`, `maxReadBytes = 16 MiB` (`4 KiB` for `.sweep`).

`Open` performs no cache-directory I/O (`filepath.Abs` may consult the working directory for a relative base); each operation opens `databricks-cli-cache/` as an `*os.Root` after checking `Lstat` + `os.SameFile`, so symlinks and non-directories are rejected, and closes it when done. No handle is held between operations, because on Windows an open directory handle makes `os.RemoveAll` (`databricks cache clear`) fail for every other process. All store I/O goes through `*os.Root` (`0700` directories, `0600` files) after verifying `v1/` is a real directory. Writes go to `v1/.<name>.<16 hex>.tmp` (`O_EXCL`, no fsync) and rename into place; envelopes larger than `maxReadBytes` are not written. Reads check `Lstat` (regular file, `<= maxReadBytes`), open, verify `os.SameFile`, and read through `io.LimitReader(f, maxReadBytes+1)`. If `databricks-cli-cache/` is removed or replaced between operations, the next operation opens whatever is there now. Transient errors (`ErrNotExist`, an `os.MkdirAll` failure with `EEXIST` whose parent is a directory or missing, or the store directory being replaced between `Lstat` and `OpenRoot`) never permanently disable the store; other failures to open it disable the `Store` for the rest of its lifetime, logged at warning level once per process for a user-configured base directory and at debug level otherwise.

## Format 1 envelope and forward compatibility

```json
{"v":1,"component":"user","created_at":"...","expires_at":"...","payload":...}
```

Timestamps are UTC RFC 3339 (`time.RFC3339Nano`, `.UTC().Round(0)`) and must satisfy `created_at < expires_at`. All five fields are required and `v` must equal `1`; `payload` may be `null` (distinct from absent) and is decoded directly from `json.RawMessage` into `T`. Unknown fields are ignored. On parse/sweep, `component` only needs to be non-empty (and equal `spec.Component` on `Get`), so future releases can relax component naming without older sweepers deleting their entries.

Breaking format changes get a new epoch directory (`v2/`). Format 1 never reads or sweeps sibling epoch directories; a future Format 2 sweeper can reclaim expired `v1/` entries using the frozen `created_at`/`expires_at` header and remove `v1/` once empty.

## Keys and structural type fingerprinting

Entry filenames are `hex(SHA-256)` over length-prefixed (`uint64` big-endian) segments: format version (`"1"`), component (`^[a-z0-9][a-z0-9_-]{0,63}$`), type fingerprint hex, `Spec.Version`, release scope (`"release:" + releaseID` when the type is opaque and `Spec.Version == ""`, else `""`), followed by a raw `uint64` big-endian part count and each length-prefixed part. Invalid specs (bad component or `TTL <= 0`), invalid keys (`Key()`, `Key("")`, or zero-value `CacheKey{}`; multi-part `Key("a", "")` is valid), or unsupported types bypass the cache with no I/O.

The type fingerprint (`internal/typefp`) hashes the JSON-visible Go structure of `T`, memoized per root `reflect.Type`:
* Basic kinds by kind name; pointers, slices, arrays (with length), and maps (key + element) structurally; plain Go type names are ignored.
* Structs walk exported fields and unexported embedded structs (including `*struct`) in declaration order, skipping `json:"-"` fields, recording Go name, raw `json` tag, embedded flag, and field type.
* Repeated composite types (both recursive cycles and shared diamond subgraphs) emit `ref:N` (pre-order first-visit ID), keeping the walk O(V+E). Because `ref:N` follows Go type identity, sharing or splitting a field type changes the fingerprint even when the JSON shape is the same.
* Custom-marshaler types (non-pointer `T` where `T` or `*T` implements `json.Marshaler`, `json.Unmarshaler`, `encoding/json/v2.MarshalerTo`, `UnmarshalerFrom`, `encoding.TextMarshaler`, `TextUnmarshaler`, or `TextAppender`) hash both their qualified name (`PkgPath + "." + Name`, falling back to `t.String()` for unnamed types) and their fields leniently (recording unsupported kinds by kind name instead of failing).
* Interface types (`any`, etc.) anywhere in `T` emit `iface:<name>` and mark `T` opaque, mixing the CLI release version (`build.GetInfo().GetSanitizedVersion()`) into the key unless `Spec.Version` is set.
* Non-JSON kinds (`chan`, `func`, `complex*`, `unsafe.Pointer`, or map keys other than string/integer/`TextMarshaler`/`TextAppender`) outside custom marshalers are unsupported and bypass the cache.

## TTL, clock skew, and expiry

An entry is fresh iff `created_at < expires_at`, `created_at <= now + maxClockSkew`, and `now < min(expires_at, created_at + spec.TTL)`. Lowering a caller's TTL takes effect immediately, and long TTLs survive small backward clock steps. File mtime is ignored for expiry.

## Sweeping

Sweeping runs synchronously on the root an operation opened: after a `Get` or `Put` with a valid spec and key, and in `GetOrCompute` right after the lookup, on a hit or a miss (before `compute` runs). It is throttled via `.sweep` and an in-memory deadline (`min(last_run, now) + sweepInterval`, rechecked if the local clock steps backward). A sweep is due when `.sweep` is missing/corrupt, `now - last_run >= sweepInterval`, or `last_run > now + maxClockSkew`. If `v1/` does not exist, sweeping returns immediately without creating `v1/` or writing `.sweep`.

Each due pass lists `v1/`, sorts names, starts strictly after `cursor` (wrapping to the start if nothing follows `cursor`), and inspects at most `maxSweepEntries` names (counting all listed names):
* `.*.tmp` (regular files): removed once `now - mtime >= tempGrace`.
* `*.json` (regular files): removed if `size > maxReadBytes`, corrupt envelope, expired (`now >= expires_at`), or `created_at > now + maxSweepSkew`.
* Everything else (directories, symlinks, other names, unreadable files) is left alone.

After the pass (or context cancellation), `.sweep` is updated atomically via `v1/.sweep.<16 hex>.tmp` + rename with `last_run = now` and `cursor = ""` if the pass reached the end of `v1/` or `lastInspectedName` otherwise.
