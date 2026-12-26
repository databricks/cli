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
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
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
//
// <cut>/lost-<k> is the cut with the WAL's last k entry lines dropped, for k = 1, 2, 3 and all: the
// backend kept the writes but the state lost their entries, as when a state service (DMS) loses its
// in-flight writes. A cut that leaves what an earlier one did (the same writes, WAL and local
// files), such as lost-1 right after an entry line, doesn't run again.
func CrashedCreate(v Variant) {
	runCrashed(v, nil)
}

// CrashedUpdate is CrashedCreate for a second deploy that drops the fields tagged "# CAN_REMOVE"
// (StripCanRemoveFields). Configs that tag none skip. The second deploy must plan an update: a plan
// of only skips would leave no update to crash, and a recreate isn't one.
func CrashedUpdate(v Variant) {
	if !strings.Contains(readConfig(v), "# CAN_REMOVE") {
		v.T().Skip("the config tags no field # CAN_REMOVE")
	}
	runCrashed(v, func(v Variant) {
		StripCanRemoveFields(v)
		VerifyUpdate(v)
	})
}

// runCrashed crashes the first deploy, or with second set, deploys the config, calls second to change
// it and crashes the deploy of the changed config, whose cuts all replay the whole first deploy.
func runCrashed(v Variant, second func(v Variant)) {
	t := v.T()
	if !v.InProcess() {
		t.Skip("the crashed suites need the in-process CLI: its WAL and fake servers are in memory")
	}
	// The resource key on each request tells which node a write belongs to.
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	// One resource at a time, so every run reaches the reference deploy's events in the same order,
	// file uploads aside (see CrashedCreate).
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")

	ws := v.RecordNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()
	reference := newEnd()
	if second != nil {
		deployAndNote(v, reference)
		second(v)
	}
	timeline := recordTimeline(v, ws)

	reference.noteIDs(v)
	VerifyNoDrift(v)
	reference.capture(v)

	seen := map[string]bool{}
	for _, c := range timeline.cuts() {
		baseRule := v.ExcludedBy("SUBTEST=" + c.name)
		for _, lc := range append([]crashCut{c}, c.lostTails()...) {
			key := lc.key(timeline.recording)
			if seen[key] {
				continue
			}
			seen[key] = true
			t.Run(lc.name, func(t *testing.T) {
				// A cut's bug also fails it with fewer WAL lines, and losing an entry line is what
				// the cut before the line already has: their rules cover the lost-<k> cut too.
				rule := baseRule
				for _, name := range append(slices.Clone(lc.lostCuts), lc.name) {
					if rule == "" {
						rule = v.ExcludedBy("SUBTEST=" + name)
					}
				}
				if rule != "" {
					t.Skipf("excluded by EnvMatrixExclude.%s", rule)
				}
				runAfterCrash(v.WithT(t), timeline.recording, lc, reference)
			})
		}
	}

	// The harness destroys the bundle at the end, in the reference workspace: give it the
	// reference's local files back.
	restoreLocalFiles(v, timeline.endFiles)
}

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
	// Every failure is reported, not only the first: a failed deploy may still leave an end to
	// compare.
	if err != nil {
		t.Errorf("the deploy after the crash failed:\n%s%s", stdout, stderr)
	}
	if _, err := os.Stat(statePath(v)); err != nil {
		t.Errorf("no direct engine state after the deploy: %v", err)
		return
	}
	got := newEnd()
	got.noteIDs(v)
	if planJSON, planErr, err := v.RunCLI("bundle", "plan", "-o", "json"); err != nil {
		t.Errorf("the plan after the deploy failed:\n%s%s", planJSON, planErr)
	} else {
		assert.Empty(t, planChanges(planJSON), "drift after the deploy")
	}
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
	// entryCuts names, for each entry line of the WAL, the cut just before the line was written.
	entryCuts []string
	// lostCuts names the cuts before the entry lines a lost-<k> cut dropped.
	lostCuts []string
}

// cuts returns a cut before every event and one after the last.
func (tl *timeline) cuts() []crashCut {
	wal := map[string][]byte{}
	name, files := "deploy/start", tl.startFiles
	var cuts []crashCut
	var entryCuts []string
	for _, e := range tl.events {
		cuts = append(cuts, crashCut{name: name, requests: e.requests, wal: maps.Clone(wal), files: files, entryCuts: entryCuts})
		switch {
		case e.wal == nil:
		case e.wal.remove:
			delete(wal, e.wal.path)
			entryCuts = nil
		default:
			// Each write after the header is one entry line.
			if len(wal[e.wal.path]) > 0 {
				entryCuts = append(slices.Clip(entryCuts), name)
			}
			wal[e.wal.path] = append(wal[e.wal.path], e.wal.data...)
		}
		name, files = e.name, e.files
	}
	return append(cuts, crashCut{name: name, requests: len(tl.recording.Requests), wal: wal, files: files, entryCuts: entryCuts})
}

// lostTails returns the cut with the WAL's last k entry lines dropped, for k = 1, 2, 3 and all. The
// header line stays: a lost header is a corrupted WAL, another case.
func (c crashCut) lostTails() []crashCut {
	var out []crashCut
	for path, data := range c.wal {
		header, entries := splitWAL(data)
		var done []int
		for _, k := range []int{1, 2, 3, len(entries)} {
			if k == 0 || k > len(entries) || slices.Contains(done, k) {
				continue
			}
			done = append(done, k)
			wal := maps.Clone(c.wal)
			wal[path] = slices.Concat(header, bytes.Join(entries[:len(entries)-k], nil))
			out = append(out, crashCut{
				name: fmt.Sprintf("%s/lost-%d", c.name, k), requests: c.requests, wal: wal, files: c.files,
				lostCuts: c.entryCuts[len(c.entryCuts)-k:],
			})
		}
	}
	return out
}

// key identifies what a cut leaves: two cuts with the same backend writes, WAL and local files are
// one case. A read replayed or not changes nothing.
func (c crashCut) key(rec testserver.Recording) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d\n", countFunc(rec.Requests[:c.requests], isWrite))
	for _, m := range []map[string][]byte{c.wal, c.files} {
		for _, path := range slices.Sorted(maps.Keys(m)) {
			fmt.Fprintf(&b, "%q %q\n", path, m[path])
		}
		b.WriteString("\n")
	}
	return b.String()
}

// splitWAL splits a WAL into its header line and its entry lines, each with its newline.
func splitWAL(data []byte) ([]byte, [][]byte) {
	lines := bytes.SplitAfter(data, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil, nil
	}
	return lines[0], lines[1:]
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

// WriteFile is how WAL recovery replaces a corrupted WAL; the recorded deploy starts with no WAL.
func (s *recordingWALStore) WriteFile(path string, _ []byte) error {
	return fmt.Errorf("the crashed suites don't expect the deploy to replace %s", path)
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

func countFunc[T any](s []T, f func(T) bool) int {
	n := 0
	for _, v := range s {
		if f(v) {
			n++
		}
	}
	return n
}
