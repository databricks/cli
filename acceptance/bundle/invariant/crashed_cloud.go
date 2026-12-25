package invariant

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

// runCrashedCloud is runCrashed on a real workspace, which can't be replayed: every cut is its own
// deploy. The proxy lets the deploy's first k node writes through and fails every request after them,
// and the WAL and the local files are then set to what the process had written before the cut.
// The next deploy must end as the reference did (assertSameEnd, on the engine state only).
//
// The cuts are named as locally, so the same exclusions apply. To keep the cost down, only two
// cuts of each node run: after its first write and after its first WAL line.
func runCrashedCloud(v Variant, second func(v Variant)) {
	t := v.T()
	faults := v.RequestFaults()
	require.NotNil(t, faults, "the crashed suites on cloud need a proxy")
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	if ok, key := cloudSweepable(decodeInterruptedPlan(t, v.MustCLI("bundle", "plan", "-o", "json"))); !ok {
		t.Skipf("on cloud, %s could be left behind: its type has no entry in cloudSweepers", key)
	}

	reference := newEnd(v)
	if second != nil {
		deployAndNote(v, reference)
		second(v)
	}
	run := &cloudRun{v: v}
	run.deploy(faults, -1)
	reference.noteIDs(v)
	VerifyNoDrift(v)
	reference.capture(v)
	destroy(v)

	for _, c := range run.sampleCuts(pathNormalizer(v.UniqueName())) {
		t.Run(c.name, func(t *testing.T) {
			if rule := v.ExcludedBy("SUBTEST=" + c.name); rule != "" {
				t.Skipf("excluded by EnvMatrixExclude.%s", rule)
			}
			runCloudCut(v.WithT(t), second, reference, c)
		})
	}
	// The harness runs the config's cleanup hook at the end, so it needs a workspace to run in.
	useNewBundle(v)
}

// cloudCut is a cut after the event named name: writes node writes got through and the first
// walChanges WAL changes were made.
type cloudCut struct {
	name       string
	writes     int
	walChanges int
}

// runCloudCut deploys in a new bundle with the cut, then deploys again and compares the end.
func runCloudCut(v Variant, second func(v Variant), reference *end, c cloudCut) {
	t := v.T()
	useNewBundle(v)
	got := newEnd(v)
	t.Cleanup(func() {
		if t.Failed() {
			// The crashed deploy still holds the lock.
			_, _, _ = v.RunCLI("bundle", "destroy", "--force-lock", "--auto-approve")
			v.Cleanup(false)
		}
		sweepCloud(v, reference, got)
	})
	if second != nil {
		deployAndNote(v, got)
		second(v)
	}
	run := &cloudRun{v: v}
	run.deploy(v.RequestFaults(), c.writes)
	wal, files := run.cut(c)
	store := dstate.NewMemoryWALStore()
	for path, data := range wal {
		require.NoError(t, store.WriteFile(path, data))
	}
	v.SetWALStore(store)
	restoreLocalFiles(v, files)

	stdout, stderr, err := v.RunCLI("bundle", "deploy", "--force-lock", "--auto-approve")
	AssertNoPanicOrInternalError(t, stdout+stderr, err)
	require.NoErrorf(t, err, "the deploy after the crash failed:\n%s%s", stdout, stderr)
	got.noteIDs(v)
	VerifyNoDrift(v)
	got.capture(v)
	assertSameEnd(t, reference, got)
	destroy(v)
}

// cloudRun records one deploy's node writes (the engine's writes for a resource) and WAL changes
// in the order they happened, each with the local files just before it. With
// DATABRICKS_BUNDLE_ENGINE_PARALLELISM=1 their order is the same in every run of a config. Other
// writes aren't counted: the workspace answers file uploads with errors the CLI retries, so their
// number differs between runs.
type cloudRun struct {
	v  Variant
	mu sync.Mutex
	// limit is how many node writes get through, or -1 for all. The next write after them, of a
	// node or not, and every request after it fail: a state upload that got through would let the
	// next deploy pull the finished state instead of recovering.
	limit  int
	writes []testserver.RecordedRequest
	events []timelineEvent
	failed bool
}

// deploy runs a deploy, failing every request after the first limit node writes, unless limit is -1.
func (r *cloudRun) deploy(faults *testserver.RequestFaults, limit int) {
	r.limit = limit
	store := dstate.NewMemoryWALStore()
	r.v.SetWALStore(&cloudWALStore{WALStore: store, run: r})
	faults.SetInterceptor(r)
	stdout, stderr, err := r.v.RunCLI("bundle", "deploy", "--auto-approve")
	faults.SetInterceptor(nil)
	r.v.SetWALStore(store)
	if limit < 0 {
		require.NoErrorf(r.v.T(), err, "the reference deploy failed:\n%s%s", stdout, stderr)
	}
	AssertNoPanicOrInternalError(r.v.T(), stdout+stderr, err)
}

func (r *cloudRun) FaultKind(req testserver.RecordedRequest) string {
	r.mu.Lock()
	failed := r.failed
	r.mu.Unlock()
	if failed {
		return lastingFault
	}
	if !isWrite(req) {
		return ""
	}
	files := snapshotLocalFiles(r.v)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.limit >= 0 && len(r.writes) >= r.limit {
		r.failed = true
		return lastingFault
	}
	if req.Resource == "" {
		return ""
	}
	// The SDK sends a write again after a transient error, and that is no new event.
	if n := len(r.writes); n > 0 && r.writes[n-1].Key == req.Key && bytes.Equal(r.writes[n-1].Body, req.Body) {
		return ""
	}
	r.events = append(r.events, timelineEvent{requests: len(r.writes), files: files})
	r.writes = append(r.writes, req)
	return ""
}

func (r *cloudRun) Responded(testserver.RecordedRequest) {}

func (r *cloudRun) noteWAL(change walChange) {
	files := snapshotLocalFiles(r.v)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, timelineEvent{wal: &change, files: files})
}

// sampleCuts names the events as runCrashed does and returns the cuts after each node's first write
// and first WAL line.
func (r *cloudRun) sampleCuts(normalize func(string) string) []cloudCut {
	tl := &timeline{recording: testserver.Recording{Requests: r.writes}, events: slices.Clone(r.events)}
	tl.nameEvents(normalize)
	var cuts []cloudCut
	seen := map[string]bool{}
	writes, walChanges := 0, 0
	for _, e := range tl.events {
		if e.wal == nil {
			writes++
		} else {
			walChanges++
		}
		node, event, _ := strings.Cut(e.name, "/")
		kind := "wal"
		if e.wal == nil {
			kind = "write"
		}
		if node == "deploy" || seen[node+kind] || (kind == "wal" && !strings.HasPrefix(event, "wal-")) {
			continue
		}
		seen[node+kind] = true
		cuts = append(cuts, cloudCut{name: e.name, writes: writes, walChanges: walChanges})
	}
	return cuts
}

// cut returns the WALs after the cut's WAL changes, and the local files right after the event
// before the cut, which are those just before it: no event changes the local files.
func (r *cloudRun) cut(c cloudCut) (map[string][]byte, map[string][]byte) {
	t := r.v.T()
	r.mu.Lock()
	defer r.mu.Unlock()
	wal := map[string][]byte{}
	writes, walChanges := 0, 0
	for i, e := range r.events {
		if writes == c.writes && walChanges == c.walChanges {
			return wal, r.events[i-1].files
		}
		switch {
		case e.wal == nil:
			writes++
		case e.wal.remove:
			walChanges++
			delete(wal, e.wal.path)
		default:
			walChanges++
			wal[e.wal.path] = append(wal[e.wal.path], e.wal.data...)
		}
		require.LessOrEqualf(t, writes, c.writes, "event %d: the deploy wrote in another order than the reference: %s", i, r.debugEvents())
	}
	require.Truef(t, writes == c.writes && walChanges == c.walChanges, "the deploy stopped before the cut: %d node writes and %d WAL changes, the cut is after %d and %d: %s", writes, walChanges, c.writes, c.walChanges, r.debugEvents())
	return wal, r.events[len(r.events)-1].files
}

// cloudWALStore reports every WAL change to run, as recordingWALStore does.
type cloudWALStore struct {
	dstate.WALStore
	run *cloudRun
}

func (s *cloudWALStore) Create(path string) (io.WriteCloser, error) {
	w, err := s.WALStore.Create(path)
	if err != nil {
		return nil, err
	}
	s.run.noteWAL(walChange{path: path})
	return &cloudWALWriter{WriteCloser: w, path: path, run: s.run}, nil
}

func (s *cloudWALStore) Remove(path string) error {
	s.run.noteWAL(walChange{path: path, remove: true})
	return s.WALStore.Remove(path)
}

func (s *cloudWALStore) WriteFile(path string, _ []byte) error {
	return fmt.Errorf("the crashed suites don't expect the deploy to replace %s", path)
}

type cloudWALWriter struct {
	io.WriteCloser
	path string
	run  *cloudRun
}

func (w *cloudWALWriter) Write(p []byte) (int, error) {
	w.run.noteWAL(walChange{path: w.path, data: slices.Clone(p)})
	return w.WriteCloser.Write(p)
}

func (r *cloudRun) debugEvents() string {
	var b strings.Builder
	for i, e := range r.events {
		if e.wal == nil {
			fmt.Fprintf(&b, "\n%d write %s %s", i, r.writes[e.requests].Method, r.writes[e.requests].Path)
		} else {
			fmt.Fprintf(&b, "\n%d wal remove=%v len=%d %.60s", i, e.wal.remove, len(e.wal.data), e.wal.data)
		}
	}
	return b.String()
}
