package invariant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

// The binding suites check that "bundle deployment bind" and "bundle deployment unbind" are
// convergent in face of a crash: when the process dies between any two of the command's writes
// (backend requests, WAL lines, changes of .databricks), re-running the command finishes it, and
// the end is what an uninterrupted command leaves.
//
// Both commands work like the crashed suites' deploys (crashed.go): one reference run of the
// command in a recorded workspace gives the command's timeline, and a subtest per cut rebuilds
// what the dead process left on a new fake server - the recording replayed up to the cut, the WAL
// lines written so far, and .databricks as it was right after the event before the cut. The
// subtest re-runs the command with --force-lock (the dead process still holds the lock) and
// compares the end with the reference.
//
// The reference runs after a deploy of the config, whose end is also the reference of the checks:
//
//   - crashed_bind binds the deployed resource, after an unbind that makes it unmanaged again, as
//     a user adopting a resource does: the deploy's end is what the crashed bind and the deploy
//     after it must leave. A re-run of bind at a cut after the command committed fails with
//     "Resource already managed"; there the end must be what an uninterrupted bind leaves, which
//     binds the one resource and leaves its permissions and grants to the next deploy.
//   - crashed_unbind unbinds the deployed resource. Its reference is the uninterrupted unbind's
//     end: the state without the resource, and the workspace resource still there, untouched.
//     The plan after the recovery must create the resource again (it is no longer managed), and
//     never touch the old one.
//
// A config whose deploy leaves more than one resource (permissions and grants of the bound
// resource aside) is skipped: bind binds one resource, and the deploy after it would create the
// others again.
func CrashedBind(v Variant) {
	runCrashedBinding(v, "bind")
}

// CrashedUnbind is crashed_unbind; see CrashedBind.
func CrashedUnbind(v Variant) {
	runCrashedBinding(v, "unbind")
}

func runCrashedBinding(v Variant, kind string) {
	t := v.T()
	if !v.InProcess() {
		t.Skip("the binding suites need the in-process CLI: its WAL is in memory")
	}
	// As in the crashed suites: the resource key on each request tells which node a write belongs
	// to, and one resource at a time keeps the order of events the same in every run.
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	backend := newReplayBackend(v)

	// The deploy creates the resource the command binds or unbinds, and its end is what the
	// workspace and the state look like when the command starts (and, for bind, what they must
	// look like again once the bound resource is deployed).
	reference := newEnd(v)
	deployAndNote(v, reference)
	VerifyNoDrift(v)
	reference.noteIDs(v)
	reference.capture(v)

	key, id, ok := soleManagedResource(v)
	if !ok {
		t.Skipf("the config must deploy exactly one resource (its permissions and grants aside), state:\n%s", reference.state)
	}
	shortKey := strings.TrimPrefix(key, "resources.")

	var cmd, recovery []string
	// committed is what an uninterrupted command leaves, what every cut's recovery must converge
	// to. For bind the cuts whose recovery runs the deploy again are compared with the deploy's
	// end (reference) instead; see assertBindConverged.
	committed := newEnd(v)
	switch kind {
	case "bind":
		// Bind adopts an existing resource into an unmanaged bundle. The deploy left the resource
		// managed, so the suite unbinds it first: an unbind is the one way to stop managing it that
		// removes it from the state and, under deployment history, from the service. The workspace
		// resource itself stays, with the configuration applied, so the deploy after the recovered
		// bind must leave the deploy's end again.
		v.MustCLI("bundle", "deployment", "unbind", shortKey)
		cmd = []string{"bundle", "deployment", "bind", shortKey, id, "--auto-approve"}
		recovery = []string{"bundle", "deployment", "bind", shortKey, id, "--force-lock", "--auto-approve"}
	case "unbind":
		cmd = []string{"bundle", "deployment", "unbind", shortKey}
		recovery = []string{"bundle", "deployment", "unbind", shortKey, "--force-lock"}
	default:
		t.Fatalf("unknown binding kind %q", kind)
	}

	tl := recordCommand(v, backend.options(), -1, cmd...)
	committed.noteIDs(v)
	committed.capture(v)
	backend.recorded(v, tl, committed)

	for _, c := range tl.cuts() {
		t.Run(c.name, func(t *testing.T) {
			if rule := v.ExcludedBy("SUBTEST=" + c.name); rule != "" {
				t.Skipf("excluded by EnvMatrixExclude.%s", rule)
			}
			runAfterBindingCrash(v.WithT(t), backend, c, recovery, reference, committed, kind, key, id)
		})
	}
	backend.finish(v)
}

// runAfterBindingCrash rebuilds the cut, re-runs the command and checks that it converged. bind
// and unbind differ in what a converged end is; see assertBindConverged and
// assertUnbindConverged.
func runAfterBindingCrash(v Variant, backend crashBackend, c crashCut, recovery []string, reference, committed *end, kind, key, id string) {
	t := v.T()
	tl, _ := backend.reachCut(v, c)
	wal, files := tl.at(t, c)
	restoreLocalFiles(v, files)
	store := newMemoryWALStore(t, wal)
	v.SetWALStore(store)

	stdout, stderr, err := v.RunCLI(recovery...)
	AssertNoPanicOrInternalError(t, stdout+stderr, err)

	got := newEnd(v)
	if kind == "bind" {
		assertBindConverged(v, err, stdout+stderr, reference, committed, got, key, id)
	} else {
		assertUnbindConverged(v, err, stdout+stderr, committed, got, key)
	}
}

// assertBindConverged checks the recovery of an interrupted or crashed bind. A re-run of bind
// that finds the binding already committed fails with ErrResourceAlreadyBound; there the end must
// be what an uninterrupted bind leaves. Otherwise the re-run binds, and the deploy after it must
// leave the deploy's end.
func assertBindConverged(v Variant, err error, output string, reference, committed, got *end, key, id string) {
	t := v.T()
	if err != nil {
		require.Containsf(t, output, "Resource already managed",
			"the bind after the crash failed with something else than the binding it already committed:\n%s", output)
		require.Truef(t, stateWritten(v), "the bind after the crash failed, and no state was committed:\n%s", output)
		noteBindIDs(v, got, key)
		require.Equalf(t, id, got.ids[key], "the state holds another id for %s than the crashed bind committed:\n%s", key, output)
		got.capture(v)
		assertSameEnd(t, committed, got)
		return
	}
	noteBindIDs(v, got, key)
	require.Equalf(t, id, got.ids[key], "the state holds another id for %s after the bind recovered the crash", key)
	// A bind alone leaves drift by design: it binds one resource, and the plan may still update it
	// and create its permissions. The deploy after it must converge; the checks below are that.
	deployAndNote(v, got)
	VerifyNoDrift(v)
	got.noteIDs(v)
	require.Equalf(t, id, got.ids[key], "the deploy after the recovered bind changed the id of %s", key)
	got.capture(v)
	assertSameEnd(t, reference, got)
}

// assertUnbindConverged checks the recovery of an interrupted or crashed unbind: the state must
// not name the resource anymore, the plan must create it again (it is no longer managed), and the
// workspace must be as the uninterrupted unbind left it - the resource still there, untouched.
func assertUnbindConverged(v Variant, err error, output string, committed, got *end, key string) {
	t := v.T()
	require.NoErrorf(t, err, "the unbind after the crash failed:\n%s", output)
	// The setup deploy noted the ids the state held before the recovery unbound the resource; the
	// end of an unbind holds none, so they must go.
	got.ids = map[string]string{}
	require.NotContainsf(t, readStateKeys(v), key, "the unbind after the crash left %s in the state:\n%s", key, output)
	require.NotContainsf(t, readStateKeys(v), key+".permissions", "the unbind after the crash left %s.permissions in the state", key)
	require.NotContainsf(t, readStateKeys(v), key+".grants", "the unbind after the crash left %s.grants in the state", key)
	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	plan := decodeInterruptedPlan(t, planJSON)
	require.Equalf(t, "create", plan.Plan[key].Action,
		"after the unbind recovered the crash, the plan must create %s again (the resource is no longer managed):\n%s", key, planJSON)
	got.noteIDs(v)
	got.capture(v)
	assertSameEnd(t, committed, got)
}

// noteBindIDs notes the ids of the state and drops the ids of the permissions and grants the bind
// left out: the ends this check compares (an uninterrupted bind's) hold none, so their ids must
// go, or the placeholders the two ends normalize the same object ids into would differ.
func noteBindIDs(v Variant, got *end, key string) {
	got.noteIDs(v)
	delete(got.ids, key+".permissions")
	delete(got.ids, key+".grants")
}

// newMemoryWALStore holds wal, by path, as a dead process left it.
func newMemoryWALStore(t *testing.T, wal map[string][]byte) *dstate.MemoryWALStore {
	store := dstate.NewMemoryWALStore()
	for path, data := range wal {
		require.NoError(t, store.WriteFile(path, data))
	}
	return store
}

func readStateKeys(v Variant) []string {
	var db struct {
		State map[string]json.RawMessage `json:"state"`
	}
	require.NoError(v.T(), json.Unmarshal(readState(v), &db))
	keys := make([]string, 0, len(db.State))
	for key := range db.State {
		keys = append(keys, key)
	}
	return keys
}

// soleManagedResource returns the one resource of the state, by key and id, when the state holds
// exactly one resource and, beside it, only its permissions or grants.
func soleManagedResource(v Variant) (key, id string, ok bool) {
	var db struct {
		State map[string]struct {
			ID string `json:"__id__"`
		} `json:"state"`
	}
	raw, err := os.ReadFile(statePath(v))
	if err != nil {
		return "", "", false
	}
	if json.Unmarshal(raw, &db) != nil {
		return "", "", false
	}
	var bases []string
	for key := range db.State {
		rest, found := strings.CutPrefix(key, "resources.")
		if !found {
			return "", "", false
		}
		// A base key is resources.<group>.<name>; a sub-resource's name carries the parent's
		// suffix, as resources.jobs.foo.permissions does.
		_, name, hasDot := strings.Cut(rest, ".")
		if hasDot && !strings.Contains(name, ".") {
			bases = append(bases, key)
		}
	}
	if len(bases) != 1 {
		return "", "", false
	}
	base := bases[0]
	for key := range db.State {
		if key == base {
			continue
		}
		suffix, found := strings.CutPrefix(key, base+".")
		if !found || (suffix != "permissions" && suffix != "grants") {
			return "", "", false
		}
	}
	entry := db.State[base]
	if entry.ID == "" {
		return "", "", false
	}
	return base, entry.ID, true
}

// The interrupted binding suites (interrupted_bind, interrupted_unbind) check that bind and
// unbind are convergent in face of a lasting backend error: the command fails at one of its
// requests (or right after the backend applied it), every later request of the command fails
// without applying, and re-running the command finishes it, to the end an uninterrupted command
// leaves. They are the binding counterpart of the interrupted_create and interrupted_update
// suites, which do the same for a deploy; see interrupted.go.
//
// The steps come from one recorded reference run of the command: its requests, named by method
// and path and deduplicated as changeSteps is (a repeated poll is one step). A step that is a
// read only runs "before": the request fails without applying, as a read changes nothing. A
// write runs "before" and "after": in the latter the backend applies it and the CLI sees a 502,
// as when a gateway times out. Every later request of the command fails with the same 502.
//
// A subtest re-runs the whole setup in a new workspace: a deploy of the config, and, for bind,
// the unbind that makes the resource unmanaged. Then the interrupted command runs, the re-run
// with --force-lock recovers, and assertBindConverged or assertUnbindConverged checks the end.
func InterruptedBind(v Variant) {
	runInterruptedBinding(v, "bind")
}

// InterruptedUnbind is interrupted_unbind; see InterruptedBind.
func InterruptedUnbind(v Variant) {
	runInterruptedBinding(v, "unbind")
}

func runInterruptedBinding(v Variant, binding string) {
	t := v.T()
	faults := v.RequestFaults()
	require.NotNil(t, faults, "the interrupted binding suites need the fake server")
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")

	// The reference deploy's end, and the steps and the committed end from one recorded reference
	// run of the command.
	ws := v.RecordNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()
	reference := newEnd(v)
	deployAndNote(v, reference)
	VerifyNoDrift(v)
	reference.noteIDs(v)
	reference.capture(v)

	key, id, ok := soleManagedResource(v)
	if !ok {
		t.Skipf("the config must deploy exactly one resource (its permissions and grants aside), state:\n%s", reference.state)
	}
	shortKey := strings.TrimPrefix(key, "resources.")

	var cmd, recovery []string
	switch binding {
	case "bind":
		v.MustCLI("bundle", "deployment", "unbind", shortKey)
		cmd = []string{"bundle", "deployment", "bind", shortKey, id, "--auto-approve"}
		recovery = []string{"bundle", "deployment", "bind", shortKey, id, "--force-lock", "--auto-approve"}
	case "unbind":
		cmd = []string{"bundle", "deployment", "unbind", shortKey}
		recovery = []string{"bundle", "deployment", "unbind", shortKey, "--force-lock"}
	default:
		t.Fatalf("unknown binding kind %q", binding)
	}
	start := len(ws.Recording().Requests)
	tl := recordCommand(v, crashOptions{recording: ws}, -1, cmd...)
	committed := newEnd(v)
	committed.noteIDs(v)
	committed.capture(v)
	requests := tl.recording.Requests[start:]

	normalize := pathNormalizer(v.UniqueName())
	for _, step := range commandSteps(requests, normalize) {
		t.Run(step.name, func(t *testing.T) {
			kinds := []string{testserver.FaultBadGateway, testserver.FaultBadGatewayLate}
			if step.read {
				kinds = kinds[:1]
			}
			for _, faultKind := range kinds {
				when := "before"
				if testserver.FaultRunsHandler(faultKind) {
					when = "after"
				}
				t.Run(when, func(t *testing.T) {
					if rule := v.ExcludedBy("SUBTEST=" + step.name + "/" + when); rule != "" {
						t.Skipf("excluded by EnvMatrixExclude.%s", rule)
					}
					runInterruptedBindingStep(v.WithT(t), faultKind, step, cmd, recovery, reference, committed, binding, key, id)
				})
			}
		})
	}
	// The harness destroys the bundle at the end; give it a fresh bundle dir and workspace, as
	// runInterruptedSuite does, so the debris of the last subtest is not its problem.
	useNewBundle(v)
}

// runInterruptedBindingStep runs one step's subtest: the setup in a new workspace, the command
// interrupted at the step, the recovery, and the convergence checks. The setup's deploy and
// unbind run with the interceptor unset, so only the command under test is faulted.
func runInterruptedBindingStep(v Variant, faultKind string, step cmdStep, cmd, recovery []string, reference, committed *end, binding, key, refID string) {
	t := v.T()
	useNewBundle(v)
	// The faults belong to the variant's workspace, and the new bundle got a new one.
	faults := v.RequestFaults()
	got := newEnd(v)
	deployAndNote(v, got)
	// The new workspace gave the resource a new id, so the command under test binds that one; the
	// reference run's id (refID) is only for the ends the checks compare.
	id := refID
	if binding == "bind" {
		id = got.ids[key]
		v.MustCLI("bundle", "deployment", "unbind", strings.TrimPrefix(key, "resources."))
		cmd = []string{"bundle", "deployment", "bind", strings.TrimPrefix(key, "resources."), id, "--auto-approve"}
		recovery = []string{"bundle", "deployment", "bind", strings.TrimPrefix(key, "resources."), id, "--force-lock", "--auto-approve"}
	}
	fault := &commandFault{step: step, kind: faultKind, normalize: pathNormalizer(v.UniqueName())}
	faults.SetInterceptor(fault)
	stdout, stderr, err := v.RunCLI(cmd...)
	faults.SetInterceptor(nil)
	AssertNoPanicOrInternalError(t, stdout+stderr, err)
	require.Truef(t, fault.fired(), "the command sent no request matching %s (%s):\n%s%s", step.name, step.key, stdout, stderr)

	// The recovery runs with whatever the interrupted command left behind - for bind, possibly a
	// temp state and its WAL. Getting past that is part of the convergence.
	rout, rstderr, rerr := v.RunCLI(recovery...)
	AssertNoPanicOrInternalError(t, rout+rstderr, rerr)
	if binding == "bind" {
		assertBindConverged(v, rerr, rout+rstderr, reference, committed, got, key, id)
	} else {
		assertUnbindConverged(v, rerr, rout+rstderr, committed, got, key)
	}
}

// cmdStep is a request the command sends, as the reference run sent it.
type cmdStep struct {
	// name is the subtest name, such as jobs-create.
	name string
	// key is the request's method and normalized path. It is the same in every run.
	key string
	// occurrence counts the requests with this key up to and including this one, from 1.
	occurrence int
	// read is true for a GET or HEAD.
	read bool
}

// commandSteps returns the steps of the command's requests, in order: the distinct requests of
// the reference run. A repeated request, such as a poll, is one step: its first occurrence.
// Writes of workspace files are not steps: they change only the deployment's files, as in
// changeSteps.
func commandSteps(requests []testserver.RecordedRequest, normalize func(string) string) []cmdStep {
	var steps []cmdStep
	seen := map[string]int{}
	stepped := map[string]bool{}
	names := map[string]bool{}
	for _, r := range requests {
		if isWorkspaceFileRequest(r.Path) {
			continue
		}
		key := r.Method + " " + normalize(r.Path)
		seen[key]++
		if stepped[key] {
			continue
		}
		stepped[key] = true
		steps = append(steps, cmdStep{
			name:       uniqueStepName(names, stepName(normalize(r.Path)), r.Method),
			key:        key,
			occurrence: seen[key],
			read:       r.Method == http.MethodGet || r.Method == http.MethodHead,
		})
	}
	return steps
}

// commandFault is the testserver.RequestInterceptor that interrupts the command at step. It
// matches the requests by method and path, and fails every request after the step's with
// lastingFault.
type commandFault struct {
	mu        sync.Mutex
	step      cmdStep
	kind      string
	normalize func(string) string
	// seen counts the requests that match step, until the fault starts.
	seen int
	// failed holds the keys of the requests the fault failed, in order.
	failed []string
}

func (f *commandFault) String() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fmt.Sprintf("a backend error on %s (%s at %s, failed %v)", f.step.name, f.kind, f.step.key, f.failed)
}

// FaultKind returns the fault for r, or "" to let it through. It fails nothing before the step's
// request. It fails that request with kind, and every later request with lastingFault.
func (f *commandFault) FaultKind(r testserver.RecordedRequest) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.failed) > 0 {
		f.failed = append(f.failed, r.Key)
		return lastingFault
	}
	if r.Method+" "+f.normalize(r.Path) != f.step.key {
		return ""
	}
	f.seen++
	if f.seen < f.step.occurrence {
		return ""
	}
	f.failed = append(f.failed, r.Key)
	return f.kind
}

func (f *commandFault) Responded(testserver.RecordedRequest) {}

func (f *commandFault) fired() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.failed) > 0
}
