package invariant

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

// The outcomes of a real-crash case.
const (
	// OutcomeOK: the recovery deploy left the same end as the reference deploy.
	OutcomeOK = "ok"
	// OutcomeDiverged: a recovery deploy succeeded, but the plan after it isn't empty or the end
	// differs from the reference.
	OutcomeDiverged = "diverged"
	// OutcomeUndeployable: every recovery deploy failed.
	OutcomeUndeployable = "undeployable"
	// OutcomeHarness: the case failed before it could tell, such as a v1 deploy that failed.
	OutcomeHarness = "harness"
	// OutcomeNotKilled: the deploy finished before the kill point, so the case tested no crash:
	// a random time past this run's end, or a breakpoint at a write this run didn't send.
	OutcomeNotKilled = "not-killed"
)

// The kinds of kill point. The breakpoints kill when the n-th write of the deploy reaches the
// testserver: before the handler runs, so the backend never applies it, or after, so it is applied
// and the CLI never sees the response. A random time kills between requests too: mid-WAL write,
// in finalize, while the lock or the local files change.
const (
	KillBeforeWrite = "before-write"
	KillAfterWrite  = "after-write"
	KillRandomTime  = "random-time"
)

// recoveryAttempts is how many recovery deploys a case runs before it calls the bundle
// undeployable, as a user would retry.
const recoveryAttempts = 3

// RealCrashOptions select the cases of RealCrash.
type RealCrashOptions struct {
	// Update crashes the deploy of the config with the "# CAN_REMOVE" fields dropped, after a
	// deploy of the full config, as CrashedUpdate does.
	Update bool
	// Cases is the number of cases per variant, each with a seed drawn from Seed and the variant.
	Cases int
	Seed  uint64
	// Case, if not zero, is the seed of the only case to run, from a record.
	Case uint64
	Log  *RealCrashLog
}

// RealCrash returns a suite that checks the invariant of CrashedCreate (or CrashedUpdate) with
// real crashes: it runs the CLI binary and kills its process group with SIGKILL, then deploys with
// --force-lock until a deploy succeeds or recoveryAttempts fail, and compares the end with the
// reference deploy's (endDiff). The WAL is the file the binary writes.
//
// Every case is a subtest named by its seed, in a new workspace of the shared loopback server, with
// .databricks cleared. A case that is neither ok nor not-killed writes a record (RealCrashLog) and
// fails.
func RealCrash(opts RealCrashOptions) Suite {
	return func(v Variant) {
		runRealCrash(v, opts)
	}
}

func runRealCrash(v Variant, opts RealCrashOptions) {
	t := v.T()
	if v.CLICommand() == nil {
		t.Skip("the real-crash suites run a CLI binary")
	}
	if !canKillProcessGroup {
		t.Skip("killing a process group needs Unix")
	}
	if opts.Update && !strings.Contains(readConfig(v), "# CAN_REMOVE") {
		t.Skip("the config tags no field # CAN_REMOVE")
	}
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	// As in CrashedCreate: the deploy does things in the same order in every run, so a breakpoint
	// names the same write.
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")

	ref := realCrashReference(v, opts.Update)
	t.Logf("reference deploy: %d writes in %s", len(ref.writes), ref.duration)

	seeds := []uint64{opts.Case}
	if opts.Case == 0 {
		seeds = caseSeeds(opts.Seed, v.T().Name(), opts.Cases)
	}
	for _, seed := range seeds {
		c := newCrashCase(seed, ref)
		rec := &RealCrashRecord{
			Variant: t.Name(),
			Config:  v.InputConfig(),
			Update:  opts.Update,
			Seed:    seed,
			Kill:    c.String(),
			Outcome: OutcomeHarness,
			Cause:   "the case failed before its outcome was known",
		}
		files := map[string][]byte{}
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			runRealCrashCase(v.WithT(t), opts, c, ref, rec, files)
		})
		rec.Time = time.Now().UTC().Format(time.RFC3339)
		if rec.Outcome != OutcomeOK && rec.Outcome != OutcomeNotKilled {
			opts.Log.write(t, rec, files)
		}
		opts.Log.add(t, rec)
	}
	// The cases cleared the reference's local files from the shared bundle dir, and the last case may have
	// left its workspace undeployable: RunSuite's cleanup destroys a fresh bundle instead.
	prepareRealCrashCase(v, false, nil)
}

// caseSeeds draws n case seeds from seed and the variant's name, so that each variant of a run
// gets other cases.
func caseSeeds(seed uint64, variant string, n int) []uint64 {
	h := fnv.New64a()
	h.Write([]byte(variant))
	r := rand.New(rand.NewPCG(seed, h.Sum64()))
	seeds := make([]uint64, n)
	for i := range seeds {
		// Zero means "no case" in RealCrashOptions.Case.
		for seeds[i] == 0 {
			seeds[i] = r.Uint64()
		}
	}
	return seeds
}

// realCrashRef is the reference deploy of a variant.
type realCrashRef struct {
	end *end
	// writes are the names of its writes, in the order they reached the server.
	writes   []string
	duration time.Duration
	// statePath is the workspace dir of the remote state, for the records.
	statePath string
}

// crashCase is where a case kills the deploy.
type crashCase struct {
	kind string
	// write is the 1-based number of the write a breakpoint kills at in the reference deploy, and
	// name its name, which the breakpoint matches.
	write int
	name  string
	// fraction is where a random-time kill lands, as a share of the reference deploy's duration, so
	// that a seed picks about the same point on another machine; delay is that share here.
	fraction float64
	delay    time.Duration
}

func newCrashCase(seed uint64, ref *realCrashRef) crashCase {
	r := rand.New(rand.NewPCG(seed, 0))
	kinds := []string{KillBeforeWrite, KillAfterWrite, KillRandomTime}
	c := crashCase{kind: kinds[r.IntN(len(kinds))]}
	if len(ref.writes) == 0 {
		c.kind = KillRandomTime
	}
	if c.kind == KillRandomTime {
		c.fraction = r.Float64()
		c.delay = time.Duration(c.fraction * float64(ref.duration))
		return c
	}
	// Sorted: concurrent file uploads reach the server in another order every run, and a replay
	// must pick the same write.
	writes := slices.Sorted(slices.Values(ref.writes))
	c.name = writes[r.IntN(len(writes))]
	c.write = 1 + slices.Index(ref.writes, c.name)
	return c
}

func (c crashCase) String() string {
	if c.kind == KillRandomTime {
		return fmt.Sprintf("%s %.3f (%s)", c.kind, c.fraction, c.delay.Round(time.Millisecond))
	}
	return fmt.Sprintf("%s %d (%s)", c.kind, c.write, c.name)
}

// prepareRealCrashCase points v at a new workspace with a fresh bundle dir, and with update set,
// deploys the config, notes its ids in e and drops its "# CAN_REMOVE" fields.
func prepareRealCrashCase(v Variant, update bool, e *end) {
	v.UseNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()
	if update {
		v.MustCLI("bundle", "deploy", "--auto-approve")
		// What the update deletes is named by its first ids, as in CrashedUpdate.
		e.noteIDs(v)
		StripCanRemoveFields(v)
	}
}

func realCrashReference(v Variant, update bool) *realCrashRef {
	t := v.T()
	ref := &realCrashRef{end: newEnd()}
	prepareRealCrashCase(v, update, ref.end)
	if update {
		VerifyUpdate(v)
	}
	run := startKillable(v, "bundle", "deploy", "--auto-approve")
	ic := newCrashInterceptor(v, crashCase{}, run)
	faults := v.RequestFaults()
	faults.SetInterceptor(ic)
	run.start()
	faults.SetInterceptor(nil)
	require.NoErrorf(t, run.err, "the reference deploy failed:\n%s", run.output.String())

	ref.writes, ref.duration = ic.names, run.duration
	var validated struct {
		Workspace struct {
			StatePath string `json:"state_path"`
		} `json:"workspace"`
	}
	require.NoError(t, json.Unmarshal([]byte(v.MustCLI("bundle", "validate", "-o", "json")), &validated))
	ref.statePath = validated.Workspace.StatePath
	ref.end.noteIDs(v)
	VerifyNoDrift(v)
	ref.end.capture(v)

	// The first deploy of a variant runs cold (the binary, Python imports), so random times are
	// drawn from the faster of two; otherwise many land after a case's deploy finished.
	prepareRealCrashCase(v, update, newEnd())
	again := startKillable(v, "bundle", "deploy", "--auto-approve")
	again.start()
	require.NoErrorf(t, again.err, "the second reference deploy failed:\n%s", again.output.String())
	ref.duration = min(ref.duration, again.duration)
	return ref
}

// runRealCrashCase runs case c and sets rec's outcome. files gets what the case left, for the record.
func runRealCrashCase(v Variant, opts RealCrashOptions, c crashCase, ref *realCrashRef, rec *RealCrashRecord, files map[string][]byte) {
	t := v.T()
	defer func() {
		switch rec.Outcome {
		case OutcomeOK, OutcomeNotKilled:
		case OutcomeHarness:
			// The test already failed, with the reason.
		default:
			files["backend-end.json"] = v.WorkspaceSnapshot()
			addRemoteState(v, ref.statePath, "remote-state-end", files)
			t.Errorf("%s: %s", rec.Outcome, rec.Cause)
		}
	}()
	var got *end
	var run *killableProcess
	var ic *crashInterceptor
	delay := c.delay
	for attempt := 1; ; attempt++ {
		rec.Attempts = attempt
		got = newEnd()
		prepareRealCrashCase(v, opts.Update, got)
		run, ic = crashDeploy(v, c, delay)
		if run.timedOut() {
			t.Fatalf("the killed CLI did not exit in a minute:\n%s", run.output.String())
		}
		if run.err != nil && !run.killSent() {
			t.Fatalf("the deploy failed before the kill point:\n%s", run.output.String())
		}
		if run.killed() || c.kind != KillRandomTime || attempt == notKilledRetries+1 {
			break
		}
		// The deploy was faster than the reference: kill at the same share of this run's time.
		delay = time.Duration(c.fraction * float64(run.duration))
		rec.Kill = fmt.Sprintf("%s, attempt %d at %s", c, attempt+1, delay.Round(time.Millisecond))
	}
	rec.Killed = run.killed()
	if !rec.Killed {
		rec.Outcome, rec.Cause = OutcomeNotKilled, ""
		return
	}
	rec.Writes = len(ic.names)
	if len(ic.names) > 0 {
		rec.LastWrite = ic.names[len(ic.names)-1]
	}
	rec.Event = nearestEvent(c, ic)
	// Other rules skip cuts for speed: a failure there is not a known bug.
	if rule := v.ExcludedBy("SUBTEST=" + rec.Event); rec.Event != "" && (strings.HasPrefix(rule, "create_not_recorded_") || strings.HasPrefix(rule, "bug_")) {
		rec.Known = rule
	}

	files["crash.txt"] = run.output.Bytes()
	files["backend-at-crash.json"] = v.WorkspaceSnapshot()
	for rel, data := range snapshotLocalFiles(v) {
		files[filepath.Join("databricks-at-crash", rel)] = data
	}
	addRemoteState(v, ref.statePath, "remote-state-at-crash", files)

	var recovered bool
	// A panic or an internal error is a bug even if a later attempt succeeds, as in the crashed
	// suites (AssertNoPanicOrInternalError).
	var crashed string
	for i := 1; i <= recoveryAttempts && !recovered; i++ {
		stdout, stderr, err := v.RunCLI("bundle", "deploy", "--force-lock", "--auto-approve")
		rec.Recoveries = i
		out := stdout + stderr
		files[fmt.Sprintf("recovery-%d.txt", i)] = []byte(out)
		if err != nil && v.Context().Err() != nil {
			t.Fatalf("the variant's deadline killed recovery deploy %d: %s", i, v.Context().Err())
		}
		// The CLI recovers a panic and prints "Panic Payload: <value>" without "panic:".
		if crashed == "" && (strings.Contains(out, "panic:") || strings.Contains(out, "Panic Payload:") || strings.Contains(out, "internal error")) {
			crashed = fmt.Sprintf("recovery deploy %d: %s", i, firstLine(out, "panic:", "Panic Payload:", "Error:"))
		}
		if err != nil {
			rec.Cause = "recovery deploy failed: " + firstLine(out, "Error:")
		} else {
			recovered = true
		}
	}
	if crashed != "" {
		rec.Cause = crashed
	}
	if !recovered {
		rec.Outcome = OutcomeUndeployable
		return
	}
	rec.Outcome = OutcomeDiverged
	if crashed != "" {
		return
	}

	stdout, stderr, err := v.RunCLI("bundle", "plan", "-o", "json")
	files["plan.json"] = []byte(stdout + stderr)
	if err != nil {
		rec.Cause = "plan after recovery failed: " + firstLine(stdout+stderr, "Error:")
		return
	}
	if changes := planChanges(stdout); len(changes) > 0 {
		rec.Cause = "plan after recovery: " + strings.Join(changes, ", ")
		return
	}
	if _, err := os.Stat(statePath(v)); err != nil {
		rec.Cause = "no state after recovery"
		return
	}
	got.noteIDs(v)
	got.capture(v)
	if diff := endDiff(ref.end, got); diff != "" {
		files["end.diff"] = []byte(diff)
		rec.Cause = "end differs: " + firstLine(diff, "-", "+")
		return
	}
	rec.Outcome, rec.Cause = OutcomeOK, ""
}

// addRemoteState adds the files of the remote state dir under dir in files: the workspace snapshot
// leaves workspace files out.
func addRemoteState(v Variant, statePath, dir string, files map[string][]byte) {
	export := filepath.Join(v.T().TempDir(), dir)
	stdout, stderr, err := v.RunCLI("workspace", "export-dir", statePath, export)
	if err != nil {
		files[dir+".txt"] = []byte(stdout + stderr)
		return
	}
	require.NoError(v.T(), filepath.WalkDir(export, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(export, path)
		files[filepath.Join(dir, rel)] = data
		return err
	}))
}

// notKilledRetries is how many times a random-time case runs again when its deploy finished before
// the kill.
const notKilledRetries = 2

// crashDeploy runs the deploy and kills it where c says, after delay for a random time.
func crashDeploy(v Variant, c crashCase, delay time.Duration) (*killableProcess, *crashInterceptor) {
	run := startKillable(v, "bundle", "deploy", "--auto-approve")
	ic := newCrashInterceptor(v, c, run)
	faults := v.RequestFaults()
	faults.SetInterceptor(ic)
	if c.kind == KillRandomTime {
		timer := time.AfterFunc(delay, ic.kill)
		defer timer.Stop()
	}
	run.start()
	// The server may still be reading a request the dead process sent: give it time to reach the
	// interceptor, which counts it as in flight.
	time.Sleep(100 * time.Millisecond)
	faults.SetInterceptor(nil)
	return run, ic
}

// nearestEvent names the crashed suites' cut the kill is nearest to, from what the interceptor saw
// at the kill and the WAL on disk after it:
//   - "" when a write was in flight, other than the one a before-write kill resets: no cut matches,
//     and the case stays unlabeled;
//   - the killed write for an after-write kill;
//   - "deploy/start" when the backend had applied no write;
//   - "<node>/wal" when the WAL has more lines of the last applied write's node than when that write
//     was applied, and "deploy/finalized" when the deploy wrote a WAL and Finalize removed it. No
//     rule names these cuts: the crashed suites pass them (their names there are <node>/wal-N and
//     deploy/wal-remove);
//   - otherwise the last write the backend applied.
func nearestEvent(c crashCase, ic *crashInterceptor) string {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	switch {
	case ic.killInFlight:
		return ""
	case c.kind == KillAfterWrite:
		return c.name
	case ic.killApplied == "":
		return "deploy/start"
	}
	lines, exists := ic.walLines(ic.killApplied)
	switch {
	case exists && lines > ic.killAppliedWAL:
		node, _, _ := strings.Cut(ic.killApplied, "/")
		return node + "/wal"
	case !exists && ic.sawWAL:
		return "deploy/finalized"
	}
	return ic.killApplied
}

// walLines returns how many lines of the node of write the WAL on disk has, and whether it exists.
// Callers must hold ic.mu.
func (ic *crashInterceptor) walLines(write string) (int, bool) {
	raw, err := os.ReadFile(ic.walPath)
	if err != nil {
		return 0, false
	}
	node, _, _ := strings.Cut(write, "/")
	n := 0
	for line := range strings.SplitSeq(string(raw), "\n") {
		var entry dstate.WALEntry
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Key != "" && nodeName(entry.Key) == node {
			n++
		}
	}
	return n, true
}

// planChanges returns the actions of the plan other than skip, as "<key>: <action>", sorted.
func planChanges(planJSON string) []string {
	var p planFile
	if err := json.Unmarshal([]byte(planJSON), &p); err != nil || p.Plan == nil {
		return []string{"unreadable plan"}
	}
	var changes []string
	for key, entry := range p.Plan {
		if entry.Action != "skip" {
			changes = append(changes, key+": "+entry.Action)
		}
	}
	slices.Sort(changes)
	return changes
}

// firstLine returns the first line of text that starts with one of prefixes, after spaces, or
// text's last non-empty line.
func firstLine(text string, prefixes ...string) string {
	var last string
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		last = trimmed
		for _, prefix := range prefixes {
			// A unified diff's file headers start with --- and +++.
			if strings.HasPrefix(trimmed, prefix) && !strings.HasPrefix(trimmed, "---") && !strings.HasPrefix(trimmed, "+++") {
				return trimmed
			}
		}
	}
	return last
}

// killableProcess is a CLI binary run in a process group of its own, so that a kill also takes
// the processes it started, such as the Python of a pydabs config.
type killableProcess struct {
	cmd    *exec.Cmd
	output bytes.Buffer
	// started is closed once the process runs, done once it exited.
	started chan struct{}
	done    chan struct{}

	mu       sync.Mutex
	sentKill bool
	exited   bool
	// killTimeout is set when the process didn't exit a minute after the kill. kill may run on a
	// timer's goroutine after the test ended, so the test checks this instead.
	killTimeout bool

	err      error
	duration time.Duration
}

func startKillable(v Variant, args ...string) *killableProcess {
	p := &killableProcess{cmd: v.CLICommand(args...), started: make(chan struct{}), done: make(chan struct{})}
	p.cmd.Stdout = &p.output
	p.cmd.Stderr = &p.output
	setProcessGroup(p.cmd)
	// The context's deadline kills the whole group too, and a process that escaped it can't keep
	// Wait blocked on the output pipe.
	p.cmd.Cancel = func() error { return killProcessGroup(p.cmd.Process.Pid) }
	p.cmd.WaitDelay = 10 * time.Second
	return p
}

// start runs the process until it exits.
func (p *killableProcess) start() {
	began := time.Now()
	if err := p.cmd.Start(); err != nil {
		p.err = err
		close(p.started)
		close(p.done)
		return
	}
	close(p.started)
	p.err = p.cmd.Wait()
	p.duration = time.Since(began)
	p.mu.Lock()
	p.exited = true
	p.mu.Unlock()
	close(p.done)
}

// kill sends SIGKILL to the process group and returns once the process exited, so that the
// process does nothing after the point the case picked.
func (p *killableProcess) kill() {
	<-p.started
	p.mu.Lock()
	if !p.exited && !p.sentKill && p.cmd.Process != nil {
		p.sentKill = true
		// An error means the group is gone: the process exited by itself.
		_ = killProcessGroup(p.cmd.Process.Pid)
	}
	p.mu.Unlock()
	select {
	case <-p.done:
	case <-time.After(time.Minute):
		p.mu.Lock()
		p.killTimeout = true
		p.mu.Unlock()
	}
}

func (p *killableProcess) timedOut() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killTimeout
}

// killSent reports whether kill sent SIGKILL, whether or not the process had exited by then.
func (p *killableProcess) killSent() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sentKill
}

// killed reports whether the kill ended the process, rather than the process finishing first.
func (p *killableProcess) killed() bool {
	exitErr, ok := errors.AsType[*exec.ExitError](p.err)
	return p.killSent() && ok && !exitErr.Exited()
}

// crashInterceptor names the writes of a deploy as CrashedCreate names its cuts, and kills the
// deploy at the write a breakpoint picks.
type crashInterceptor struct {
	c         crashCase
	run       *killableProcess
	normalize func(string) string

	mu    sync.Mutex
	names []string
	// nodeSteps are the step names taken per node, for uniqueStepName.
	nodeSteps map[string]map[string]bool
	// target is the request of an after-write breakpoint, armed once it reached the server.
	target *testserver.RecordedRequest
	// pending are the names of the writes whose handler hasn't run yet, by writeKey, in the order they
	// came; applied is the name of the last write whose handler ran.
	pending map[string][]string
	applied string
	// appliedWAL is how many WAL lines applied's node had when applied's handler ran, and sawWAL
	// whether the deploy had a WAL then.
	walPath    string
	appliedWAL int
	sawWAL     bool
	// killApplied, killAppliedWAL and killInFlight are applied, appliedWAL, and whether a write was
	// in flight, at the first kill. A write that reaches the server after it is in flight too.
	killed         bool
	killApplied    string
	killAppliedWAL int
	killInFlight   bool
}

// killWith notes what the backend has applied and kills the deploy. reset is the key of the request a
// before-write kill keeps from the handler, "" for none.
func (ic *crashInterceptor) killWith(reset string) {
	ic.mu.Lock()
	if !ic.killed {
		ic.killed = true
		ic.killApplied = ic.applied
		ic.killAppliedWAL = ic.appliedWAL
		for key, names := range ic.pending {
			if len(names) > 1 || (len(names) == 1 && key != reset) {
				ic.killInFlight = true
			}
		}
	}
	ic.mu.Unlock()
	ic.run.kill()
}

func (ic *crashInterceptor) kill() { ic.killWith("") }

func writeKey(r testserver.RecordedRequest) string {
	return r.Method + " " + r.Path + " " + string(r.Body)
}

func newCrashInterceptor(v Variant, c crashCase, run *killableProcess) *crashInterceptor {
	return &crashInterceptor{c: c, run: run, normalize: pathNormalizer(v.UniqueName()), nodeSteps: map[string]map[string]bool{}, pending: map[string][]string{}, walPath: statePath(v) + ".wal"}
}

func (ic *crashInterceptor) FaultKind(r testserver.RecordedRequest) string {
	if !isWrite(r) {
		return ""
	}
	ic.mu.Lock()
	if ic.killed {
		ic.killInFlight = true
	}
	node := nodeName(r.Resource)
	if ic.nodeSteps[node] == nil {
		ic.nodeSteps[node] = map[string]bool{}
	}
	name := node + "/" + uniqueStepName(ic.nodeSteps[node], writeName(r.Path, ic.normalize), r.Method)
	ic.names = append(ic.names, name)
	ic.pending[writeKey(r)] = append(ic.pending[writeKey(r)], name)
	// By name, not number: concurrent file uploads reach the server in another order every run.
	hit := ic.c.kind != KillRandomTime && name == ic.c.name
	if hit && ic.c.kind == KillAfterWrite {
		ic.target = &r
	}
	ic.mu.Unlock()
	if hit && ic.c.kind == KillBeforeWrite {
		ic.killWith(writeKey(r))
		// The client is gone; a reset keeps the handler from applying the request.
		return testserver.FaultReset
	}
	return ""
}

func (ic *crashInterceptor) Responded(r testserver.RecordedRequest) {
	ic.mu.Lock()
	target := ic.target
	hit := target != nil && target.Method == r.Method && target.Path == r.Path && bytes.Equal(target.Body, r.Body)
	if hit {
		ic.target = nil
	}
	if names := ic.pending[writeKey(r)]; len(names) > 0 {
		ic.applied = names[0]
		lines, exists := ic.walLines(ic.applied)
		ic.appliedWAL = lines
		ic.sawWAL = ic.sawWAL || exists
		if len(names) == 1 {
			delete(ic.pending, writeKey(r))
		} else {
			ic.pending[writeKey(r)] = names[1:]
		}
	}
	ic.mu.Unlock()
	if hit {
		ic.kill()
	}
}

// RealCrashRecord is the summary of a real-crash case. With Variant and Seed, the test reruns it
// (see README.md).
type RealCrashRecord struct {
	Time    string `json:"time"`
	Variant string `json:"variant"`
	Config  string `json:"config"`
	Update  bool   `json:"update"`
	Seed    uint64 `json:"seed"`
	Kill    string `json:"kill"`
	// Killed is false when the deploy finished before the kill point.
	Killed bool `json:"killed"`
	// Writes is how many writes reached the server before the kill, LastWrite the last of them.
	Writes     int    `json:"writes"`
	LastWrite  string `json:"last_write,omitempty"`
	Recoveries int    `json:"recoveries"`
	Outcome    string `json:"outcome"`
	Cause      string `json:"cause,omitempty"`
	// Attempts is how many deploys the case killed or tried to: a random-time case runs again when
	// its deploy finished before the kill (notKilledRetries).
	Attempts int `json:"attempts,omitempty"`
	// Event is the crashed suites' cut the kill is nearest to (nearestEvent), "" when a write was in
	// flight, and Known the rule of the crashed suite that excludes that cut as a known bug.
	Event string `json:"event,omitempty"`
	Known string `json:"known,omitempty"`
	// Dir is the record's directory, relative to the log's, for a case that is not ok.
	Dir string `json:"dir,omitempty"`
}

// RealCrashLog keeps the records of a run in Dir: results.jsonl has a line per case, and a case
// that is neither ok nor not-killed gets a directory with what it left: the CLI output, .databricks and the
// testserver workspace at the crash, the recovery deploys' output, the plan and the end diff.
type RealCrashLog struct {
	Dir string

	mu     sync.Mutex
	counts map[string]int
}

func NewRealCrashLog(dir string) *RealCrashLog {
	return &RealCrashLog{Dir: dir, counts: map[string]int{}}
}

func (l *RealCrashLog) add(t *testing.T, rec *RealCrashRecord) {
	line, err := json.Marshal(rec)
	require.NoError(t, err)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counts[rec.Outcome]++
	require.NoError(t, os.MkdirAll(l.Dir, 0o755))
	f, err := os.OpenFile(filepath.Join(l.Dir, "results.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	require.NoError(t, err)
}

func (l *RealCrashLog) write(t *testing.T, rec *RealCrashRecord, files map[string][]byte) {
	config := strings.TrimSuffix(rec.Config, ".yml.tmpl")
	mode := "create"
	if rec.Update {
		mode = "update"
	}
	rec.Dir = fmt.Sprintf("%s-%s-%d", mode, config, rec.Seed)
	// A replay of the case into the same dir keeps the first record.
	if _, err := os.Stat(filepath.Join(l.Dir, rec.Dir)); err == nil {
		rec.Dir += "-" + time.Now().UTC().Format("20060102-150405")
	}
	dir := filepath.Join(l.Dir, rec.Dir)
	summary, err := json.MarshalIndent(rec, "", "  ")
	require.NoError(t, err)
	files["record.json"] = summary
	for rel, data := range files {
		path := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, data, 0o644))
	}
}

// Summary returns the number of cases per outcome.
func (l *RealCrashLog) Summary() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var parts []string
	total := 0
	for _, outcome := range []string{OutcomeOK, OutcomeDiverged, OutcomeUndeployable, OutcomeHarness, OutcomeNotKilled} {
		total += l.counts[outcome]
		parts = append(parts, fmt.Sprintf("%s %d", outcome, l.counts[outcome]))
	}
	return fmt.Sprintf("%d cases: %s", total, strings.Join(parts, ", "))
}
