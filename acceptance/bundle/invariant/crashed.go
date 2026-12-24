package invariant

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

// CrashedCreate is the crashed_create suite. It checks that a deploy whose CLI process dies at any
// point is finished by the next deploy: the backend and the direct engine state end the same as
// after a deploy that nothing interrupted.
//
// The suite runs one reference deploy of the config from nothing, in a workspace that records
// every request (Variant.RecordNewWorkspace), with the WAL in memory. Resources are deployed one at
// a time (DATABRICKS_BUNDLE_ENGINE_PARALLELISM=1 in the suites' test.toml), so the deploy does
// things in the same order in every run. Two exceptions: files upload concurrently, and with
// deployment history (DMS=true) a buffer sends the history operations in the background, so their
// number and place can differ between runs. The deploy's timeline is what it did, in order:
//   - writes: the requests other than GET and HEAD, which may change the backend;
//   - WAL changes: each line appended to the WAL, and the WAL's removal when the deploy finishes
//     the state.
//
// The process can die between any two of these events. For each such cut, a subtest rebuilds
// what a process that died there leaves behind and deploys again:
//   - the backend is the recording replayed up to the cut, reads included
//     (Variant.UseReplayedWorkspace);
//   - the WAL holds what was appended before the cut;
//   - the bundle's local files under .databricks are as they were at the cut. Until Finalize, the
//     state file is the one from before the deploy. Finalize saves the new state and then removes
//     the WAL, so the cut before deploy/wal-remove has both the new state file and the whole WAL.
//
// The deploy after the crash passes --force-lock: the dead process still holds the deploy lock,
// and taking it over is what the user does then. Its end, the backend and the direct engine state,
// must be the same as the reference's (assertSameEnd).
//
// A subtest is named after the last event before its cut, <node>/<event>, for example
// jobs.foo/write-jobs-create or jobs.foo/wal-1:
//   - <node> is the key of the bundle node the event belongs to, without "resources.", or
//     "deploy" for what belongs to no node: the lock, file sync, state and metadata uploads, the
//     WAL's header and its removal.
//   - <event> is write-<request> for a write, named as stepName names it, and wal-<n> for the
//     node's n-th WAL line. A name that repeats within a node gets the method or a number
//     (uniqueStepName).
//
// The cut before the first event is deploy/start. EnvMatrixExclude names a subtest as
// SUBTEST=<its name>, and the value may be a pattern, such as SUBTEST=jobs.*/write-jobs-create.
//
// Everything stays in the test's process and memory: the CLI, the fake servers and the WAL. Each
// cut gets a new fake server, so the subtests don't affect each other.
func CrashedCreate(v Variant) {
	t := v.T()
	if !v.InProcess() {
		t.Skip("the crashed suites need the in-process CLI: its WAL and fake servers are in memory")
	}
	require.NotNil(t, v.RequestFaults(), "the crashed_create suite needs the fake server")
	// The resource key on each request tells which node a write belongs to.
	v.SetEnv(direct.ResourceHeaderEnv, "1")

	ws := v.RecordNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()
	timeline := recordTimeline(v, ws)

	reference := newEnd()
	reference.noteIDs(v)
	VerifyNoDrift(v)
	reference.capture(v)

	for _, c := range timeline.cuts() {
		t.Run(c.name, func(t *testing.T) {
			if rule := v.ExcludedBy("SUBTEST=" + c.name); rule != "" {
				t.Skipf("excluded by EnvMatrixExclude.%s", rule)
			}
			runAfterCrash(v.WithT(t), timeline.recording, c, reference)
		})
	}

	// The harness destroys the bundle at the end, in the reference workspace: give it the
	// reference's local files back.
	restoreLocalFiles(v, timeline.endFiles)
}

// runAfterCrash rebuilds what a deploy that died at c left behind, deploys again and compares the
// end with reference.
func runAfterCrash(v Variant, rec testserver.Recording, c crashCut, reference *end) {
	t := v.T()
	v.UseReplayedWorkspace(rec, c.requests)
	restoreLocalFiles(v, c.files)
	store := dstate.NewMemoryWALStore()
	for path, data := range c.wal {
		require.NoError(t, store.WriteFile(path, data))
	}
	v.SetWALStore(store)

	stdout, stderr, err := v.RunCLI("bundle", "deploy", "--force-lock", "--auto-approve")
	AssertNoPanicOrInternalError(t, stdout+stderr, err)
	require.NoErrorf(t, err, "the deploy after the crash failed:\n%s%s", stdout, stderr)
	got := newEnd()
	got.noteIDs(v)
	VerifyNoDrift(v)
	got.capture(v)
	assertSameEnd(t, reference, got)
}

// timeline is the reference deploy's events, in order, and what the cuts between them need.
type timeline struct {
	recording testserver.Recording
	events    []timelineEvent
	// endFiles are the local files after the deploy.
	endFiles map[string][]byte
}

type timelineEvent struct {
	name string
	// requests is how many requests the workspace had handled when the event happened.
	requests int
	// wal is the WAL change of a WAL event, nil for a write.
	wal *walChange
	// files are the local files when the event was about to happen.
	files map[string][]byte
}

// walChange is a change to the WAL file at path: appending data, or its removal.
type walChange struct {
	path   string
	data   []byte
	remove bool
}

// crashCut is what a deploy that died between two events leaves behind.
type crashCut struct {
	// name is the subtest name: the name of the last event before the cut.
	name string
	// requests is how many of the recording's requests the backend handled.
	requests int
	// wal holds the WAL files by path.
	wal   map[string][]byte
	files map[string][]byte
}

// cuts returns a cut before every event and one after the last.
func (tl *timeline) cuts() []crashCut {
	wal := map[string][]byte{}
	name := "deploy/start"
	var cuts []crashCut
	for _, e := range tl.events {
		cuts = append(cuts, crashCut{name: name, requests: e.requests, wal: cloneFiles(wal), files: e.files})
		switch {
		case e.wal == nil:
		case e.wal.remove:
			delete(wal, e.wal.path)
		default:
			wal[e.wal.path] = append(wal[e.wal.path], e.wal.data...)
		}
		name = e.name
	}
	return append(cuts, crashCut{name: name, requests: len(tl.recording.Requests), wal: wal, files: tl.endFiles})
}

// recordTimeline runs the reference deploy in ws and returns its timeline.
func recordTimeline(v Variant, ws *testserver.FakeWorkspace) *timeline {
	t := v.T()
	r := &timelineRecorder{v: v, ws: ws}
	store := dstate.NewMemoryWALStore()
	v.SetWALStore(&recordingWALStore{WALStore: store, recorder: r})
	faults := v.RequestFaults()
	faults.SetInterceptor(r)
	start := len(ws.Recording().Requests)
	v.MustCLI("bundle", "deploy", "--auto-approve")
	faults.SetInterceptor(nil)
	v.SetWALStore(store)

	tl := &timeline{recording: ws.Recording(), endFiles: snapshotLocalFiles(v)}
	r.mu.Lock()
	defer r.mu.Unlock()
	var writes []timelineEvent
	for i, req := range tl.recording.Requests[start:] {
		if isWrite(req) {
			writes = append(writes, timelineEvent{requests: start + i})
		}
	}
	require.Lenf(t, r.writeFiles, len(writes), "the workspace recorded another number of writes than the deploy sent:\n%s", formatRequests(tl.recording.Requests[start:]))
	// The interceptor sees concurrent writes, such as file uploads, in another order than the
	// workspace handled them, so a write can get the snapshot of one next to it. The local files
	// don't change while files upload, so those snapshots are the same.
	for i := range writes {
		writes[i].files = r.writeFiles[i]
	}
	// A WAL change made when the workspace had handled n requests comes before the write that
	// was the workspace's request n.
	tl.events = append(r.walEvents, writes...)
	slices.SortStableFunc(tl.events, func(a, b timelineEvent) int { return a.requests - b.requests })
	tl.nameEvents(pathNormalizer(v.UniqueName()))
	return tl
}

// nameEvents names the events: see CrashedCreate.
func (tl *timeline) nameEvents(normalize func(string) string) {
	names := map[string]map[string]bool{}
	walLines := map[string]int{}
	for i := range tl.events {
		e := &tl.events[i]
		var node, event string
		switch {
		case e.wal == nil:
			req := tl.recording.Requests[e.requests]
			node = nodeName(req.Resource)
			event = writeName(req.Path, normalize)
		case e.wal.remove:
			node, event = "deploy", "wal-remove"
		default:
			var line dstate.WALEntry
			// The WAL's first line is its header, which has no key.
			if json.Unmarshal(e.wal.data, &line) != nil || line.Key == "" {
				node, event = "deploy", "wal-header"
			} else {
				node = nodeName(line.Key)
				walLines[node]++
				event = fmt.Sprintf("wal-%d", walLines[node])
			}
		}
		if names[node] == nil {
			names[node] = map[string]bool{}
		}
		method := "wal"
		if e.wal == nil {
			method = tl.recording.Requests[e.requests].Method
		}
		e.name = node + "/" + uniqueStepName(names[node], event, method)
	}
}

// writeName names a write after its request, as stepName does. A file the deploy writes into the
// bundle's workspace dir is named by its path there instead, such as write-file-state-deploy.lock:
// the files are uploaded concurrently, so only their names tell them apart in every run.
func writeName(path string, normalize func(string) string) string {
	if strings.HasPrefix(path, "/api/2.0/workspace-files/import-file/") {
		if _, file, ok := strings.Cut(path, "/.bundle/"); ok {
			// The file's path after the bundle's name and target.
			parts := strings.SplitN(file, "/", 3)
			if len(parts) == 3 {
				return "write-file-" + strings.ReplaceAll(parts[2], "/", "-")
			}
		}
	}
	return "write-" + stepName(normalize(path))
}

func nodeName(key string) string {
	if key == "" {
		return "deploy"
	}
	return strings.TrimPrefix(key, "resources.")
}

func isWrite(r testserver.RecordedRequest) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead
}

// timelineRecorder notes the reference deploy's events as they happen, with the local files at
// that moment. It is the testserver.RequestInterceptor that sees each write before the backend
// handles it.
type timelineRecorder struct {
	mu sync.Mutex
	v  Variant
	ws *testserver.FakeWorkspace
	// writeFiles are the local files at each write, in the order the writes came.
	writeFiles []map[string][]byte
	walEvents  []timelineEvent
	last       map[string][]byte
}

func (r *timelineRecorder) FaultKind(req testserver.RecordedRequest) string {
	if !isWrite(req) {
		return ""
	}
	r.mu.Lock()
	last := r.last
	r.mu.Unlock()
	// The deployment history's writes come from goroutines that run beside the deploy, such as
	// the operation buffer, which sends while Finalize saves the state. On Windows a file open for
	// reading can't be renamed, so reading the local files then would fail the save, or the read.
	// Those writes change no local files, so they take the last snapshot, which the deploy's own
	// events keep current.
	files := last
	if last == nil || !strings.HasPrefix(req.Path, "/api/2.0/bundle/deployments/") {
		files = snapshotLocalFiles(r.v)
	}
	r.mu.Lock()
	r.writeFiles = append(r.writeFiles, r.dedupe(files))
	r.mu.Unlock()
	return ""
}

// dedupe returns the previous snapshot if files equals it, so that the events between two
// changes of the local files share one copy. Callers must hold r.mu.
func (r *timelineRecorder) dedupe(files map[string][]byte) map[string][]byte {
	if r.last != nil && maps.EqualFunc(files, r.last, bytes.Equal) {
		return r.last
	}
	r.last = files
	return files
}

func (r *timelineRecorder) Responded(testserver.RecordedRequest) {}

func (r *timelineRecorder) noteWAL(change walChange) {
	files := snapshotLocalFiles(r.v)
	requests := len(r.ws.Recording().Requests)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.walEvents = append(r.walEvents, timelineEvent{requests: requests, wal: &change, files: r.dedupe(files)})
}

// recordingWALStore tells recorder about every change to the WALs it keeps.
type recordingWALStore struct {
	dstate.WALStore
	recorder *timelineRecorder
}

func (s *recordingWALStore) Create(path string) (io.WriteCloser, error) {
	w, err := s.WALStore.Create(path)
	if err != nil {
		return nil, err
	}
	return &recordingWALWriter{WriteCloser: w, path: path, recorder: s.recorder}, nil
}

func (s *recordingWALStore) Remove(path string) error {
	s.recorder.noteWAL(walChange{path: path, remove: true})
	return s.WALStore.Remove(path)
}

// WriteFile replaces a WAL, which only WAL recovery does, for a corrupted one: a deploy from
// nothing has none.
func (s *recordingWALStore) WriteFile(path string, _ []byte) error {
	return fmt.Errorf("the crashed_create suite does not expect the deploy to replace %s", path)
}

type recordingWALWriter struct {
	io.WriteCloser
	path     string
	recorder *timelineRecorder
}

func (w *recordingWALWriter) Write(p []byte) (int, error) {
	w.recorder.noteWAL(walChange{path: w.path, data: slices.Clone(p)})
	return w.WriteCloser.Write(p)
}

func localFilesDir(v Variant) string {
	return filepath.Join(v.TmpDir(), ".databricks")
}

// snapshotLocalFiles returns the files under the bundle's .databricks dir, by path relative to it.
func snapshotLocalFiles(v Variant) map[string][]byte {
	dir := localFilesDir(v)
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		// A deploy from nothing has no .databricks dir until it writes one.
		if path == dir && errors.Is(err, fs.ErrNotExist) {
			return fs.SkipAll
		}
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		// The state save writes a temp file and renames it into place, so a file listed a moment
		// ago may be gone: the walk then sees it under its final name, or the snapshot is from
		// before the save.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files[rel] = data
		return err
	})
	require.NoError(v.T(), err)
	return files
}

// restoreLocalFiles makes the bundle's .databricks dir hold exactly files.
func restoreLocalFiles(v Variant, files map[string][]byte) {
	dir := localFilesDir(v)
	require.NoError(v.T(), os.RemoveAll(dir))
	for rel, data := range files {
		path := filepath.Join(dir, rel)
		require.NoError(v.T(), os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(v.T(), os.WriteFile(path, data, 0o600))
	}
}

func cloneFiles(files map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(files))
	for k, v := range files {
		out[k] = slices.Clone(v)
	}
	return out
}
