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

// CrashedCreate checks that when the CLI process dies at any point of a deploy, the next deploy
// finishes it: the backend and the direct engine state end as after an uninterrupted deploy.
//
// One reference deploy runs in a recorded workspace with the WAL in memory. With
// DATABRICKS_BUNDLE_ENGINE_PARALLELISM=1 it does things in the same order in every run, except for
// concurrent file uploads. Its timeline is its writes (requests other than GET and HEAD), its WAL
// changes (the WAL's creation, each appended line, its removal in Finalize) and the changes of
// .databricks between them, such as Finalize saving the new state before it removes the WAL.
//
// For each cut between two events, a subtest rebuilds what the dead process left, on a new fake
// server: the recording replayed up to the cut, reads included; the WAL lines written so far; and
// .databricks as it was right after the event before the cut. So the cut after the last WAL line
// recovers the whole WAL into the old state, and the cut after the state save finds a stale WAL.
// The subtest deploys with --force-lock (the dead process still holds the lock) and compares the
// end with the reference (assertSameEnd).
//
// A subtest is named <node>/<event> after the event before its cut: jobs.foo/write-jobs-create
// (stepName of the request) or jobs.foo/wal-1 (the node's first WAL line). Events of no node (the
// lock, file sync, state uploads, the WAL's creation, header and removal, the changes of
// .databricks as local-files-N) are deploy/<event>, and the first cut is deploy/start. EnvMatrixExclude names subtests as SUBTEST=<pattern>.
func CrashedCreate(v Variant) {
	runCrashTimeline(v, nil)
}

// CrashTimelineUpdate is the crash_timeline_update suite: CrashTimeline for a deploy that updates.
// It first deploys the config, then crashes the deploy of the config without its fields tagged
// "# CAN_REMOVE" (StripCanRemoveLines), at every cut of that deploy. A config that tags no field
// has no update to make, and the suite skips it.
func CrashTimelineUpdate(v Variant) {
	if !strings.Contains(readConfig(v), "# CAN_REMOVE") {
		v.T().Skip("the config tags no field # CAN_REMOVE")
	}
	runCrashTimeline(v, StripCanRemoveLines)
}

// CrashTimelineDelete is the crash_timeline_delete suite: CrashTimeline for a deploy that deletes.
// It first deploys the config, then crashes the deploy of a config without resources, at every
// cut of that deploy.
func CrashTimelineDelete(v Variant) {
	runCrashTimeline(v, func(string) string {
		// Every config names its bundle test-bundle-$UNIQUE_NAME.
		return fmt.Sprintf("bundle:\n  name: test-bundle-%s\n\nresources: {}\n", v.UniqueName())
	})
}

// runCrashTimeline runs the crash_timeline suites. With second nil, the crashed deploy is the
// first one. Otherwise the config is deployed first, and the crashed deploy is of second(config):
// every cut replays all the requests of the first deploy, and starts from its local files.
func runCrashTimeline(v Variant, second func(config string) string) {
	t := v.T()
	if !v.InProcess() {
		t.Skip("the crashed suites need the in-process CLI: its WAL and fake servers are in memory")
	}
	// The resource key on each request tells which node a write belongs to.
	v.SetEnv(direct.ResourceHeaderEnv, "1")

	ws := v.RecordNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()
	reference := newEnd()
	if second != nil {
		deployAndNote(v, reference)
		writeConfig(v, second(readConfig(v)))
	}
	// The ids of the first deploy name what the crashed deploy deletes, also in a run whose local
	// state no longer has them.
	firstIDs := maps.Clone(reference.ids)
	timeline := recordTimeline(v, ws)

	reference.noteIDs(v)
	VerifyNoDrift(v)
	reference.capture(v)

	for _, c := range timeline.cuts() {
		t.Run(c.name, func(t *testing.T) {
			if rule := v.ExcludedBy("SUBTEST=" + c.name); rule != "" {
				t.Skipf("excluded by EnvMatrixExclude.%s", rule)
			}
			runAfterCrash(v.WithT(t), timeline.recording, c, reference, firstIDs)
		})
	}

	// The harness destroys the bundle at the end, in the reference workspace: give it the
	// reference's local files back.
	restoreLocalFiles(v, timeline.endFiles)
}

func runAfterCrash(v Variant, rec testserver.Recording, c crashCut, reference *end, firstIDs map[string]string) {
	t := v.T()
	v.UseReplayedWorkspace(rec, c.requests)
	restoreLocalFiles(v, c.files)
	got := &end{ids: maps.Clone(firstIDs)}
	store := dstate.NewMemoryWALStore()
	for path, data := range c.wal {
		require.NoError(t, store.WriteFile(path, data))
	}
	v.SetWALStore(store)

	stdout, stderr, err := v.RunCLI("bundle", "deploy", "--force-lock", "--auto-approve")
	AssertNoPanicOrInternalError(t, stdout+stderr, err)
	require.NoErrorf(t, err, "the deploy after the crash failed:\n%s%s", stdout, stderr)
	got.noteIDs(v)
	VerifyNoDrift(v)
	got.capture(v)
	assertSameEnd(t, reference, got)
}

// timeline is the reference deploy's events, in order.
type timeline struct {
	recording testserver.Recording
	events    []timelineEvent
	// startFiles and endFiles are the local files before and after the deploy.
	startFiles map[string][]byte
	endFiles   map[string][]byte
}

type timelineEvent struct {
	name string
	// requests is how many requests the workspace had handled when the event happened.
	requests int
	// wal is the WAL change of a WAL event, nil for the others.
	wal *walChange
	// localFiles marks a change of the local files.
	localFiles bool
	// files are the local files right after the event. Only a localFiles event changes them.
	files map[string][]byte
}

// walChange appends data to the WAL at path (none when it is created), or removes it.
type walChange struct {
	path   string
	data   []byte
	remove bool
}

// crashCut is what a process that died between two events left.
type crashCut struct {
	// name is the name of the event before the cut.
	name string
	// requests is how many of the recording's requests the backend handled.
	requests int
	// wal holds the WALs by path.
	wal   map[string][]byte
	files map[string][]byte
}

// cuts returns a cut before every event and one after the last.
func (tl *timeline) cuts() []crashCut {
	wal := map[string][]byte{}
	name, files := "deploy/start", tl.startFiles
	var cuts []crashCut
	for _, e := range tl.events {
		cuts = append(cuts, crashCut{name: name, requests: e.requests, wal: maps.Clone(wal), files: files})
		switch {
		case e.wal == nil:
		case e.wal.remove:
			delete(wal, e.wal.path)
		default:
			wal[e.wal.path] = append(wal[e.wal.path], e.wal.data...)
		}
		name, files = e.name, e.files
	}
	return append(cuts, crashCut{name: name, requests: len(tl.recording.Requests), wal: wal, files: files})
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
	startFiles := snapshotLocalFiles(v)
	v.MustCLI("bundle", "deploy", "--auto-approve")
	faults.SetInterceptor(nil)
	v.SetWALStore(store)

	tl := &timeline{recording: ws.Recording(), startFiles: startFiles, endFiles: snapshotLocalFiles(v)}
	r.mu.Lock()
	defer r.mu.Unlock()
	var writes []timelineEvent
	for i, req := range tl.recording.Requests[start:] {
		if isWrite(req) {
			writes = append(writes, timelineEvent{requests: start + i})
		}
	}
	require.Lenf(t, r.writeFiles, len(writes), "the workspace recorded another number of writes than the deploy sent:\n%s", formatRequests(tl.recording.Requests[start:]))
	// Concurrent writes (file uploads) reach the interceptor in another order than the workspace
	// handled them, so a write may get a neighbor's snapshot. The local files don't change while
	// files upload, so the snapshots are equal.
	for i := range writes {
		writes[i].files = r.writeFiles[i]
	}
	// A WAL change made when the workspace had handled n requests comes before the write that
	// was the workspace's request n.
	events := append(r.walEvents, writes...)
	slices.SortStableFunc(events, func(a, b timelineEvent) int { return a.requests - b.requests })
	// Each event's snapshot is taken just before it and the event changes no local files, so two
	// snapshots that differ mark a change of the local files between their events.
	files := startFiles
	for _, e := range events {
		if !sameFiles(files, e.files) {
			tl.events = append(tl.events, timelineEvent{requests: e.requests, localFiles: true, files: e.files})
		}
		tl.events = append(tl.events, e)
		files = e.files
	}
	if !sameFiles(files, tl.endFiles) {
		tl.events = append(tl.events, timelineEvent{requests: len(tl.recording.Requests), localFiles: true, files: tl.endFiles})
	}
	tl.nameEvents(pathNormalizer(v.UniqueName()))
	return tl
}

func sameFiles(a, b map[string][]byte) bool {
	return maps.EqualFunc(a, b, bytes.Equal)
}

func (tl *timeline) nameEvents(normalize func(string) string) {
	names := map[string]map[string]bool{}
	walLines := map[string]int{}
	localChanges := 0
	for i := range tl.events {
		e := &tl.events[i]
		var node, event string
		method := "wal"
		switch {
		case e.localFiles:
			localChanges++
			node, event, method = "deploy", fmt.Sprintf("local-files-%d", localChanges), "files"
		case e.wal == nil:
			req := tl.recording.Requests[e.requests]
			node = nodeName(req.Resource)
			event = writeName(req.Path, normalize)
			method = req.Method
		case e.wal.remove:
			node, event = "deploy", "wal-remove"
		case len(e.wal.data) == 0:
			node, event = "deploy", "wal-create"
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
		e.name = node + "/" + uniqueStepName(names[node], event, method)
	}
}

// writeName names a write by stepName, except a file written into the bundle's workspace dir, which
// is named by its path there (write-file-state-deploy.lock): files upload concurrently, so only
// their names identify them across runs.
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

// timelineRecorder notes each event of the reference deploy with the local files just before it.
// As the RequestInterceptor it sees each write before the backend handles it.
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
	files := snapshotLocalFiles(r.v)
	r.mu.Lock()
	r.writeFiles = append(r.writeFiles, r.dedupe(files))
	r.mu.Unlock()
	return ""
}

// dedupe returns the previous snapshot if files equals it, so events share one copy until the local
// files change. Callers must hold r.mu.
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

// recordingWALStore reports every WAL change to recorder.
type recordingWALStore struct {
	dstate.WALStore
	recorder *timelineRecorder
}

func (s *recordingWALStore) Create(path string) (io.WriteCloser, error) {
	w, err := s.WALStore.Create(path)
	if err != nil {
		return nil, err
	}
	// A process that dies before the header leaves an empty WAL.
	s.recorder.noteWAL(walChange{path: path})
	return &recordingWALWriter{WriteCloser: w, path: path, recorder: s.recorder}, nil
}

func (s *recordingWALStore) Remove(path string) error {
	s.recorder.noteWAL(walChange{path: path, remove: true})
	return s.WALStore.Remove(path)
}

// WriteFile is how WAL recovery replaces a corrupted WAL; a deploy from nothing has none to recover.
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

func configPath(v Variant) string {
	return filepath.Join(v.TmpDir(), "databricks.yml")
}

func readConfig(v Variant) string {
	raw, err := os.ReadFile(configPath(v))
	require.NoError(v.T(), err)
	return string(raw)
}

func writeConfig(v Variant, config string) {
	require.NoError(v.T(), os.WriteFile(configPath(v), []byte(config), 0o600))
}

func localFilesDir(v Variant) string {
	return filepath.Join(v.TmpDir(), ".databricks")
}

// snapshotLocalFiles returns the files under .databricks by relative path.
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
		// The state save renames a temp file into place, so a listed file may be gone by now.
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
