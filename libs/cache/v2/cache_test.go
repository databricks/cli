package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cache/v2/internal/typefp"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withClock(now func() time.Time) Option    { return func(c *config) { c.now = now } }
func withReleaseID(id string) Option           { return func(c *config) { c.releaseID = id } }
func withSweepInterval(d time.Duration) Option { return func(c *config) { c.sweepInterval = d } }
func withMaxSweepEntries(n int) Option         { return func(c *config) { c.maxSweepEntries = n } }
func withMaxReadBytes(n int64) Option          { return func(c *config) { c.maxReadBytes = n } }

// sweep runs one sweep chunk regardless of the sweep interval.
func sweep(ctx context.Context, s *Store) {
	if ctx.Err() != nil {
		return
	}
	root, ok := s.openRoot(ctx, false)
	if !ok {
		return
	}
	defer root.Close()
	state, _ := readSweepState(root)
	s.sweepChunk(ctx, root, state.Cursor)
}

// removeAllTimeout bounds how long removeAll retries. Antivirus scanners and
// the search indexer on Windows hold new files open for tens to hundreds of
// milliseconds; a handle the cache itself leaked would never be released.
const removeAllTimeout = 5 * time.Second

// removeAll retries os.RemoveAll until removeAllTimeout. On Windows, a
// directory can't be removed while any process holds a handle in it.
func removeAll(t testing.TB, path string) {
	t.Helper()
	deadline := time.Now().Add(removeAllTimeout)
	for {
		err := os.RemoveAll(path)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			require.NoError(t, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func has[T any](ctx context.Context, s *Store, spec Spec, key string) bool {
	_, ok := Get[T](ctx, s, spec, Key(key))
	return ok
}

func disabledContext(ctx context.Context) context.Context { return env.Set(ctx, envEnabled, "false") }

// setUserCacheHome points os.UserCacheDir at dir on every platform; an empty
// dir makes it fail.
func setUserCacheHome(t *testing.T, dir string) {
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("LocalAppData", dir)
}

// recorder captures "level: message" log lines and observer Events.
type recorder struct {
	mu      sync.Mutex
	entries []string
	events  []Event
}

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *recorder) WithAttrs([]slog.Attr) slog.Handler       { return r }
func (r *recorder) WithGroup(string) slog.Handler            { return r }
func (r *recorder) observe(ev Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *recorder) context(ctx context.Context) context.Context {
	return log.NewContext(ctx, slog.New(r))
}

func (r *recorder) outcomeCount(o Outcome) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, ev := range r.events {
		if ev.Outcome == o {
			n++
		}
	}
	return n
}

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	level := "debug: "
	if rec.Level >= log.LevelWarn {
		level = "warn: "
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, level+rec.Message)
	return nil
}

func (r *recorder) count(prefix string) int { return len(r.withPrefix(prefix)) }

func (r *recorder) withPrefix(prefix string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.entries {
		if strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

func (r *recorder) observed() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

type fixture struct {
	t    *testing.T
	base string
	now  time.Time
	rec  *recorder
	s    *Store
}

var testSpec = Spec{Component: "test", TTL: time.Hour}

func newFixture(t *testing.T, opts ...Option) *fixture {
	f := &fixture{
		t:    t,
		base: filepath.Join(t.TempDir(), "base"),
		now:  time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
		rec:  &recorder{},
	}
	f.s = f.open(opts...)
	return f
}

// ctx pins the cache on so an inherited DATABRICKS_CACHE_ENABLED=false does not
// disable the store under test.
func (f *fixture) ctx() context.Context {
	return f.rec.context(env.Set(f.t.Context(), envEnabled, "true"))
}
func (f *fixture) advance(d time.Duration)    { f.now = f.now.Add(d) }
func (f *fixture) open(opts ...Option) *Store { return f.openWithContext(f.ctx(), opts...) }

func (f *fixture) openWithContext(ctx context.Context, opts ...Option) *Store {
	clock := withClock(func() time.Time { return f.now })
	return Open(ctx, append([]Option{WithBaseDir(f.base), clock, WithObserver(f.rec.observe)}, opts...)...)
}

func (f *fixture) storeDir() string  { return filepath.Join(f.base, storeDirName) }
func (f *fixture) formatDir() string { return filepath.Join(f.storeDir(), formatDirName) }
func (f *fixture) sweepFile() string { return filepath.Join(f.storeDir(), sweepFileName) }

func (f *fixture) readSweepState() sweepState {
	data, err := os.ReadFile(f.sweepFile())
	require.NoError(f.t, err)
	var st sweepState
	require.NoError(f.t, json.Unmarshal(data, &st))
	return st
}

// plant writes path, creating parent directories, and returns it.
func (f *fixture) plant(path string, data []byte) string {
	require.NoError(f.t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(f.t, os.WriteFile(path, data, 0o600))
	return path
}

// envelope encodes a Format 1 entry of component "test" created at f.now+created.
func (f *fixture) envelope(created, ttl time.Duration, payload string) []byte {
	data, err := encodeEnvelope("test", f.now.Add(created), f.now.Add(created+ttl), json.RawMessage(payload))
	require.NoError(f.t, err)
	return data
}

func entryPath[T any](t *testing.T, s *Store, spec Spec, key string) string {
	key64, err := prepareKey[T](t.Context(), s, spec, Key(key))
	require.NoError(t, err)
	return filepath.Join(s.storeDir, formatDirName, key64+".json")
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func chtimes(t *testing.T, path string, mtime time.Time) {
	require.NoError(t, os.Chtimes(path, mtime, mtime))
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	require.NoError(t, os.Chmod(path, mode))
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

func dirNames(t *testing.T, dir string) []string {
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// committedEntries lists entry files (not temp files) in dir.
func committedEntries(t *testing.T, dir string) []string {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, ".json") && !strings.HasPrefix(n, ".") {
			names = append(names, n)
		}
	}
	return names
}

func skipOnWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks and POSIX permissions are not reliable on Windows")
	}
}

// --- configuration ---

func TestOpen(t *testing.T) {
	open := Open
	for value, want := range map[string]bool{"true": true, "1": true, "false": false, "off": false, "": false} {
		t.Setenv(envEnabled, value)
		assert.Equal(t, want, open(t.Context(), WithBaseDir(t.TempDir())).enabled, "%q", value)
	}
	require.NoError(t, os.Unsetenv(envEnabled))

	optDir, envBase := t.TempDir(), t.TempDir()
	ctx := env.Set(t.Context(), envDir, envBase)
	s := open(ctx, WithBaseDir(optDir), WithObserver(nil))
	assert.True(t, s.enabled)
	assert.True(t, s.userConfiguredRoot)
	assert.Equal(t, filepath.Join(optDir, storeDirName), s.storeDir)
	assert.False(t, exists(s.storeDir), "Open performs no disk I/O")
	assert.Equal(t, filepath.Join(envBase, storeDirName), open(ctx).storeDir)
	base, err := BaseDir(ctx)
	require.NoError(t, err)
	assert.Equal(t, envBase, base)

	// WithObserver(nil) leaves observe nil.
	assert.Nil(t, s.cfg.observe)
	for range 2 {
		v, err := GetOrCompute(ctx, s, testSpec, Key("k"), func(context.Context) (int, error) { return 1, nil })
		require.NoError(t, err)
		assert.Equal(t, 1, v)
	}
	_, err = GetOrCompute(ctx, s, testSpec, Key("e"), func(context.Context) (int, error) { return 0, errors.New("boom") })
	require.EqualError(t, err, "boom")

	t.Chdir(t.TempDir())
	assert.True(t, filepath.IsAbs(open(ctx, WithBaseDir("relative")).storeDir))
	setUserCacheHome(t, t.TempDir())
	ucd, err := os.UserCacheDir()
	require.NoError(t, err)
	ctx = env.Set(t.Context(), envDir, "")
	base, err = BaseDir(ctx)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(ucd, "databricks"), base)
	assert.False(t, open(ctx).userConfiguredRoot)

	// Without a resolvable base directory the store is disabled.
	setUserCacheHome(t, "")
	rec := &recorder{}
	ctx = rec.context(ctx)
	_, err = BaseDir(ctx)
	require.ErrorContains(t, err, "cannot resolve user cache directory")
	assert.False(t, open(ctx).enabled)
	assert.False(t, open(disabledContext(ctx)).enabled)
	assert.Len(t, rec.entries, 1, "only an enabled store reports why it is disabled")
	assert.Equal(t, 1, rec.count("debug: [Local Cache] disabled: cannot resolve user cache directory"))
}

func TestDisabledStoreHasZeroDiskIO(t *testing.T) {
	f := newFixture(t)
	ctx := disabledContext(f.ctx())
	s := f.openWithContext(ctx)
	calls := 0
	for range 2 {
		Put(ctx, s, testSpec, Key("k"), 1)
		assert.False(t, has[int](ctx, s, testSpec, "k"))
		v, err := GetOrCompute(ctx, s, testSpec, Key("k"), func(context.Context) (int, error) {
			calls++
			return 7, nil
		})
		require.NoError(t, err)
		assert.Equal(t, 7, v)
	}
	assert.Equal(t, 2, calls)
	sweep(ctx, s)
	_, ok := s.openRoot(ctx, true)
	assert.False(t, ok)
	assert.False(t, exists(f.base))
	assert.Empty(t, f.rec.observed())
}

// --- values, keys, and specs ---

type sample struct {
	ID      int64             `json:"id"`
	Big     uint64            `json:"big"`
	Name    string            `json:"name"`
	Attrs   map[string]string `json:"attrs"`
	Created time.Time         `json:"created"`
	Raw     []byte            `json:"raw"`
}

type ptrMarshaler struct{ Val string }

func (p *ptrMarshaler) MarshalJSON() ([]byte, error) { return json.Marshal("ptr:" + p.Val) }

func (p *ptrMarshaler) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	val, ok := strings.CutPrefix(s, "ptr:")
	if !ok {
		return errors.New("missing ptr: prefix")
	}
	p.Val = val
	return nil
}

type failingMarshaler struct{}

func (failingMarshaler) MarshalJSON() ([]byte, error) { return nil, errors.New("cannot marshal") }

func TestPutGetRoundTrip(t *testing.T) {
	f := newFixture(t)
	ctx := f.ctx()
	want := sample{
		ID:      1<<60 + 7,
		Big:     math.MaxUint64,
		Name:    "héllo <&>",
		Attrs:   map[string]string{"x": "y"},
		Created: time.Date(2025, 1, 2, 3, 4, 5, 6, time.UTC),
		Raw:     []byte{0, 1, 255},
	}
	key := Key("h", "1152921504606846983")
	Put(ctx, f.s, testSpec, key, want)
	got, ok := Get[sample](ctx, f.s, testSpec, key)
	assert.True(t, ok)
	assert.Equal(t, want, got)
	_, ok = Get[int64](ctx, f.s, testSpec, key)
	assert.False(t, ok, "another type shares the entry")
	assert.False(t, has[sample](ctx, f.s, testSpec, "other"))

	// A null payload is a hit, and distinct from a zero value.
	Put[*int](ctx, f.s, testSpec, Key("nil"), nil)
	Put(ctx, f.s, testSpec, Key("zero"), 0)
	p, ok := Get[*int](ctx, f.s, testSpec, Key("nil"))
	assert.True(t, ok)
	assert.Nil(t, p)
	assert.True(t, has[int](ctx, f.s, testSpec, "zero"))
	assert.False(t, has[int](ctx, f.s, testSpec, "nil"))

	// Pointer-receiver marshalers run on Put and GetOrCompute.
	Put(ctx, f.s, testSpec, Key("p"), ptrMarshaler{Val: "hello"})
	pm, _ := Get[ptrMarshaler](ctx, f.s, testSpec, Key("p"))
	assert.Equal(t, "hello", pm.Val)
	for range 2 {
		got, err := GetOrCompute(ctx, f.s, testSpec, Key("p2"), func(context.Context) (ptrMarshaler, error) {
			return ptrMarshaler{Val: "computed"}, nil
		})
		require.NoError(t, err)
		assert.Equal(t, "computed", got.Val)
	}
	assert.Equal(t, 1, f.rec.outcomeCount(OutcomeHit))

	// A payload that no longer decodes into T is a miss.
	f.plant(entryPath[ptrMarshaler](t, f.s, testSpec, "p"), f.envelope(0, time.Hour, `"no prefix"`))
	assert.False(t, has[ptrMarshaler](ctx, f.s, testSpec, "p"))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] lookup failed to decode payload"))

	path := entryPath[int](t, f.s, testSpec, "zero")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(data), `{"v":1,"component":"test","created_at":"`), string(data))
	assert.Len(t, filepath.Base(path), 64+len(".json"))
	if runtime.GOOS != "windows" {
		for p, mode := range map[string]os.FileMode{path: 0o600, f.formatDir(): 0o700, f.storeDir(): 0o700} {
			info, err := os.Stat(p)
			require.NoError(t, err)
			assert.Equal(t, mode, info.Mode().Perm(), p)
		}
	}
}

func TestKeys(t *testing.T) {
	for _, k := range []CacheKey{Key(), Key(""), {}} {
		assert.Empty(t, k.parts, "%+v", k)
	}
	derive := deriveKey
	// Length prefixes keep part boundaries unambiguous.
	seen := map[string]int{}
	for i, k := range []CacheKey{
		Key("a"), Key("a", ""), Key("", "a"), Key("", ""), Key("\x00"), Key("ab", "c"), Key("a", "bc"),
		Key("abc"), Key(`"a"`),
	} {
		h := derive("1", "c", "fp", "", "dev", false, k)
		assert.Len(t, h, 64)
		assert.NotContains(t, seen, h, "key %d collides with key %d", i, seen[h])
		seen[h] = i
	}

	k := Key("k")
	base := derive("1", "comp", "fp", "", "r1", false, k)
	for name, variant := range map[string]string{
		"format":    derive("2", "comp", "fp", "", "r1", false, k),
		"component": derive("1", "comp2", "fp", "", "r1", false, k),
		"type":      derive("1", "comp", "fp2", "", "r1", false, k),
		"version":   derive("1", "comp", "fp", "v", "r1", false, k),
		"opaque":    derive("1", "comp", "fp", "", "r1", true, k),
		"key":       derive("1", "comp", "fp", "", "r1", false, Key("k2")),
	} {
		assert.NotEqual(t, base, variant, name)
	}
	// The release scopes only unversioned opaque types.
	assert.Equal(t, base, derive("1", "comp", "fp", "", "r2", false, k))
	assert.Equal(t, derive("1", "comp", "fp", "v", "r1", true, k), derive("1", "comp", "fp", "v", "r2", true, k))
	assert.NotEqual(t, derive("1", "comp", "fp", "", "r1", true, k), derive("1", "comp", "fp", "", "r2", true, k))

	// Entry names are a compatibility contract between releases sharing a
	// cache directory: any change here orphans every existing entry.
	fp := typefp.Of(reflect.TypeFor[string]())
	require.NoError(t, fp.Err)
	assert.Equal(t, "93ebcd452c7feb4946bb5c09fe571bf4e7b9f543ae9a27a8ef5123f00a80cd5f", derive("1", "golden", fp.Hash, "", "dev", fp.Opaque, Key("part", "")))

	// Components never become file names, so Windows device names are fine.
	for _, name := range []string{"a", "0", "auth-token_cache", strings.Repeat("a", 64), "con", "nul"} {
		assert.NoError(t, validateComponent(name), name)
	}
	for _, name := range []string{"", "-a", "_a", "A", "a.b", "a/b", "a b", strings.Repeat("a", 65), "é"} {
		assert.ErrorIs(t, validateComponent(name), errInvalidComponent, name)
	}
}

func TestInvalidRequestsBypassCache(t *testing.T) {
	for name, spec := range map[string]Spec{
		"invalid component": {Component: "Bad", TTL: time.Hour},
		"zero TTL":          {Component: "test"},
		"negative TTL":      {Component: "test", TTL: -time.Second},
		"invalid key":       testSpec,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			ctx := f.ctx()
			key, wantSkipped := Key("k"), 2
			if name == "invalid key" {
				// An invalid key is a deliberate bypass, so it is not logged.
				key, wantSkipped = Key(""), 0
			}
			for range 2 {
				Put(ctx, f.s, spec, key, 1)
				_, ok := Get[int](ctx, f.s, spec, key)
				assert.False(t, ok)
				_, err := GetOrCompute(ctx, f.s, spec, key, func(context.Context) (int, error) { return 1, nil })
				require.NoError(t, err)
			}
			assert.False(t, exists(f.base))
			assert.Equal(t, 2, f.rec.outcomeCount(OutcomeMiss))
			assert.Equal(t, 2, f.rec.count("debug: [Local Cache] failed to store computed result"))
			assert.Equal(t, wantSkipped, f.rec.count("debug: [Local Cache] lookup skipped"))
		})
	}

	f := newFixture(t)
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("k"), make(chan int))
	assert.False(t, has[func()](ctx, f.s, testSpec, "k"))
	for range 2 {
		_, err := GetOrCompute(ctx, f.s, testSpec, Key("k"), func(context.Context) (chan int, error) { return nil, nil })
		require.NoError(t, err)
	}
	assert.Equal(t, 2, f.rec.outcomeCount(OutcomeMiss))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] put failed: typefp: type is not JSON-serializable"))

	// A value that fails to marshal is computed and returned, never stored.
	v, err := GetOrCompute(ctx, f.s, testSpec, Key("k"), func(context.Context) (failingMarshaler, error) {
		return failingMarshaler{}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, failingMarshaler{}, v)
	Put(ctx, f.s, testSpec, Key("k"), failingMarshaler{})
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] put failed: json: error calling MarshalJSON"))
	assert.False(t, exists(f.base))
}

func TestGetOrCompute(t *testing.T) {
	f := newFixture(t)
	ctx := f.ctx()
	compute := func(context.Context) (string, error) { return "value", nil }
	v, err := GetOrCompute(ctx, f.s, testSpec, Key("k"), compute)
	require.NoError(t, err)
	assert.Equal(t, "value", v)
	require.Len(t, f.rec.observed(), 1)
	assert.Equal(t, testSpec.Component, f.rec.observed()[0].Component)
	assert.Equal(t, OutcomeMiss, f.rec.observed()[0].Outcome)
	for _, msg := range []string{"using cache key: ", "cache miss, computing", "computed and stored result"} {
		assert.Equal(t, 1, f.rec.count("debug: [Local Cache] "+msg), msg)
	}
	v, err = GetOrCompute(ctx, f.s, testSpec, Key("k"), compute)
	require.NoError(t, err)
	assert.Equal(t, "value", v)
	assert.Equal(t, 1, f.rec.outcomeCount(OutcomeHit))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] cache hit"))

	// Compute errors are returned and never cached.
	boom := errors.New("boom")
	n, err := GetOrCompute(ctx, f.s, testSpec, Key("err"), func(context.Context) (int, error) { return 9, boom })
	require.ErrorIs(t, err, boom)
	assert.Zero(t, n)
	assert.Equal(t, 1, f.rec.outcomeCount(OutcomeComputeError))
	assert.Equal(t, 1, f.rec.outcomeCount(OutcomeMiss))
	assert.False(t, has[int](ctx, f.s, testSpec, "err"))

	// A context canceled during compute keeps the result out of the cache.
	cctx, cancel := context.WithCancel(ctx)
	n, err = GetOrCompute(cctx, f.s, testSpec, Key("canceled"), func(context.Context) (int, error) {
		cancel()
		return 5, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 5, n)
	assert.False(t, has[int](ctx, f.s, testSpec, "canceled"))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] failed to store computed result: context canceled"))

	// So does an entry over the read limit.
	long, err := GetOrCompute(ctx, f.open(withMaxReadBytes(64)), testSpec, Key("long"), func(context.Context) (string, error) {
		return strings.Repeat("x", 100), nil
	})
	require.NoError(t, err)
	assert.Len(t, long, 100)
	assert.False(t, has[string](ctx, f.s, testSpec, "long"))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] failed to store computed result: cache: size limit exceeded"))

	// An already canceled context calls nothing and stores nothing, enabled or not.
	for _, s := range []*Store{f.open(), f.openWithContext(disabledContext(ctx))} {
		_, err := GetOrCompute(cctx, s, testSpec, Key("new"), func(context.Context) (int, error) {
			t.Error("compute called")
			return 1, nil
		})
		require.ErrorIs(t, err, context.Canceled)
		Put(cctx, s, testSpec, Key("new"), 1)
		assert.False(t, has[int](cctx, s, testSpec, "new"))
	}
	assert.False(t, exists(entryPath[int](t, f.s, testSpec, "new")))
	assert.Zero(t, f.rec.count("debug: [Local Cache] lookup skipped"))

	// Calls with an already canceled context are not observed, and only misses
	// carry a compute duration.
	var outcomes []Outcome
	for _, ev := range f.rec.observed() {
		outcomes = append(outcomes, ev.Outcome)
		if ev.Outcome != OutcomeMiss {
			assert.Zero(t, ev.ComputeDuration, ev)
		}
	}
	assert.Equal(t, []Outcome{OutcomeMiss, OutcomeHit, OutcomeComputeError, OutcomeMiss, OutcomeMiss}, outcomes)
}

// --- envelope and freshness ---

func TestEnvelope(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.FixedZone("x", 3600))
	expires := created.Add(1500 * time.Millisecond)
	data, err := encodeEnvelope("comp", created, expires, json.RawMessage(`{"a": 1}`))
	require.NoError(t, err)
	assert.Contains(t, string(data), `"created_at":"2026-01-02T02:04:05.123456789Z"`)
	p, ok := parseEnvelope(data)
	require.True(t, ok)
	assert.Equal(t, envelope{V: 1, Component: "comp", CreatedAt: created.UTC(), ExpiresAt: expires.UTC(), Payload: json.RawMessage(`{"a":1}`)}, p)

	// The monotonic clock reading is stripped.
	now := time.Now()
	data, err = encodeEnvelope("comp", now, now.Add(time.Second), json.RawMessage(`null`))
	require.NoError(t, err)
	p, ok = parseEnvelope(data)
	assert.True(t, ok)
	assert.Equal(t, "null", string(p.Payload))
	assert.Equal(t, now.Round(0).UTC(), p.CreatedAt)

	for _, expires := range []time.Time{now.Add(-time.Second), now} {
		_, err := encodeEnvelope("comp", now, expires, json.RawMessage(`1`))
		assert.Error(t, err, expires)
	}
	for _, payload := range []string{``, `{`} {
		_, err := encodeEnvelope("comp", now, now.Add(time.Second), json.RawMessage(payload))
		assert.Error(t, err, payload)
	}

	c, e := `"2026-01-01T00:00:00Z"`, `"2026-01-01T01:00:00Z"`
	ts := `"created_at":` + c + `,"expires_at":` + e
	for _, data := range []string{
		`{"v":1,"component":"a",` + ts + `,"payload":1}`,
		`{"v":1,"component":"a",` + ts + `,"payload":null}`,
		`{"v":1,"component":"a",` + ts + `,"payload":1,"new":{"x":1}}`,
		// A later release may relax the component naming rule.
		`{"v":1,"component":"A B",` + ts + `,"payload":1}`,
	} {
		_, ok := parseEnvelope([]byte(data))
		assert.True(t, ok, data)
	}
	for _, data := range []string{
		`{"v":1,"component":"a",` + ts + `}`,
		`{"component":"a",` + ts + `,"payload":1}`,
		`{"v":1,"component":"",` + ts + `,"payload":1}`,
		`{"v":1,"component":"a","expires_at":` + e + `,"payload":1}`,
		`{"v":1,"component":"a","created_at":` + c + `,"payload":1}`,
		`{"v":1,"component":"a","created_at":"soon","expires_at":` + e + `,"payload":1}`,
		`{"v":1,"component":"a","created_at":` + e + `,"expires_at":` + e + `,"payload":1}`,
		`{"v":1,"component":"a","created_at":` + e + `,"expires_at":` + c + `,"payload":1}`,
		`{"v":"1","component":"a",` + ts + `,"payload":1}`,
		// Other formats live in their own directories; inside v1/ they are corrupt.
		`{"v":2,"component":"a",` + ts + `,"payload":1}`,
		`{"v":1,"component":"a"`, `[1]`, `null`, ``,
	} {
		_, ok := parseEnvelope([]byte(data))
		assert.False(t, ok, data)
	}
}

func TestCheckFresh(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fresh := func(created, expires, ttl time.Duration) bool {
		return checkFresh(now.Add(created), now.Add(expires), now, ttl, 5*time.Minute)
	}
	assert.True(t, fresh(-time.Minute, time.Hour, time.Hour))
	assert.False(t, fresh(-time.Hour, 0, time.Hour), "exactly expired")
	assert.False(t, fresh(-30*time.Minute, time.Hour, 10*time.Minute), "caller TTL caps the stored expiry")
	assert.True(t, fresh(-30*time.Minute, time.Minute, 24*time.Hour), "stored expiry caps the caller TTL")
	assert.False(t, fresh(0, 0, time.Hour), "created not before expires")
	assert.True(t, fresh(5*time.Minute, time.Hour, time.Hour), "future at the skew bound")
	assert.False(t, fresh(5*time.Minute+time.Nanosecond, time.Hour, time.Hour), "future beyond the skew")
}

func TestFreshnessThroughStore(t *testing.T) {
	f := newFixture(t, withSweepInterval(1000*time.Hour))
	ctx := f.ctx()
	fast := Spec{Component: "fast", TTL: 500 * time.Millisecond}
	Put(ctx, f.s, fast, Key("k"), "v")
	f.advance(499 * time.Millisecond)
	assert.True(t, has[string](ctx, f.s, fast, "k"))
	f.advance(time.Millisecond)
	assert.False(t, has[string](ctx, f.s, fast, "k"), "served at expiry")

	// Lowering a TTL takes effect immediately.
	Put(ctx, f.s, Spec{Component: "test", TTL: 24 * time.Hour}, Key("k"), "v")
	f.advance(15 * time.Minute)
	assert.False(t, has[string](ctx, f.s, Spec{Component: "test", TTL: 10 * time.Minute}, "k"))
	assert.True(t, has[string](ctx, f.s, testSpec, "k"))

	// Freshness comes from the envelope, never from the file's mtime.
	for _, mtime := range []time.Time{time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), f.now.Add(48 * time.Hour)} {
		chtimes(t, entryPath[string](t, f.s, testSpec, "k"), mtime)
		assert.True(t, has[string](ctx, f.s, testSpec, "k"))
	}

	// Entries from a clock running ahead are served only within maxClockSkew,
	// and swept only beyond maxSweepSkew.
	long := Spec{Component: "test", TTL: 90 * 24 * time.Hour}
	ahead := map[string]time.Duration{"3m": 3 * time.Minute, "10m": 10 * time.Minute, "60d": 60 * 24 * time.Hour}
	for key, d := range ahead {
		f.plant(entryPath[string](t, f.s, long, key), f.envelope(d, long.TTL, `"x"`))
	}
	assert.True(t, has[string](ctx, f.s, long, "3m"))
	assert.False(t, has[string](ctx, f.s, long, "10m"))
	assert.False(t, has[string](ctx, f.s, long, "60d"))
	sweep(ctx, f.s)
	for key := range ahead {
		assert.Equal(t, key != "60d", exists(entryPath[string](t, f.s, long, key)), key)
	}

	// A 60-day entry survives backward NTP steps within the skew allowance.
	runs := Spec{Component: "air-list-runs", TTL: 60 * 24 * time.Hour}
	Put(ctx, f.s, runs, Key("run"), "v")
	path := entryPath[string](t, f.s, runs, "run")
	for _, step := range []time.Duration{-2 * time.Minute, 30*24*time.Hour - 2*time.Minute} {
		f.advance(step)
		assert.True(t, has[string](ctx, f.s, runs, "run"))
		sweep(ctx, f.s)
		assert.True(t, exists(path))
	}
	f.advance(30*24*time.Hour + 4*time.Minute)
	assert.False(t, has[string](ctx, f.s, runs, "run"))
	sweep(ctx, f.s)
	assert.False(t, exists(path))
}

func TestComponentMismatchIsMiss(t *testing.T) {
	f := newFixture(t)
	ctx := f.ctx()
	alpha, beta := Spec{Component: "alpha", TTL: time.Hour}, Spec{Component: "beta", TTL: time.Hour}
	Put(ctx, f.s, alpha, Key("k"), 1)
	assert.False(t, has[int](ctx, f.s, beta, "k"))
	data, err := os.ReadFile(entryPath[int](t, f.s, alpha, "k"))
	require.NoError(t, err)
	f.plant(entryPath[int](t, f.s, beta, "k"), data)
	assert.False(t, has[int](ctx, f.s, beta, "k"), "envelope with a foreign component served")
}

// --- disk state and confinement ---

func TestReadsNeverWrite(t *testing.T) {
	f := newFixture(t, withSweepInterval(0))
	ctx := f.ctx()
	assert.False(t, has[int](ctx, f.s, testSpec, "k"))
	sweep(ctx, f.s)
	assert.False(t, exists(f.base))
	require.NoError(t, os.MkdirAll(f.storeDir(), 0o700))
	assert.False(t, has[int](ctx, f.s, testSpec, "k"))
	sweep(ctx, f.s)
	assert.Empty(t, dirNames(t, f.storeDir()))

	// Nor does Get delete expired or corrupt entries inline.
	reader := f.open(withSweepInterval(1000 * time.Hour))
	Put(ctx, reader, testSpec, Key("k"), 1)
	f.advance(2 * time.Hour)
	assert.False(t, has[int](ctx, reader, testSpec, "k"))
	path := f.plant(entryPath[int](t, f.s, testSpec, "k"), []byte("corrupt"))
	assert.False(t, has[int](ctx, reader, testSpec, "k"))
	assert.True(t, exists(path))
}

// TestStoreConcurrentAccess shares one Store between goroutines that read,
// write, sweep on every operation, and close the root under each other, so
// -race covers the root handle and sweep bookkeeping.
func TestStoreConcurrentAccess(t *testing.T) {
	f := newFixture(t, withSweepInterval(0), withMaxSweepEntries(4))
	ctx := f.ctx()
	const goroutines, keys = 8, 5
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			for i := range 200 {
				key := "k" + strconv.Itoa((g+i)%keys)
				want := "v-" + key
				switch i % 4 {
				case 0:
					Put(ctx, f.s, testSpec, Key(key), want)
				case 1:
					if v, ok := Get[string](ctx, f.s, testSpec, Key(key)); ok {
						assert.Equal(t, want, v)
					}
				case 2:
					v, err := GetOrCompute(ctx, f.s, testSpec, Key(key), func(context.Context) (string, error) { return want, nil })
					assert.NoError(t, err)
					assert.Equal(t, want, v)
				default:
					sweep(ctx, f.s)
				}
			}
		})
	}
	wg.Wait()
	assert.Zero(t, f.rec.count("warn:"))
	assert.False(t, f.s.initFailed)
	assert.Positive(t, f.rec.outcomeCount(OutcomeHit))
	for k := range keys {
		key := "k" + strconv.Itoa(k)
		Put(ctx, f.s, testSpec, Key(key), "final")
		v, _ := Get[string](ctx, f.s, testSpec, Key(key))
		assert.Equal(t, "final", v, key)
	}
}

func TestStoreRemovedBetweenOperations(t *testing.T) {
	f := newFixture(t, withSweepInterval(0))
	ctx := f.ctx()
	// A store holds no handle between operations, so `cache clear` can remove
	// it, on Windows too. Reads don't recreate it; the next Put does.
	Put(ctx, f.s, testSpec, Key("a"), 1)
	removeAll(t, f.storeDir())
	assert.False(t, has[int](ctx, f.s, testSpec, "a"))
	assert.False(t, exists(f.storeDir()))
	Put(ctx, f.s, testSpec, Key("b"), 2)
	assert.True(t, has[int](ctx, f.s, testSpec, "b"))

	// The next operation reads, and sweeps, a store that another process
	// recreated.
	removeAll(t, f.base)
	Put(ctx, f.open(), testSpec, Key("b"), 3)
	v, _ := Get[int](ctx, f.s, testSpec, Key("b"))
	assert.Equal(t, 3, v)
	corrupt := f.plant(filepath.Join(f.formatDir(), "corrupt.json"), []byte("x"))
	has[int](ctx, f.s, testSpec, "b")
	assert.False(t, exists(corrupt))
}

func TestUnusableStoreDir(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, f *fixture){
		"regular file": func(t *testing.T, f *fixture) { f.plant(f.storeDir(), nil) },
		"base regular file": func(t *testing.T, f *fixture) {
			removeAll(t, f.base)
			f.plant(f.base, nil)
		},
		"symlink": func(t *testing.T, f *fixture) { require.NoError(t, os.Symlink(t.TempDir(), f.storeDir())) },
		"dangling base symlink": func(t *testing.T, f *fixture) {
			removeAll(t, f.base)
			require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "missing"), f.base))
		},
		"read-only base": func(t *testing.T, f *fixture) {
			if os.Geteuid() == 0 {
				t.Skip("root ignores directory permissions")
			}
			require.NoError(t, os.Chmod(f.base, 0o500))
			t.Cleanup(func() { _ = os.Chmod(f.base, 0o700) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(name, "symlink") || strings.Contains(name, "read-only") {
				skipOnWindows(t)
			}
			f := newFixture(t)
			ctx := f.ctx()
			legacy := f.plant(filepath.Join(f.base, "1.31.0", "user", "a.json"), nil)
			setup(t, f)
			for range 2 {
				Put(ctx, f.s, testSpec, Key("k"), 1)
				assert.False(t, has[int](ctx, f.s, testSpec, "k"))
			}
			// The failure is remembered rather than retried on every operation,
			// and another store on the same directory only logs at debug level.
			Put(ctx, f.open(), testSpec, Key("k"), 1)
			assert.Equal(t, 1, f.rec.count("warn: [Local Cache] cache disabled"))
			assert.Equal(t, 1, f.rec.count("debug: [Local Cache] cache disabled"))
			assert.True(t, f.s.initFailed)
			assert.False(t, exists(f.formatDir()))
			if exists(filepath.Dir(legacy)) {
				assert.True(t, exists(legacy), "base directory touched")
			}
		})
	}
	// A default root that cannot be used is reported at debug level only.
	setUserCacheHome(t, t.TempDir())
	rec := &recorder{}
	ctx := rec.context(env.Set(env.Set(t.Context(), envEnabled, "true"), envDir, ""))
	base, err := BaseDir(ctx)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(base, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(base, storeDirName), nil, 0o600))
	s := Open(ctx)
	Put(ctx, s, testSpec, Key("k"), 1)
	assert.Zero(t, rec.count("warn:"))
	assert.Equal(t, 1, rec.count("debug: [Local Cache] cache disabled"))
}

func TestUnusableFormatDir(t *testing.T) {
	for _, symlink := range []bool{false, true} {
		t.Run("symlink="+strconv.FormatBool(symlink), func(t *testing.T) {
			if symlink {
				skipOnWindows(t)
			}
			f := newFixture(t, withSweepInterval(0))
			ctx := f.ctx()
			Put(ctx, f.s, testSpec, Key("k"), 1)
			removeAll(t, f.formatDir())
			target := t.TempDir()
			if symlink {
				require.NoError(t, os.Symlink(target, f.formatDir()))
			} else {
				f.plant(f.formatDir(), nil)
			}
			assert.False(t, has[int](ctx, f.s, testSpec, "k"))
			Put(ctx, f.s, testSpec, Key("k"), 1)
			assert.Equal(t, 1, f.rec.count("debug: [Local Cache] lookup failed"))
			assert.Equal(t, 1, f.rec.count("debug: [Local Cache] put failed"))
			assert.Equal(t, 2, f.rec.count("debug: [Local Cache] sweep skipped"))
			assert.Empty(t, dirNames(t, target))
		})
	}
}

func TestEntryConfinement(t *testing.T) {
	f := newFixture(t, withSweepInterval(1000*time.Hour))
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("k"), 1)
	path := entryPath[int](t, f.s, testSpec, "k")

	// A directory at an entry's path is never read, replaced, or swept.
	require.NoError(t, os.Remove(path))
	f.plant(filepath.Join(path, "child"), nil)
	assert.False(t, has[int](ctx, f.s, testSpec, "k"))
	Put(ctx, f.s, testSpec, Key("k"), 2)
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] lookup failed: cache: not a regular file"))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] put failed"))
	sweep(ctx, f.s)
	assert.True(t, exists(filepath.Join(path, "child")))
	assert.Len(t, dirNames(t, f.formatDir()), 1, "the failed write removed its temp file")

	if runtime.GOOS == "windows" {
		return
	}
	// Symlinked entries are refused even when they point inside the store.
	outside := f.plant(filepath.Join(t.TempDir(), "outside.json"), f.envelope(0, time.Hour, `2`))
	f.plant(filepath.Join(f.formatDir(), "inside.json"), f.envelope(0, time.Hour, `3`))
	for _, target := range []string{outside, "inside.json"} {
		removeAll(t, path)
		require.NoError(t, os.Symlink(target, path))
		assert.False(t, has[int](ctx, f.s, testSpec, "k"), target)
	}
	f.advance(48 * time.Hour)
	sweep(ctx, f.s)
	assert.True(t, exists(path))
	assert.True(t, exists(outside))
}

func TestOversizedEntries(t *testing.T) {
	f := newFixture(t, withMaxReadBytes(256), withSweepInterval(1000*time.Hour))
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("ok"), "short")
	Put(ctx, f.s, testSpec, Key("big"), strings.Repeat("x", 256))
	assert.True(t, has[string](ctx, f.s, testSpec, "ok"))
	assert.False(t, has[string](ctx, f.s, testSpec, "big"))
	assert.Len(t, committedEntries(t, f.formatDir()), 1)
	path := f.plant(entryPath[string](t, f.s, testSpec, "ok"), f.envelope(0, time.Hour, `"`+strings.Repeat("x", 300)+`"`))
	assert.False(t, has[string](ctx, f.s, testSpec, "ok"))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] lookup failed: cache: size limit exceeded"))
	sweep(ctx, f.s)
	assert.False(t, exists(path))
}

func TestPermissionErrors(t *testing.T) {
	skipOnWindows(t)
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not restrict root")
	}
	f := newFixture(t, withSweepInterval(0))
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("k"), 1)
	path := entryPath[int](t, f.s, testSpec, "k")

	// An unreadable entry is a logged miss, and the sweep leaves it.
	chmod(t, path, 0)
	assert.False(t, has[int](ctx, f.s, testSpec, "k"))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] lookup failed"))
	assert.True(t, exists(path))
	chmod(t, path, 0o600)

	// A read-only v1/ fails writes and persisting the sweep state.
	chmod(t, f.formatDir(), 0o500)
	Put(ctx, f.s, testSpec, Key("k"), 2)
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] put failed"))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] sweep failed to persist state"))

	// An unlistable v1/ fails the sweep.
	chmod(t, f.formatDir(), 0)
	sweep(ctx, f.s)
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] sweep failed to list entries"))
	chmod(t, f.formatDir(), 0o700)

	// An unopenable store directory disables a fresh store.
	chmod(t, f.storeDir(), 0)
	Put(ctx, f.open(), testSpec, Key("k"), 3)
	assert.Equal(t, 1, f.rec.count("warn: [Local Cache] cache disabled"))
	chmod(t, f.storeDir(), 0o700)
}

// --- sweep ---

func TestSweepClassification(t *testing.T) {
	f := newFixture(t, withSweepInterval(1000*time.Hour))
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("live"), 1)
	in := func(name string) string { return filepath.Join(f.formatDir(), name) }
	v2 := fmt.Sprintf(`{"v":2,"component":"a","created_at":%q,"expires_at":%q,"payload":1}`,
		f.now.Add(-time.Hour).Format(time.RFC3339), f.now.Add(time.Hour).Format(time.RFC3339))
	kept := map[string][]byte{
		"fresh.json":       f.envelope(-time.Minute, time.Hour, `1`),
		"null.json":        f.envelope(-time.Minute, time.Hour, `null`),
		"near-future.json": f.envelope(23*time.Hour, time.Hour, `1`),
		"unrelated.txt":    nil,
		"noprefix.tmp":     nil,
	}
	removed := map[string][]byte{
		"expired.json":    f.envelope(-2*time.Hour, time.Hour, `1`),
		"expired-at.json": f.envelope(-time.Hour, time.Hour, `1`),
		"far-future.json": f.envelope(25*time.Hour, time.Hour, `1`),
		"corrupt.json":    []byte("{not json"),
		"empty.json":      nil,
		"v2.json":         []byte(v2),
	}
	for name, data := range kept {
		f.plant(in(name), data)
	}
	for name, data := range removed {
		f.plant(in(name), data)
	}
	temps := map[string]time.Duration{".young.tmp": -time.Minute, ".future.tmp": time.Hour, ".aged.tmp": -11 * time.Minute, ".grace.tmp": -10 * time.Minute}
	for name, age := range temps {
		chtimes(t, f.plant(in(name), nil), f.now.Add(age))
	}
	require.NoError(t, os.Mkdir(in("subdir.json"), 0o700))
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Symlink("expired.json", in("link.json")))
		kept["link.json"] = nil
	}

	sweep(ctx, f.s)
	for name := range kept {
		assert.True(t, exists(in(name)), name)
	}
	for name := range removed {
		assert.False(t, exists(in(name)), name)
	}
	for name, age := range temps {
		assert.Equal(t, age > -10*time.Minute, exists(in(name)), name)
	}
	assert.True(t, exists(in("subdir.json")))
	assert.True(t, has[int](ctx, f.s, testSpec, "live"))
}

func TestSweepCursor(t *testing.T) {
	f := newFixture(t, withSweepInterval(1000*time.Hour), withMaxSweepEntries(2))
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("k"), 1)
	for _, name := range []string{"b.txt", "c.txt", "d.txt", "e.txt"} {
		f.plant(filepath.Join(f.formatDir(), name), nil)
	}
	names := dirNames(t, f.formatDir())
	require.Len(t, names, 5)

	// Chunks of two end after names[1] and names[3], the third completes the
	// pass, and the next pass starts over.
	for _, want := range []string{names[1], names[3], "", names[1]} {
		sweep(ctx, f.s)
		assert.Equal(t, sweepState{LastRun: f.now, Cursor: want}, f.readSweepState())
	}
	// A cursor past the last name wraps around.
	data, err := json.Marshal(sweepState{LastRun: f.now, Cursor: "zzzz"})
	require.NoError(t, err)
	f.plant(f.sweepFile(), data)
	sweep(ctx, f.s)
	assert.Equal(t, names[1], f.readSweepState().Cursor)

	// A canceled sweep removes nothing and keeps its cursor.
	corrupt := f.plant(filepath.Join(f.formatDir(), "c.json"), []byte("x"))
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	root, ok := f.s.openRoot(ctx, false)
	require.True(t, ok)
	defer root.Close()
	f.s.maybeSweep(cctx, root)
	f.s.sweepChunk(cctx, root, "b.txt")
	assert.True(t, exists(corrupt))
	assert.Equal(t, "b.txt", f.readSweepState().Cursor)
}

func TestSweepThrottle(t *testing.T) {
	f := newFixture(t) // default one-hour interval
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("k"), 1) // the first operation sweeps
	require.Equal(t, f.now, f.readSweepState().LastRun)
	corrupt := filepath.Join(f.formatDir(), "corrupt.json")
	f.plant(corrupt, []byte("x"))

	f.advance(30 * time.Minute)
	has[int](ctx, f.s, testSpec, "k")
	fresh := f.open()
	has[int](ctx, fresh, testSpec, "k") // reads .sweep and backs off
	assert.Equal(t, f.now.Add(30*time.Minute), fresh.nextSweepCheck)
	assert.True(t, exists(corrupt))
	f.advance(31 * time.Minute)
	has[int](ctx, f.s, testSpec, "k")
	assert.False(t, exists(corrupt))

	// A backward clock step beyond the interval does not postpone sweeping.
	f.plant(corrupt, []byte("x"))
	f.advance(-2 * time.Hour)
	has[int](ctx, f.s, testSpec, "k")
	assert.False(t, exists(corrupt))
	assert.Equal(t, f.now, f.readSweepState().LastRun)

	// A peer whose clock runs ahead within the skew allowance just swept: the
	// next check is clamped to one interval from now.
	data, err := json.Marshal(sweepState{LastRun: f.now.Add(2 * time.Minute)})
	require.NoError(t, err)
	f.plant(f.sweepFile(), data)
	fresh = f.open()
	has[int](ctx, fresh, testSpec, "k")
	assert.Equal(t, f.now.Add(time.Hour), fresh.nextSweepCheck)
}

func TestSweepRecoversFromBadState(t *testing.T) {
	for _, state := range []string{
		`{"last_run":"2027-03-01T12:00:00Z"}`,
		`{"last_run":"0001-01-01T00:00:00Z","cursor":"x"}`,
		`{"last_run":"soon"}`,
		`{{`,
	} {
		f := newFixture(t)
		ctx := f.ctx()
		Put(ctx, f.s, testSpec, Key("k"), 1)
		f.plant(f.sweepFile(), []byte(state))
		corrupt := f.plant(filepath.Join(f.formatDir(), "corrupt.json"), []byte("x"))
		has[int](ctx, f.open(), testSpec, "k")
		assert.False(t, exists(corrupt), state)
		assert.Equal(t, f.now, f.readSweepState().LastRun, state)
	}

	// A .sweep that cannot be replaced still lets the sweep run.
	f := newFixture(t, withSweepInterval(0))
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("k"), 1)
	require.NoError(t, os.Remove(f.sweepFile()))
	f.plant(filepath.Join(f.sweepFile(), "child"), nil)
	corrupt := f.plant(filepath.Join(f.formatDir(), "corrupt.json"), []byte("x"))
	has[int](ctx, f.s, testSpec, "k")
	assert.False(t, exists(corrupt))
	assert.Equal(t, 1, f.rec.count("debug: [Local Cache] sweep failed to persist state"))
}

// hookErrContext runs onErr the first time Err() is called, letting a test
// remove v1/ deterministically mid-sweep without adding production hooks.
type hookErrContext struct {
	context.Context
	onErr func()
	fired bool
}

func (h *hookErrContext) Err() error {
	if !h.fired {
		h.fired = true
		h.onErr()
	}
	return h.Context.Err()
}

func TestSweepDoesNotRecreateRemovedFormatDir(t *testing.T) {
	f := newFixture(t, withSweepInterval(0))
	ctx := f.ctx()
	Put(ctx, f.s, testSpec, Key("k"), 1)
	require.NoError(t, os.Remove(f.sweepFile()))

	// Remove v1/ right inside sweepChunk's entry loop, before .sweep is written.
	// Persisting .sweep must fail cleanly instead of recreating v1/.
	hctx := &hookErrContext{
		Context: ctx,
		onErr:   func() { removeAll(t, f.formatDir()) },
	}
	sweep(hctx, f.s)
	assert.False(t, exists(f.formatDir()), "sweep must not recreate v1/ when persisting .sweep")
	assert.False(t, exists(f.sweepFile()))
}

func TestTransientOpenErrors(t *testing.T) {
	// Transient concurrent RemoveAll/recreate errors must not latch initFailed;
	// permanent errors (symlinks, permissions, dangling parent) must latch.
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil",
		},
		{
			name: "not exist",
			err:  fs.ErrNotExist,
			want: true,
		},
		{
			name: "wrapped not exist",
			err:  fmt.Errorf("open: %w", fs.ErrNotExist),
			want: true,
		},
		{
			name: "replaced inode",
			err:  errChanged,
			want: true,
		},
		{
			name: "wrapped replaced inode",
			err:  fmt.Errorf("store: %w", errChanged),
			want: true,
		},
		{
			name: "symlink",
			err:  errSymlink,
		},
		{
			name: "permission",
			err:  fs.ErrPermission,
		},
		{
			name: "dangling exist",
			err:  fs.ErrExist,
		},
	} {
		assert.Equal(t, tc.want, isTransientOpenErr(tc.err), tc.name)
	}

	// Passing a stale FileInfo from another directory makes openRealDirRoot
	// return errChanged, verifying the SameFile guard itself.
	dirA, dirB := t.TempDir(), t.TempDir()
	infoA, err := os.Lstat(dirA)
	require.NoError(t, err)
	_, err = openRealDirRoot(dirB, infoA)
	require.ErrorIs(t, err, errChanged)
}

func TestParentAllowsMkdir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	linkToDir := filepath.Join(dir, "link-to-dir")
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(dir, linkToDir); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing"), dangling))

	assert.True(t, parentAllowsMkdir(dir))
	assert.True(t, parentAllowsMkdir(linkToDir), "a symlink to a directory is a usable parent")
	assert.True(t, parentAllowsMkdir(filepath.Join(dir, "missing")), "a removed parent is part of the race")
	assert.False(t, parentAllowsMkdir(file))
	assert.False(t, parentAllowsMkdir(dangling))

	// A store under a regular file is a permanent error on every platform.
	_, err := openStoreRoot(filepath.Join(file, storeDirName), true)
	require.Error(t, err)
	assert.False(t, isTransientOpenErr(err))
}
