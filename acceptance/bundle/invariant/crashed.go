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
// files), such as lost-1 right after an entry line, doesn't run again. A lost-<k> cut is skipped by
// the rule of its own cut or of the cut just before a dropped line: losing the line is what that
// cut already has. They run only locally.
//
// On cloud (by hand only, INVARIANT_CLOUD_SUITES in acceptance/invariant_test.go) the same code
// runs with three differences (crashOptions): a real workspace can't be replayed, so each cut is a
// deploy of its own in a new bundle, which a proxy makes die at the cut (cloudBackend); only node
// writes count as events, since file uploads get errors the CLI retries; and only each node's first
// write and first WAL line are cut, unless INVARIANT_CLOUD_UNSAMPLED (CloudUnsampledEnv) asks for
// every cut a cloud deploy can be stopped at: the cuts after WAL lines but before the first node
// write skip there (cloudBackend.reachCut). The end has no backend there, so only the engine state
// is compared.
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
		t.Skip("the crashed suites need the in-process CLI: its WAL is in memory")
	}
	// The resource key on each request tells which node a write belongs to.
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	// One resource at a time, so every run reaches the reference deploy's events in the same order,
	// file uploads aside (see CrashedCreate).
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")

	var backend crashBackend
	if v.Cloud() {
		cloud := newCloudBackend(v, second)
		defer cloud.reference.fallback()
		backend = cloud
	} else {
		backend = newReplayBackend(v)
	}
	opts := backend.options()
	reference := newEnd(v)
	if second != nil {
		deployAndNote(v, reference)
		second(v)
	}
	tl := recordDeploy(v, opts, -1)
	reference.noteIDs(v)
	VerifyNoDrift(v)
	reference.capture(v)
	backend.recorded(v, tl, reference)

	cuts := tl.cuts()
	if opts.sampleCuts {
		cuts = sampleCuts(cuts)
	}
	seen := map[string]bool{}
	for _, c := range cuts {
		run := []crashCut{c}
		// Each cloud cut is a deploy of its own: no lost-<k> there.
		if !opts.sampleCuts {
			run = append(run, c.lostTails()...)
		}
		for _, lc := range run {
			key := tl.key(t, lc)
			if seen[key] {
				continue
			}
			seen[key] = true
			t.Run(lc.name, func(t *testing.T) {
				rule := ""
				for _, name := range append([]string{c.name, lc.name}, lc.lostCuts...) {
					if rule == "" {
						rule = v.ExcludedBy("SUBTEST=" + name)
					}
				}
				if rule != "" {
					t.Skipf("excluded by EnvMatrixExclude.%s", rule)
				}
				runAfterCrash(v.WithT(t), backend, lc, reference)
			})
		}
	}
	backend.finish(v)
}

// crashBackend is how the backend gets to a cut: the one step in which the crashed suites differ
// between the fake server (replayBackend) and a real workspace (cloudBackend).
type crashBackend interface {
	options() crashOptions
	// recorded is told the reference deploy's timeline and end once the end is captured.
	recorded(v Variant, tl *timeline, reference *end)
	// reachCut makes the backend what a process that died at c left, and returns the timeline of
	// the deploy that died there, whose events give the WAL and the local files at the cut, and the
	// end to note the run's ids in.
	reachCut(v Variant, c crashCut) (*timeline, *end)
	// finish leaves v with the workspace and the local files the harness cleans up after the suite.
	finish(v Variant)
}

// crashOptions are what the crashed suites do differently on cloud.
type crashOptions struct {
	// recording is the recorded fake workspace the deploys run in: its recording orders the events.
	// Without one (on cloud) the events are ordered as they come, only node writes and WAL changes
	// count, and a node write sent again right after itself is a retry, not an event: the workspace
	// answers file uploads with errors the CLI retries, so their number differs between runs.
	recording *testserver.FakeWorkspace
	// sampleCuts runs only the cuts after each node's first write and first WAL line (sampleCuts).
	sampleCuts bool
}

// replayBackend rebuilds a cut on a new fake server: the reference's recording replayed up to the
// cut, reads included. The replay is deterministic, so the reference's events give the WAL and the
// local files.
type replayBackend struct {
	ws        *testserver.FakeWorkspace
	reference *timeline
}

func newReplayBackend(v Variant) *replayBackend {
	ws := v.RecordNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()
	return &replayBackend{ws: ws}
}

func (b *replayBackend) options() crashOptions { return crashOptions{recording: b.ws} }

func (b *replayBackend) recorded(_ Variant, tl *timeline, _ *end) { b.reference = tl }

func (b *replayBackend) reachCut(v Variant, c crashCut) (*timeline, *end) {
	v.UseReplayedWorkspace(b.reference.recording, b.reference.requestsAt(c))
	return b.reference, newEnd(v)
}

// finish gives the harness, which destroys the bundle at the end in the reference workspace, the
// reference's local files back.
func (b *replayBackend) finish(v Variant) { restoreLocalFiles(v, b.reference.endFiles) }

func runAfterCrash(v Variant, backend crashBackend, c crashCut, reference *end) {
	t := v.T()
	tl, got := backend.reachCut(v, c)
	wal, files := tl.crashState(t, c)
	restoreLocalFiles(v, files)
	store := dstate.NewMemoryWALStore()
	for path, data := range wal {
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
	got.noteIDs(v)
	if planJSON, planErr, err := v.RunCLI("bundle", "plan", "-o", "json"); err != nil {
		t.Errorf("the plan after the deploy failed:\n%s%s", planJSON, planErr)
	} else {
		assert.Empty(t, planChanges(planJSON), "drift after the deploy")
	}
	got.capture(v)
	assertSameEnd(t, reference, got)
}

// timeline is a deploy's events, in order.
type timeline struct {
	recording testserver.Recording
	events    []timelineEvent
	// startFiles and endFiles are the local files before and after the deploy.
	startFiles map[string][]byte
	endFiles   map[string][]byte
}

type timelineEvent struct {
	name string
	// requests is how many requests the workspace had handled when the event happened, or with
	// no recording (crashOptions), how many node writes.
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

// crashCut is a point between two events where the process died, named after the event before it.
type crashCut struct {
	name string
	// after is the event before the cut, nil at the start.
	after *timelineEvent
	// crashCounts counts the events before the cut.
	crashCounts
	// entryCuts names, for each entry line of the WAL at the cut, the cut just before the line.
	entryCuts []string
	// lost is how many of the WAL's last entry lines a lost-<k> cut dropped, and lostCuts names
	// the cuts just before them.
	lost     int
	lostCuts []string
}

// crashCounts counts a deploy's events by kind. The counts of the events before a cut tell the cut
// apart from every other: each event adds one.
type crashCounts struct {
	writes, walChanges, localChanges int
}

func (n *crashCounts) add(e timelineEvent) {
	switch {
	case e.localFiles:
		n.localChanges++
	case e.wal != nil:
		n.walChanges++
	default:
		n.writes++
	}
}

// cuts returns a cut before every event and one after the last.
func (tl *timeline) cuts() []crashCut {
	cuts := []crashCut{{name: "deploy/start"}}
	var n crashCounts
	var entryCuts []string
	walLen := map[string]int{}
	for i := range tl.events {
		e := &tl.events[i]
		switch {
		case e.wal == nil:
		case e.wal.remove:
			delete(walLen, e.wal.path)
			entryCuts = nil
		default:
			// Each write after the header is one entry line.
			if walLen[e.wal.path] > 0 {
				entryCuts = append(slices.Clip(entryCuts), cuts[len(cuts)-1].name)
			}
			walLen[e.wal.path] += len(e.wal.data)
		}
		n.add(*e)
		cuts = append(cuts, crashCut{name: e.name, after: e, crashCounts: n, entryCuts: entryCuts})
	}
	return cuts
}

// sampleCuts returns the cuts right after each node's first write and first WAL line.
func sampleCuts(cuts []crashCut) []crashCut {
	var out []crashCut
	seen := map[string]bool{}
	for _, c := range cuts {
		if c.after == nil || c.after.localFiles {
			continue
		}
		node, event, _ := strings.Cut(c.name, "/")
		kind := "write"
		if c.after.wal != nil {
			kind = "wal"
		}
		if node == "deploy" || seen[node+"/"+kind] || (kind == "wal" && !strings.HasPrefix(event, "wal-")) {
			continue
		}
		seen[node+"/"+kind] = true
		out = append(out, c)
	}
	return out
}

// requestsAt returns how many of the recording's requests the backend handled at c: those before
// the event after the cut.
func (tl *timeline) requestsAt(c crashCut) int {
	if i := c.writes + c.walChanges + c.localChanges; i < len(tl.events) {
		return tl.events[i].requests
	}
	return len(tl.recording.Requests)
}

// at returns the WALs, by path, and the local files a process that died at c left: the WAL lines
// written so far, and the local files right after the event before the cut.
func (tl *timeline) at(t *testing.T, c crashCut) (map[string][]byte, map[string][]byte) {
	wal, files := map[string][]byte{}, tl.startFiles
	var n crashCounts
	for i, e := range tl.events {
		if n == c.crashCounts {
			return wal, files
		}
		n.add(e)
		require.Truef(t, n.writes <= c.writes && n.walChanges <= c.walChanges && n.localChanges <= c.localChanges,
			"event %d: the deploy got to the cut's events in another order than the reference:%s", i, tl.describe())
		switch {
		case e.wal == nil:
		case e.wal.remove:
			delete(wal, e.wal.path)
		default:
			wal[e.wal.path] = append(wal[e.wal.path], e.wal.data...)
		}
		files = e.files
	}
	require.Equalf(t, c.crashCounts, n, "the deploy stopped before the cut:%s", tl.describe())
	return wal, files
}

// crashState is at, with the WAL's last c.lost entry lines dropped. The header line stays: a lost
// header is a corrupted WAL, another case.
func (tl *timeline) crashState(t *testing.T, c crashCut) (map[string][]byte, map[string][]byte) {
	wal, files := tl.at(t, c)
	if c.lost > 0 {
		require.Lenf(t, wal, 1, "a lost-<k> cut needs one WAL")
		for path, data := range wal {
			header, entries := splitWAL(data)
			wal[path] = slices.Concat(header, bytes.Join(entries[:len(entries)-c.lost], nil))
		}
	}
	return wal, files
}

// lostTails returns the cut with the WAL's last k entry lines dropped, for k = 1, 2, 3 and all.
func (c crashCut) lostTails() []crashCut {
	var out []crashCut
	n := len(c.entryCuts)
	for _, k := range []int{1, 2, 3, n} {
		if k == 0 || k > n || slices.ContainsFunc(out, func(lc crashCut) bool { return lc.lost == k }) {
			continue
		}
		lc := c
		lc.name, lc.lost, lc.lostCuts = fmt.Sprintf("%s/lost-%d", c.name, k), k, c.entryCuts[n-k:]
		out = append(out, lc)
	}
	return out
}

// key identifies what a cut leaves: two cuts with the same backend writes, WAL and local files are
// one case. A read replayed or not changes nothing.
func (tl *timeline) key(t *testing.T, c crashCut) string {
	wal, files := tl.crashState(t, c)
	var b strings.Builder
	fmt.Fprintf(&b, "%d\n", c.writes)
	for _, m := range []map[string][]byte{wal, files} {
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

func (tl *timeline) describe() string {
	var b strings.Builder
	for i, e := range tl.events {
		fmt.Fprintf(&b, "\n%d %s", i, e.name)
	}
	return b.String()
}

// recordDeploy runs a deploy and returns its timeline. With limit >= 0 the process dies after
// limit writes: the next write and every request after it fail, so that no state upload lets the
// next deploy pull the finished state instead of recovering.
func recordDeploy(v Variant, opts crashOptions, limit int) *timeline {
	t := v.T()
	ws := opts.recording
	r := &timelineRecorder{v: v, ws: ws, limit: limit}
	store := dstate.NewMemoryWALStore()
	v.SetWALStore(&recordingWALStore{WALStore: store, recorder: r})
	faults := v.RequestFaults()
	faults.SetInterceptor(r)
	start := 0
	if ws != nil {
		start = len(ws.Recording().Requests)
	}
	startFiles := snapshotLocalFiles(v)
	if limit < 0 {
		v.MustCLI("bundle", "deploy", "--auto-approve")
	} else {
		stdout, stderr, err := v.RunCLI("bundle", "deploy", "--auto-approve")
		AssertNoPanicOrInternalError(t, stdout+stderr, err)
	}
	faults.SetInterceptor(nil)
	v.SetWALStore(store)

	tl := &timeline{startFiles: startFiles, endFiles: snapshotLocalFiles(v)}
	r.mu.Lock()
	defer r.mu.Unlock()
	writes := r.writes
	if ws == nil {
		tl.recording = testserver.Recording{Requests: r.requests}
	} else {
		tl.recording = ws.Recording()
		var positions []int
		for i, req := range tl.recording.Requests[start:] {
			if isWrite(req) {
				positions = append(positions, start+i)
			}
		}
		require.Lenf(t, writes, len(positions), "the workspace recorded another number of writes than the deploy sent:\n%s", formatRequests(tl.recording.Requests[start:]))
		// Concurrent writes (file uploads) reach the interceptor in another order than the workspace
		// handled them, so a write may get a neighbor's snapshot. The local files don't change while
		// files upload, so the snapshots are equal.
		for i := range writes {
			writes[i].requests = positions[i]
		}
	}
	// A WAL change made when the workspace had handled n requests comes before the write that
	// was the workspace's request n.
	events := slices.Concat(r.walEvents, writes)
	slices.SortStableFunc(events, func(a, b timelineEvent) int { return a.requests - b.requests })
	// Each event's snapshot is taken just before it and the event changes no local files, so two
	// snapshots that differ mark a change of the local files between their events. Without a
	// recording they are no events: a cut deploy must reach the reference's events in the same
	// order, and when the local files change relative to node writes may differ between cloud runs.
	files := startFiles
	for _, e := range events {
		if ws != nil && !sameFiles(files, e.files) {
			tl.events = append(tl.events, timelineEvent{requests: e.requests, localFiles: true, files: e.files})
		}
		tl.events = append(tl.events, e)
		files = e.files
	}
	if ws != nil && !sameFiles(files, tl.endFiles) {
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

// timelineRecorder notes each event of a deploy with the local files just before it. As the
// RequestInterceptor it sees each write before the backend handles it.
type timelineRecorder struct {
	mu sync.Mutex
	v  Variant
	// ws is crashOptions.recording.
	ws *testserver.FakeWorkspace
	// limit is how many writes get through, or -1 for all (recordDeploy).
	limit int
	// writes are the counted writes, in the order they came, and requests their requests.
	writes    []timelineEvent
	requests  []testserver.RecordedRequest
	walEvents []timelineEvent
	last      map[string][]byte
	failed    bool
}

func (r *timelineRecorder) FaultKind(req testserver.RecordedRequest) string {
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
	if r.ws == nil {
		// The SDK sends a write again after a transient error, and that is no new event. It is
		// checked first, so a cut lets the retries of its last write through.
		if n := len(r.requests); req.Resource != "" && n > 0 && r.requests[n-1].Key == req.Key && bytes.Equal(r.requests[n-1].Body, req.Body) {
			return ""
		}
	}
	if r.limit >= 0 && len(r.writes) >= r.limit {
		r.failed = true
		return lastingFault
	}
	if r.ws == nil && req.Resource == "" {
		return ""
	}
	r.writes = append(r.writes, timelineEvent{requests: len(r.writes), files: r.dedupe(files)})
	r.requests = append(r.requests, req)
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
	requests := 0
	if r.ws != nil {
		requests = len(r.ws.Recording().Requests)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ws == nil {
		requests = len(r.writes)
	}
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
