package cache

// Interoperability tests check the store against the legacy file cache, other
// releases of this package, and a future format sharing the same directories,
// and run real OS processes against one cache directory.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// legacyCLI replicates the file cache of earlier releases (libs/cache): entries
// live at <base>/<version>/<component>/<sha256(json(fingerprint))>.json, expire
// by mtime, and opening a component removes its *.tmp and expired *.json files.
type legacyCLI struct {
	base    string
	version string
}

func (l legacyCLI) path(fp string) string {
	sum := sha256.Sum256([]byte(strconv.Quote(fp)))
	return filepath.Join(l.base, l.version, "user", hex.EncodeToString(sum[:])+".json")
}

func (l legacyCLI) put(fp string, data []byte) error {
	dir := filepath.Dir(l.path(fp))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		info, err := e.Info()
		if ext := filepath.Ext(e.Name()); err == nil && (ext == ".tmp" || (ext == ".json" && time.Since(info.ModTime()) > time.Hour)) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	if err := os.WriteFile(l.path(fp)+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(l.path(fp)+".tmp", l.path(fp))
}

func TestInterop_LegacyCoexistenceAndClear(t *testing.T) {
	f := newFixture(t, withSweepInterval(0))
	ctx := f.ctx()
	legacy := []legacyCLI{{base: f.base, version: "0.283.0"}, {base: f.base, version: "1.31.0"}}
	spec := Spec{Component: "user", TTL: 30 * time.Minute}
	for i := range 40 {
		fp := "h" + strconv.Itoa(i%4)
		for _, l := range legacy {
			data := fmt.Appendf(nil, `{"v":%q,"i":%d}`, l.version, i)
			require.NoError(t, l.put(fp, data))
			got, err := os.ReadFile(l.path(fp))
			require.NoError(t, err)
			require.Equal(t, data, got)
		}
		Put(ctx, f.s, spec, Key(fp), i)
		v, _ := Get[int](ctx, f.s, spec, Key(fp))
		require.Equal(t, i, v)
		sweep(ctx, f.s)
	}

	// Neither side reads or removes the other's entries.
	assert.False(t, has[json.RawMessage](ctx, f.s, spec, `"h0"`))
	for _, l := range legacy {
		assert.Len(t, dirNames(t, filepath.Dir(l.path(""))), 4)
	}
	assert.Len(t, committedEntries(t, f.formatDir()), 4)

	// External RemoveAll (`databricks cache clear`) wipes both caches and live
	// stores recover cleanly on the next Put.
	removeAll(t, f.base)
	assert.False(t, exists(f.base))

	// Both keep working afterwards.
	Put(ctx, f.s, spec, Key("after"), 1)
	assert.True(t, has[int](ctx, f.open(), spec, "after"))
	require.NoError(t, legacy[1].put("after", []byte("x")))
}

// --- cross-release type stability ---

type relInner struct {
	Name string `json:"name"`
}

type relBase struct {
	ID    string   `json:"id"`
	Count int      `json:"count"`
	Inner relInner `json:"inner"`
}

// relNextRelease has relBase's JSON shape under another Go name.
type relNextRelease relBase

type relAdded struct {
	ID    string   `json:"id"`
	Count int      `json:"count"`
	Inner relInner `json:"inner"`
	Extra string   `json:"extra"`
}

type relRenamedTag struct {
	ID    string   `json:"identifier"`
	Count int      `json:"count"`
	Inner relInner `json:"inner"`
}

type relOpaque struct {
	ID    string         `json:"id"`
	Attrs map[string]any `json:"attrs"`
}

var crossReleaseSpec = Spec{Component: "user", TTL: 24 * time.Hour}

func openReleases(f *fixture) (r132, r133 *Store) {
	return f.open(withReleaseID("1.32.0")), f.open(withReleaseID("1.33.0"))
}

// assertReleasesIsolated checks that a schema change between releases misses
// instead of misreading, and that both releases then keep hitting their own entry.
func assertReleasesIsolated[Old, New any](t *testing.T, oldV Old, newV New) {
	f := newFixture(t)
	ctx := f.ctx()
	r132, r133 := openReleases(f)
	Put(ctx, r132, crossReleaseSpec, Key("k"), oldV)
	require.False(t, has[New](ctx, r133, crossReleaseSpec, "k"), "next release read an incompatible entry")
	Put(ctx, r133, crossReleaseSpec, Key("k"), newV)
	for range 3 {
		gotOld, _ := Get[Old](ctx, r132, crossReleaseSpec, Key("k"))
		assert.Equal(t, oldV, gotOld)
		gotNew, _ := Get[New](ctx, r133, crossReleaseSpec, Key("k"))
		assert.Equal(t, newV, gotNew)
	}
	assert.Len(t, committedEntries(t, f.formatDir()), 2)
}

func TestInterop_CrossReleaseTypeStability(t *testing.T) {
	old := relBase{ID: "x", Count: 3, Inner: relInner{Name: "n"}}
	t.Run("unchanged type hits", func(t *testing.T) {
		f := newFixture(t)
		r132, r133 := openReleases(f)
		Put(f.ctx(), r132, crossReleaseSpec, Key("k"), old)
		v, ok := Get[relNextRelease](f.ctx(), r133, crossReleaseSpec, Key("k"))
		assert.True(t, ok)
		assert.Equal(t, relNextRelease(old), v)
	})
	t.Run("field added", func(t *testing.T) {
		assertReleasesIsolated(t, old, relAdded{ID: "x", Count: 3, Inner: old.Inner, Extra: "e"})
	})
	t.Run("tag renamed", func(t *testing.T) { assertReleasesIsolated(t, old, relRenamedTag(old)) })

	t.Run("spec version separates semantics", func(t *testing.T) {
		f := newFixture(t)
		ctx := f.ctx()
		r132, r133 := openReleases(f)
		v1 := Spec{Component: "user", TTL: time.Hour, Version: "1"}
		v2 := Spec{Component: "user", TTL: time.Hour, Version: "2"}
		Put(ctx, r132, v1, Key("k"), "semantics-1")
		require.False(t, has[string](ctx, r133, v2, "k"))
		Put(ctx, r133, v2, Key("k"), "semantics-2")
		got1, _ := Get[string](ctx, r132, v1, Key("k"))
		got2, _ := Get[string](ctx, r133, v2, Key("k"))
		assert.Equal(t, "semantics-1", got1)
		assert.Equal(t, "semantics-2", got2)
	})

	t.Run("opaque types are isolated by release unless versioned", func(t *testing.T) {
		f := newFixture(t)
		ctx := f.ctx()
		r132, r133 := openReleases(f)
		opaque := relOpaque{ID: "x", Attrs: map[string]any{"color": "blue"}}
		versioned := Spec{Component: "user", TTL: time.Hour, Version: "1"}
		Put(ctx, r132, crossReleaseSpec, Key("o"), opaque)
		Put(ctx, r132, versioned, Key("o"), opaque)
		v, _ := Get[relOpaque](ctx, f.open(withReleaseID("1.32.0")), crossReleaseSpec, Key("o"))
		assert.Equal(t, opaque, v)
		assert.False(t, has[relOpaque](ctx, r133, crossReleaseSpec, "o"))
		v, _ = Get[relOpaque](ctx, r133, versioned, Key("o"))
		assert.Equal(t, opaque, v)
	})

	t.Run("tightened TTL misses immediately", func(t *testing.T) {
		f := newFixture(t)
		ctx := f.ctx()
		r132, r133 := openReleases(f)
		spec24h := Spec{Component: "update-check", TTL: 24 * time.Hour}
		spec1h := Spec{Component: "update-check", TTL: time.Hour}
		Put(ctx, r132, spec24h, Key("k"), "from-1.32")
		f.advance(2 * time.Hour)
		assert.True(t, has[string](ctx, r132, spec24h, "k"))
		assert.False(t, has[string](ctx, r133, spec1h, "k"))
		// The stored expiry also binds a reader with a longer TTL.
		Put(ctx, r133, spec1h, Key("k"), "from-1.33")
		v, _ := Get[string](ctx, r132, spec24h, Key("k"))
		assert.Equal(t, "from-1.33", v)
		f.advance(time.Hour)
		assert.False(t, has[string](ctx, r132, spec24h, "k"))
	})
}

// --- forward compatibility ---

// futureSweepV1 models how a future release retires v1/: it trusts only the
// frozen expires_at field of each entry and removes the directory once empty.
func futureSweepV1(t *testing.T, storeDir string, now time.Time) (removed int, retired bool) {
	dir := filepath.Join(storeDir, formatDirName)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(p)
		require.NoError(t, err)
		var hdr struct {
			ExpiresAt time.Time `json:"expires_at"`
		}
		if json.Unmarshal(data, &hdr) == nil && !now.Before(hdr.ExpiresAt) && os.Remove(p) == nil {
			removed++
		}
	}
	return removed, os.Remove(dir) == nil
}

func TestInterop_FutureFormatDir(t *testing.T) {
	f := newFixture(t)
	ctx := f.ctx()
	spec := Spec{Component: "user", TTL: time.Hour}
	for i := range 3 {
		Put(ctx, f.s, spec, Key(strconv.Itoa(i)), i)
	}

	// The future release keeps its own epoch directory, with names and
	// contents that would look removable to a v1 sweeper.
	v2Dir := filepath.Join(f.storeDir(), "v2")
	v2Files := map[string][]byte{
		"0123abcd.bin":        {0xde, 0xad},
		".inflight.tmp":       []byte("partial"),
		"expired.json":        f.envelope(-48*time.Hour, time.Hour, `1`),
		"index/segment-0.idx": []byte("index"),
	}
	ancient := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, data := range v2Files {
		chtimes(t, f.plant(filepath.Join(v2Dir, name), data), ancient)
	}
	assertV2Untouched := func() {
		for name, data := range v2Files {
			got, err := os.ReadFile(filepath.Join(v2Dir, name))
			require.NoError(t, err)
			assert.Equal(t, data, got, name)
			info, err := os.Stat(filepath.Join(v2Dir, name))
			require.NoError(t, err)
			assert.True(t, info.ModTime().Equal(ancient), name)
		}
	}
	f.advance(2 * time.Hour)
	sweep(ctx, f.s)
	assert.Empty(t, committedEntries(t, f.formatDir()), "v1 sweep left expired entries")
	assertV2Untouched()

	// A future sweeper reclaims expired v1 entries and then retires v1/.
	f.advance(-2 * time.Hour)
	for i := range 3 {
		Put(ctx, f.s, spec, Key(strconv.Itoa(i)), i)
	}
	removed, retired := futureSweepV1(t, f.storeDir(), f.now)
	assert.Zero(t, removed)
	assert.False(t, retired)
	f.advance(30 * time.Minute)
	Put(ctx, f.s, spec, Key("late"), 99)
	f.advance(31 * time.Minute)
	removed, retired = futureSweepV1(t, f.storeDir(), f.now)
	assert.Equal(t, 3, removed)
	assert.False(t, retired)
	assert.True(t, has[int](ctx, f.s, spec, "late"), "fresh v1 entry reclaimed")
	f.advance(30 * time.Minute)
	removed, retired = futureSweepV1(t, f.storeDir(), f.now)
	assert.Equal(t, 1, removed)
	assert.True(t, retired)
	assert.False(t, exists(f.formatDir()))

	// An old binary that runs again recreates v1/ cleanly.
	assert.False(t, has[int](ctx, f.s, spec, "late"))
	Put(ctx, f.s, spec, Key("again"), 1)
	assert.True(t, has[int](ctx, f.s, spec, "again"))
	assertV2Untouched()
}

// --- real OS multi-process stress ---

// The parent passes the base directory to workers through
// DATABRICKS_CACHE_DIR, the way users configure it.
const (
	stressWorkerEnv    = "CACHE_TEST_WORKER"
	stressIDEnv        = "CACHE_TEST_WORKER_ID"
	stressDurationEnv  = "CACHE_TEST_DURATION"
	stressReportPrefix = "CACHE_WORKER_REPORT "
)

// stressValue and stressAltValue are self-checking payloads with distinct
// schemas: the checksum covers the slot, key, writer, and sequence, so a torn,
// misplaced, or cross-type read cannot verify.
type stressValue struct {
	Key      string `json:"key"`
	PID      int    `json:"writer_pid"`
	Seq      int64  `json:"seq"`
	Checksum string `json:"checksum"`
}

type stressAltValue struct {
	Key      string `json:"k"`
	PID      int    `json:"pid"`
	Seq      int64  `json:"n"`
	Checksum string `json:"sum"`
}

func newStressValue(tag, key string, pid int, seq int64) stressValue {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d\x00%d", tag, key, pid, seq))
	return stressValue{Key: key, PID: pid, Seq: seq, Checksum: hex.EncodeToString(sum[:])}
}

func verifyStressValue(tag, key string, v stressValue) error {
	if v != newStressValue(tag, key, v.PID, v.Seq) {
		return fmt.Errorf("%s/%s: bad value %+v", tag, key, v)
	}
	return nil
}

// stressSlot runs a Get (op 0), Put (op 1), or GetOrCompute (op 2) on one
// payload type and reports whether it read a value from the cache.
type stressSlot func(ctx context.Context, s *Store, op int, key string, pid int, seq int64) (hit bool, err error)

func newStressSlot[T stressValue | stressAltValue](tag string) stressSlot {
	spec := Spec{Component: strings.Split(tag, "/")[0], TTL: time.Hour}
	verify := func(key string, v T) error { return verifyStressValue(tag, key, stressValue(v)) }
	return func(ctx context.Context, s *Store, op int, key string, pid int, seq int64) (bool, error) {
		value := T(newStressValue(tag, key, pid, seq))
		switch op {
		case 0:
			v, ok := Get[T](ctx, s, spec, Key(key))
			if !ok {
				return false, nil
			}
			return true, verify(key, v)
		case 1:
			Put(ctx, s, spec, Key(key), value)
			return false, nil
		default:
			computed := false
			v, err := GetOrCompute(ctx, s, spec, Key(key), func(context.Context) (T, error) {
				computed = true
				return value, nil
			})
			if err == nil {
				err = verify(key, v)
			}
			return !computed, err
		}
	}
}

var stressSlots = []stressSlot{
	newStressSlot[stressValue]("stress-a/value"),
	newStressSlot[stressAltValue]("stress-a/alt"),
	newStressSlot[stressValue]("stress-b/value"),
}

type stressReport struct {
	PID, Ops, Hits, Files int
	Failures              []string
}

func (r *stressReport) fail(format string, args ...any) {
	if len(r.Failures) < 20 {
		r.Failures = append(r.Failures, fmt.Sprintf(format, args...))
	}
}

// scanStressEntries checks that every committed entry file is a complete,
// valid envelope whose payload verifies. Writers install entries by rename,
// so a torn file is a real bug.
func scanStressEntries(base string, rep *stressReport) {
	dir := filepath.Join(base, storeDirName, formatDirName)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		// An entry that is removed or being replaced can fail to open (on
		// Windows, a sharing violation during the rename); only contents that
		// were read and don't parse are torn.
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		rep.Files++
		env, ok := parseEnvelope(data)
		if !ok {
			rep.fail("torn or corrupt entry %s: %q", name, data)
			continue
		}
		var v stressValue
		var alt stressAltValue
		switch {
		case json.Unmarshal(env.Payload, &v) == nil && v.Checksum != "":
			err = verifyStressValue(env.Component+"/value", v.Key, v)
		case json.Unmarshal(env.Payload, &alt) == nil && alt.Checksum != "":
			err = verifyStressValue(env.Component+"/alt", alt.Key, stressValue(alt))
		default:
			err = fmt.Errorf("unknown payload %s", env.Payload)
		}
		if err != nil {
			rep.fail("entry %s: %v", name, err)
		}
	}
}

func runStressWorker(ctx context.Context, id int, d time.Duration) *stressReport {
	pid := os.Getpid()
	rep := &stressReport{PID: pid}
	base, err := BaseDir(ctx)
	if err != nil {
		rep.fail("base dir: %v", err)
		return rep
	}
	seed1, seed2 := uint64(id)+1, uint64(pid)
	rng := rand.New(rand.NewPCG(seed1, seed2))
	// A warning means the store disabled itself, which is a failure here.
	rec := &recorder{}
	ctx = rec.context(ctx)
	opts := []Option{withReleaseID([]string{"1.32.0", "1.33.0"}[id%2])}
	if id%2 == 0 {
		// Half the workers sweep on every operation.
		opts = append(opts, withSweepInterval(0), withMaxSweepEntries(16))
	}
	s := Open(ctx, opts...)

	var seq int64
	for deadline := time.Now().Add(d); time.Now().Before(deadline); rep.Ops++ {
		seq++
		switch r := rng.IntN(100); {
		case r < 72:
			slot := stressSlots[rng.IntN(len(stressSlots))]
			hit, err := slot(ctx, s, r%3, "k"+strconv.Itoa(rng.IntN(6)), pid, seq)
			if err != nil {
				rep.fail("seed=(%d,%d) op %d: %v", seed1, seed2, r%3, err)
			}
			if hit {
				rep.Hits++
			}
		case r < 88:
			sweep(ctx, s)
		case r < 90:
			// Simulate concurrent `databricks cache clear` (os.RemoveAll)
			// immediately followed by a fresh Put to exercise the Lstat ->
			// OpenRoot inode-replacement window.
			_ = os.RemoveAll(filepath.Join(base, storeDirName))
			if r == 89 {
				_, _ = stressSlots[0](ctx, s, 1, "k0", pid, seq)
			}
		case r < 95:
			scanStressEntries(base, rep)
		default:
			s = Open(ctx, opts...)
		}
	}
	scanStressEntries(base, rep)
	for _, w := range rec.withPrefix("warn:") {
		rep.fail("seed=(%d,%d) logged %s", seed1, seed2, w)
	}
	return rep
}

// TestInterop_MultiProcessWorker is the child process body of
// TestInterop_RealMultiProcessStress.
func TestInterop_MultiProcessWorker(t *testing.T) {
	if os.Getenv(stressWorkerEnv) != "1" {
		t.Skip("helper process for TestInterop_RealMultiProcessStress")
	}
	id, err := strconv.Atoi(os.Getenv(stressIDEnv))
	require.NoError(t, err)
	d, err := time.ParseDuration(os.Getenv(stressDurationEnv))
	require.NoError(t, err)
	data, err := json.Marshal(runStressWorker(t.Context(), id, d))
	require.NoError(t, err)
	fmt.Printf("\n%s%s\n", stressReportPrefix, data)
}

func TestInterop_RealMultiProcessStress(t *testing.T) {
	if os.Getenv(stressWorkerEnv) == "1" {
		t.Skip("already running as a worker")
	}
	const workers = 8
	d := 1500 * time.Millisecond
	if testing.Short() {
		d = 500 * time.Millisecond
	}
	base := filepath.Join(t.TempDir(), "databricks")
	t.Setenv(envDir, base)
	t.Setenv(envEnabled, "true")
	cmds := make([]*exec.Cmd, workers)
	outputs := make([]bytes.Buffer, workers)
	for i := range cmds {
		cmds[i] = exec.Command(os.Args[0], "-test.run=^TestInterop_MultiProcessWorker$", "-test.count=1", "-test.timeout=2m")
		cmds[i].Env = append(os.Environ(), stressWorkerEnv+"=1", stressIDEnv+"="+strconv.Itoa(i), stressDurationEnv+"="+d.String())
		cmds[i].Stdout, cmds[i].Stderr = &outputs[i], &outputs[i]
		require.NoError(t, cmds[i].Start())
	}

	var total stressReport
	for i, cmd := range cmds {
		err := cmd.Wait()
		var rep *stressReport
		for sc := bufio.NewScanner(bytes.NewReader(outputs[i].Bytes())); sc.Scan(); {
			if line, ok := strings.CutPrefix(sc.Text(), stressReportPrefix); ok {
				rep = &stressReport{}
				assert.NoError(t, json.Unmarshal([]byte(line), rep))
			}
		}
		if !assert.NoError(t, err, outputs[i].String()) || !assert.NotNil(t, rep, outputs[i].String()) {
			continue
		}
		for _, f := range rep.Failures {
			t.Errorf("worker %d (pid %d): %s", i, rep.PID, f)
		}
		assert.GreaterOrEqual(t, rep.Ops, 20, "worker %d made little progress", i)
		total.Ops += rep.Ops
		total.Hits += rep.Hits
		total.Files += rep.Files
	}
	t.Logf("%d workers for %v: %d ops, %d hits, %d entry files verified", workers, d, total.Ops, total.Hits, total.Files)
	assert.Positive(t, total.Hits)
	assert.Positive(t, total.Files)

	// The store is still consistent and usable.
	var final stressReport
	scanStressEntries(base, &final)
	assert.Empty(t, final.Failures)
	ctx := t.Context()
	s := Open(ctx)
	spec := Spec{Component: "stress-a", TTL: time.Hour}
	want := newStressValue("stress-a/value", "final", os.Getpid(), 1)
	Put(ctx, s, spec, Key("final"), want)
	v, _ := Get[stressValue](ctx, s, spec, Key("final"))
	assert.Equal(t, want, v)
}
