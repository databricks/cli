package invariant

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

// ConcurrentFaults is Concurrent with one request of one command failed: the two commands run in
// the schedules Concurrent enumerates around the failed request, so the other command runs between
// the failure and what the failed command does about it (its retry, its error path, or nothing,
// when it died). It checks Concurrent's invariants, and also that:
//
//   - a command that ends, with or without an error, leaves neither the deploy lock nor a history
//     version held;
//   - the lock is never taken from a command that is still running, except with --force-lock;
//   - after a command is killed, running it again with --force-lock, once the history lease
//     lapsed, recovers: the deploy afterwards converges;
//   - the history service records the resources the workspace has, no more and no fewer.
//
// The fault kinds (faultKinds) follow what a client can see of the backend: a request rejected
// before it was applied (transient or not), or applied with its response lost (an error status or a
// reset connection), the process killed after a request was applied, a pause past the history
// lease, and the one partial write the history service can leave (DmsCrashCreateDeploymentNode).
// Each RPC of the service runs in one storage transaction, so "rejected" and "applied, then lost"
// are its two crash points. The retries are the CLI's and the SDK's own, on the fake clock.
//
// Faults go only where they can break coordination: the requests for the deploy lock, the state
// files and the history service. A kill goes after any write. INVARIANT_FAULT_DEPTH=2 runs the
// other command for every number of its steps between the failure and the rest (the default runs it
// for none or all of them); INVARIANT_FAULT_KINDS narrows or widens the kinds.
func ConcurrentFaults(v Variant) {
	t := v.T()
	if !v.InProcess() {
		t.Skip("the concurrent fault suite needs the in-process CLI and in-memory server")
	}
	pairName := envValue(v, "PAIR")
	require.NotEmpty(t, pairName, "PAIR must be set")
	first, second, ok := strings.Cut(pairName, "-")
	require.True(t, ok, "PAIR=%s must be <command>-<command>", pairName)
	cmds := [2]concurrentCommand{lookupCommand(t, first), lookupCommand(t, second)}

	depth := faultDepth()
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	if depth < 2 && os.Getenv("INVARIANT_FAULT_ALL") == "" && !defaultFaultVariant(v) {
		t.Skip("not in the default set of variants (defaultFaultVariant); INVARIANT_FAULT_ALL=1 or INVARIANT_FAULT_DEPTH=2 runs it")
	}
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")
	v.SetEnv(direct.ResourceHeaderEnv, "1")

	setup := pairSetup(cmds)
	var solo [2]*interleavingRun
	for i := range cmds {
		solo[i] = runInterleaving(v.WithT(t), fmt.Sprintf("solo-%c", 'A'+i), cmds, setup, soloSchedule(i), nil)
	}
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	if os.Getenv("INVARIANT_INTERLEAVE_VERBOSE") != "" {
		for i := range 2 {
			t.Logf("solo %c steps:\n%s", 'A'+i, formatRecords(soloSteps(solo[i], i)))
		}
	}
	dms := envValue(v, "DMS") == "true"
	plans := enumerateFaults(solo, dms, depth, faultKindsFromEnv())
	t.Logf("%s: A=%s has %d steps, B=%s has %d steps, %d faulted schedules", pairName, cmds[0].name, solo[0].steps[0], cmds[1].name, solo[1].steps[1], len(plans))

	report := &concurrentReport{pair: pairName}
	defer func() { t.Log(report.String()) }()
	for _, p := range plans {
		name := p.String()
		t.Run(name, func(t *testing.T) {
			run := runInterleaving(v.WithT(t), name, cmds, setup, p.sched, []*requestFault{p.fault})
			checkInterleaving(v.WithT(t), cmds, solo, run, report)
		})
	}
}

// defaultFaultVariant reports whether a variant runs by default, which keeps the default run to
// a few CPU minutes: every pair with the state in files, and with the history service the pairs
// that found something the others don't (deploy-deploy for the version create, update-destroy
// for the deployment delete, update-forceupdate for the lease against a forced lock, and
// update-update with the lock off for the lease alone).
func defaultFaultVariant(v Variant) bool {
	if envValue(v, "DMS") != "true" {
		return true
	}
	pair := envValue(v, "PAIR")
	if envValue(v, "LOCK") == "off" {
		return pair == "update-update"
	}
	if envValue(v, "STATE") == "dms" {
		return slices.Contains([]string{"deploy-deploy", "update-destroy", "update-forceupdate"}, pair)
	}
	return pair == "deploy-deploy"
}

// Fault kinds. Those with "-after" and kill and stall apply the request first.
const (
	// faultRejected is a 400 nothing retries: the command stops.
	faultRejected = "400"
	// faultInternal and faultUnavailable reject the request with a 500 or a 503; the SDK repeats a
	// 503 (and a 429) itself, the CLI repeats some requests on a 500.
	faultInternal    = "500"
	faultUnavailable = "503"
	faultThrottled   = "429"
	// faultLost applies the request and answers 500: the service committed, then its response was
	// lost. A retry repeats a write that already happened.
	faultLost = "500-after"
	// faultReset applies the request and resets the connection, which the SDK repeats on its own.
	faultReset = "reset-after"
	// faultKill applies the request, and the process dies: it sends nothing more, and its local
	// files stay as they were at that point.
	faultKill = "kill"
	// faultStall applies the request and then pauses the command past the history lease: every
	// open version's lease lapses.
	faultStall = "stall"
	// faultNodeOnly fails CreateDeployment between the deployment's workspace node and its record,
	// the one write of the history service that is not one transaction.
	faultNodeOnly = "dms-node"
)

// defaultFaultKinds are the kinds the suite injects unless INVARIANT_FAULT_KINDS names others. 429
// is left out: the client sees it as it sees 503.
var defaultFaultKinds = []string{faultRejected, faultInternal, faultUnavailable, faultLost, faultReset, faultKill, faultStall, faultNodeOnly}

var errCommandKilled = errors.New("harness: the process was killed")

// requestFault fails the occurrence-th request of command cmd whose requestKey is key
// (1-based), as kind says.
type requestFault struct {
	cmd        int
	key        string
	occurrence int
	kind       string
	ws         *testserver.FakeWorkspace
	seen       int
	fired      bool
}

func (f *requestFault) String() string {
	return fmt.Sprintf("%c@%s#%d=%s", 'A'+f.cmd, f.key, f.occurrence, f.kind)
}

var requestKeyIDs = regexp.MustCompile(`/\d+(/|$)`)

var requestKeyNames = strings.NewReplacer("2.0/", "", "2.1/", "", "2.2/", "", "bundle/deployments", "dms", "workspace-files/import-file/", "", "versions/", "", "operations/", "op-", "/", "-")

// requestKey names a request by what it is for, the same in every run: its method and its path
// without ids, and for the bundle's own files only what follows the bundle's root.
func requestKey(method, path string) string {
	if _, rest, ok := strings.Cut(path, "/default/"); ok {
		path = rest
	}
	path = strings.TrimPrefix(path, "/api/")
	for requestKeyIDs.MatchString(path) {
		path = requestKeyIDs.ReplaceAllString(path, "$1")
	}
	return method + "-" + requestKeyNames.Replace(path)
}

// inject sends req through next as the fault's kind says. It returns the response the command
// gets, the response of the workspace (nil if the request didn't reach it) and the error the
// command gets.
func (f *requestFault) inject(next http.RoundTripper, req *http.Request) (resp, served *http.Response, err error) {
	switch f.kind {
	case faultRejected:
		return jsonResponse(req, http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "Injected fault: rejected."), nil, nil
	case faultInternal, faultUnavailable, faultThrottled:
		return encodedResponse(req, testserver.FaultStatusResponse(f.kind)), nil, nil
	case faultNodeOnly:
		f.ws.DmsCrash = func(point testserver.DmsCrashPoint) bool { return point == testserver.DmsCrashCreateDeploymentNode }
		defer func() { f.ws.DmsCrash = nil }()
		served, err = next.RoundTrip(req)
		return served, served, err
	}
	served, err = next.RoundTrip(req)
	if err != nil {
		return served, served, err
	}
	// The workspace's response is in memory: keep it readable for the lock tracker.
	body, _ := io.ReadAll(served.Body)
	served.Body.Close()
	served.Body = io.NopCloser(bytes.NewReader(body))
	switch f.kind {
	case faultLost:
		return encodedResponse(req, testserver.FaultStatusResponse(testserver.FaultInternalErrorLate)), served, nil
	case faultReset:
		// What the in-memory server answers for a reset connection (see testserver.ResetConnection).
		return nil, served, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	case faultKill:
		return nil, served, errCommandKilled
	case faultStall:
		f.ws.ExpireDmsLeases()
		return served, served, nil
	}
	panic("unknown fault kind " + f.kind)
}

func jsonResponse(req *http.Request, status int, code, message string) *http.Response {
	return encodedResponse(req, testserver.EncodedResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": {"application/json"}},
		Body:       fmt.Appendf(nil, `{"error_code": %q, "message": %q}`, code, message),
	})
}

func encodedResponse(req *http.Request, e testserver.EncodedResponse) *http.Response {
	return &http.Response{
		Status:        strconv.Itoa(e.StatusCode) + " " + http.StatusText(e.StatusCode),
		StatusCode:    e.StatusCode,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        e.Headers.Clone(),
		Body:          io.NopCloser(bytes.NewReader(e.Body)),
		ContentLength: int64(len(e.Body)),
		Request:       req,
	}
}

// faultPlan is one schedule with one fault.
type faultPlan struct {
	sched schedule
	fault *requestFault
}

// String names the plan by its fault and what the other command does after it: "+B*" runs it
// between the fault and the rest, "+B3" three of its steps, "+B0" none.
func (p faultPlan) String() string {
	other := 1 - p.fault.cmd
	j := "0"
	if len(p.sched) > 1 && p.sched[0].steps == untilFault {
		j = "*"
		if n := p.sched[1].steps; n >= 0 {
			j = strconv.Itoa(n)
		}
	}
	return fmt.Sprintf("%s+%c%s", p.fault, 'A'+other, j)
}

// faultDepth is INVARIANT_FAULT_DEPTH: 1 (default) or 2, see enumerateFaults.
func faultDepth() int {
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	if d, err := strconv.Atoi(os.Getenv("INVARIANT_FAULT_DEPTH")); err == nil && d > 0 {
		return d
	}
	return 1
}

// faultKindsFromEnv is INVARIANT_FAULT_KINDS, a comma-separated list, or defaultFaultKinds.
func faultKindsFromEnv() []string {
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	if raw := os.Getenv("INVARIANT_FAULT_KINDS"); raw != "" {
		return strings.Split(raw, ",")
	}
	return defaultFaultKinds
}

// enumerateFaults lists the faulted schedules: for each command X, each of its steps in its solo
// run and each kind that applies to that request (faultKindsFor), X runs until that request,
// which is failed, then the other command Y takes j steps, then X finishes and then Y. At depth 1, j is 0
// (the fault on its own, then Y) and all of Y's steps (Y runs between the failure and X's
// reaction); at depth 2 every j. A killed X takes no more steps, so Y just runs to the end.
func enumerateFaults(solo [2]*interleavingRun, dms bool, depth int, kinds []string) []faultPlan {
	var out []faultPlan
	for x := range 2 {
		y := 1 - x
		seen := map[string]int{}
		for _, rec := range soloSteps(solo[x], x) {
			key := requestKey(rec.method, rec.path)
			seen[key]++
			occurrence := seen[key]
			for _, kind := range faultKindsFor(rec, dms) {
				if !slices.Contains(kinds, kind) {
					continue
				}
				fault := func() *requestFault {
					return &requestFault{cmd: x, key: key, occurrence: occurrence, kind: kind}
				}
				if kind == faultKill {
					out = append(out, faultPlan{schedule{{x, untilFault}, {y, -1}}, fault()})
					continue
				}
				js := []int{0, -1}
				if depth >= 2 {
					js = []int{0}
					for j := 1; j < solo[y].steps[y]; j++ {
						js = append(js, j)
					}
					js = append(js, -1)
				}
				for _, j := range js {
					sched := schedule{{x, untilFault}, {y, j}, {x, -1}, {y, -1}}
					if j == 0 {
						sched = schedule{{x, -1}, {y, -1}}
					}
					out = append(out, faultPlan{sched, fault()})
				}
			}
		}
	}
	return out
}

// soloSteps returns the steps command cmd took in its solo run, in order.
func soloSteps(run *interleavingRun, cmd int) []stepRecord {
	var out []stepRecord
	for _, r := range run.records {
		if r.cmd == cmd && r.step {
			out = append(out, r)
		}
	}
	return out
}

// faultKindsFor returns the kinds that apply to a request. The requests that coordinate the
// commands (the deploy lock, the state files, the history service) get every kind; writes get
// the ones that apply them. Other writes, those to the bundle's resources, are failed by fault
// mode already (FaultSkip in test.toml), so here they are only where a process dies.
func faultKindsFor(rec stepRecord, dms bool) []string {
	write := rec.method != http.MethodGet && rec.method != http.MethodHead
	if !isCoordination(rec.path) {
		if write {
			return []string{faultKill}
		}
		return nil
	}
	if !write {
		// A read the CLI repeats on a 500 or 503 is the same as a preemption before it, which
		// the concurrent suite covers; only a read that fails for good changes what follows.
		return []string{faultRejected}
	}
	kinds := []string{faultRejected, faultInternal, faultUnavailable, faultThrottled, faultLost, faultReset, faultKill}
	if dms && isHistoryWrite(rec.path) {
		kinds = append(kinds, faultStall)
	}
	if rec.method == http.MethodPost && rec.path == "/api/2.0/bundle/deployments" {
		kinds = append(kinds, faultNodeOnly)
	}
	return kinds
}

// isCoordination reports whether a request is for the deploy lock, the bundle's state files or
// the history service.
func isCoordination(path string) bool {
	return strings.Contains(path, "/state/") || strings.HasPrefix(path, "/api/2.0/bundle/") ||
		strings.HasSuffix(path, "/workspace/import") || strings.HasSuffix(path, "/workspace/delete") || strings.HasSuffix(path, "/workspace/get-status") || strings.HasSuffix(path, "/workspace/export")
}

// isHistoryWrite reports whether a request writes to an open history version.
func isHistoryWrite(path string) bool {
	return strings.Contains(path, "/versions")
}

// killedLocal is what a killed command left on disk: its .databricks and its WAL.
type killedLocal struct {
	files  map[string][]byte
	wal    []byte
	hasWAL bool
}

func snapshotKilled(v Variant) killedLocal {
	k := killedLocal{files: snapshotLocalFiles(v)}
	r, err := dstate.WALStoreFromContext(v.Context()).Open(walPath(v))
	if err == nil {
		k.wal, _ = io.ReadAll(r)
		r.Close()
		k.hasWAL = true
	}
	return k
}

// restore puts back what the command left when it died: what it wrote afterwards was written by
// the test process, not by the dead one.
func (k killedLocal) restore(v Variant) {
	restoreLocalFiles(v, k.files)
	store := dstate.WALStoreFromContext(v.Context())
	_ = store.Remove(walPath(v))
	if k.hasWAL {
		require.NoError(v.T(), store.WriteFile(walPath(v), k.wal))
	}
}

func walPath(v Variant) string {
	return filepath.ToSlash(statePath(v)) + ".wal"
}

// alreadyDone reports whether a command run again to recover reports that the first run did its
// work: a bind of a resource the first bind bound.
func alreadyDone(out string) bool {
	return strings.Contains(out, "Resource already managed")
}

// forceLockArgs returns the command's arguments with --force-lock, which a user adds to run a
// command again after one that died holding the lock.
func forceLockArgs(cmd concurrentCommand, v Variant) []string {
	args := cmd.args(v)
	if slices.Contains(args, "--force-lock") {
		return args
	}
	return append(slices.Clone(args), "--force-lock")
}

// expectedFaultErrors are errors the failed command may report: the injected fault, or for a
// stall, that its history version was closed while it paused.
var expectedFaultErrors = []string{
	"Injected fault",
	"upstream request timeout",
	errCommandKilled.Error(),
	// A destroy whose root delete failed and found another command's deploy in the root.
	"run bundle destroy again",
}

// leaseLostErrors are the errors of a command whose history version was closed while it paused.
var leaseLostErrors = []string{"is not in progress", "is no longer in progress", "already completed with reason VERSION_COMPLETE_LEASE_EXPIRED"}

func isExpectedFaultError(out string, f *requestFault) bool {
	for _, s := range expectedFaultErrors {
		if strings.Contains(out, s) {
			return true
		}
	}
	if f.kind == faultStall {
		for _, s := range leaseLostErrors {
			if strings.Contains(out, s) {
				return true
			}
		}
	}
	return false
}

// openVersions lists the history versions that hold their deployment: in progress, with a live
// lease. One whose lease lapsed reads as interrupted, and the next version closes it.
func openVersions(ws *testserver.FakeWorkspace) []string {
	return ws.DmsOpenVersions()
}

// lockExists reports whether the deploy lock file is in the workspace.
func lockExists(ws *testserver.FakeWorkspace, lockPath string) bool {
	if lockPath == "" {
		return false
	}
	return ws.WorkspaceGetStatus(lockPath, false, false).StatusCode == 0
}

// historyCensus compares the jobs the history service records as the bundle's with the jobs in the
// workspace: a job recorded that is gone, or one there that no live deployment records.
func historyCensus(v Variant, ws *testserver.FakeWorkspace) []string {
	recorded := map[string]bool{}
	for _, id := range ws.DmsLiveResourceIDs(func(key string) bool {
		return strings.HasPrefix(key, "jobs.") && strings.Count(key, ".") == 1
	}) {
		recorded[id] = true
	}
	var out []string
	existing := map[string]bool{}
	for _, id := range jobIDs(v) {
		existing[id] = true
		if !recorded[id] {
			out = append(out, "job "+id+" is in the workspace but recorded by no deployment")
		}
	}
	for id := range recorded {
		if !existing[id] {
			out = append(out, "job "+id+" is recorded but not in the workspace")
		}
	}
	slices.Sort(out)
	return out
}

// isForced reports whether the command takes the lock with --force-lock.
func isForced(v Variant, cmd concurrentCommand) bool {
	return slices.Contains(cmd.args(v), "--force-lock")
}

// faultExplains reports whether a fault explains command i's error: it was failed, or killed, and
// reports so.
func faultExplains(run *interleavingRun, i int) bool {
	out := run.stdout[i] + run.stderr[i]
	for _, f := range run.faults {
		if f.cmd == i && f.fired && (run.killed[i] || isExpectedFaultError(out, f)) {
			return true
		}
	}
	return false
}

// faultProblems checks what the commands left once both ended: no lock or history version held,
// unless a command was killed. Then it recovers as a user would, so that the convergence check
// that follows starts from a usable workspace: it runs the failed command again from its checkout
// once the history lease lapsed, with --force-lock after a kill, since the dead process never
// released the lock, and without it otherwise, since the command's own checkout knows the lock it
// left, if any.
func faultProblems(cmds [2]concurrentCommand, run *interleavingRun) []problem {
	if run.faults == nil {
		return nil
	}
	var problems []problem
	add := func(kind, detail string) { problems = append(problems, problem{kind, detail}) }
	for i := range 2 {
		if run.killed[i] {
			run.ws.ExpireDmsLeases()
			v := run.checkouts[i]
			stdout, stderr, err := v.RunCLI(forceLockArgs(cmds[i], v)...)
			if err != nil && !alreadyDone(stdout+stderr) {
				add(fmt.Sprintf("no recovery after kill: %s --force-lock: %s", cmds[i].name, errorKind(stdout+stderr)), stdout+stderr)
			}
			return problems
		}
	}
	leaked := false
	if lockExists(run.ws, run.lockPath) {
		leaked = true
		add("lock leaked: "+leakCause(cmds, run), "the deploy lock "+run.lockPath+" is still there after both commands ended")
	}
	if open := openVersions(run.ws); len(open) > 0 {
		leaked = true
		add("history version leaked: "+leakCause(cmds, run), strings.Join(open, "\n"))
	}
	if !leaked {
		return problems
	}
	f := firedFault(run)
	if f == nil {
		return problems
	}
	// A version left open holds the deployment for the lease; this waits it out.
	run.ws.ExpireDmsLeases()
	v := run.checkouts[f.cmd]
	if stdout, stderr, err := v.RunCLI(cmds[f.cmd].args(v)...); err != nil && !alreadyDone(stdout+stderr) {
		add(fmt.Sprintf("no recovery from the same checkout: %s: %s", cmds[f.cmd].name, errorKind(stdout+stderr)), stdout+stderr)
		if stdout, stderr, err := v.RunCLI(forceLockArgs(cmds[f.cmd], v)...); err != nil && !alreadyDone(stdout+stderr) {
			add(fmt.Sprintf("no recovery: %s --force-lock: %s", cmds[f.cmd].name, errorKind(stdout+stderr)), stdout+stderr)
		}
	}
	return problems
}

func firedFault(run *interleavingRun) *requestFault {
	for _, f := range run.faults {
		if f.fired {
			return f
		}
	}
	return nil
}

// leakCause names the command whose fault may have left the lock or version held, and what the
// command was doing with the lock, as its error says.
func leakCause(cmds [2]concurrentCommand, run *interleavingRun) string {
	f := firedFault(run)
	if f == nil {
		return "no fault fired"
	}
	phase := ""
	out := run.stderr[f.cmd]
	switch {
	case strings.Contains(out, "Failed to acquire deployment lock: Injected fault"):
		phase = " while acquiring the lock"
	case strings.Contains(out, "deploy lock not released"):
		phase = " while releasing the lock"
	}
	return fmt.Sprintf("%s after %s on %s%s", cmds[f.cmd].name, f.kind, faultedRequest(run, f), phase)
}

// knownFaultBugs are the bugs the faults find, by the problem kinds they cause. when, if set,
// narrows a bug to the runs whose fault it explains.
var knownFaultBugs = []struct {
	bug  string
	kind *regexp.Regexp
	when func(run *interleavingRun, f *requestFault, rec stepRecord) bool
}{
	// The process died after the workspace created a resource and before the create was recorded:
	// the recovery creates it again. The crashed suites know this cut (create_not_recorded_jobs in
	// crashed_create/test.toml).
	{"crash-create-not-recorded", regexp.MustCompile(`^duplicate resource|^history census: is in the workspace but recorded by no deployment`), func(_ *interleavingRun, f *requestFault, rec stepRecord) bool {
		return f.kind == faultKill && rec.method == http.MethodPost && strings.HasSuffix(rec.path, "/create")
	}},
	// The same, with the state in the service: the operation buffer records the create from its
	// own goroutine, so a kill a few requests later can still come before the record.
	{"crash-create-not-recorded", regexp.MustCompile(`^history census: is in the workspace but recorded by no deployment`), func(run *interleavingRun, f *requestFault, _ stepRecord) bool {
		return f.kind == faultKill && !run.lockOff
	}},
	// With the lock off, the other command goes on while the faulted one is stopped or has lost its
	// lease (the concurrent suite's no-exclusion-without-lock): it overwrites the state, whose WAL
	// then no longer matches, or records its jobs into a deployment the faulted command deletes.
	{"no-exclusion-without-lock", regexp.MustCompile(`WAL lineage \("\[ID\]"\) does not match state lineage|^history census: is in the workspace but recorded by no deployment`), func(run *interleavingRun, _ *requestFault, _ stepRecord) bool {
		return run.lockOff
	}},
	// With the state in the service, the operation that records a created resource is rejected for
	// good (for example, the state is over the size limit): the command fails with the resource
	// created and recorded nowhere, and the next deploy creates it again. The id is in memory; a
	// crash is not needed to lose it.
	{"dms-rejected-record-orphans-create", regexp.MustCompile(`^duplicate resource|^history census: is in the workspace but recorded by no deployment`), func(_ *interleavingRun, f *requestFault, rec stepRecord) bool {
		return f.kind == faultRejected && rec.method == http.MethodPatch && strings.Contains(rec.path, "/operations/")
	}},
	// A destroy killed after DeleteDeployment leaves its root and lock, and every rerun fails on
	// the local serial (the concurrent suite's dms-stale-local-serial), so the lock stays.
	{"dms-stale-local-serial", regexp.MustCompile(`^lock held at the end$`), func(_ *interleavingRun, f *requestFault, rec stepRecord) bool {
		return f.kind == faultKill && rec.method == http.MethodDelete && requestKind(rec.path) == "dms/deployments/[ID]"
	}},
	// A delete whose response is lost is sent again: by the SDK after a reset, by retry.DeleteWith
	// after a 5xx. The delete is by path, so when another command took the lock (or, for destroy's
	// root, wrote its files) in between, the repeat deletes them: that command then runs with no
	// lock, and its release fails.
	{"resent-delete-removes-other-lock", regexp.MustCompile(`^exclusion: \w wrote .* while the deploy lock was held by nobody$|^unclean error: \w+: Error: unlock called when lock is not held`), func(run *interleavingRun, f *requestFault, rec stepRecord) bool {
		return !run.forced() && (f.kind == faultLost || f.kind == faultReset) && strings.HasSuffix(rec.path, "/workspace/delete")
	}},
	// A version the other command's CreateVersion replaced once this one's lease lapsed, or, with
	// the lock off or forced, at once: the operations this command records are rejected.
	{"no-exclusion-without-lock", regexp.MustCompile(`: parent version \d+ is not in progress`), func(run *interleavingRun, _ *requestFault, _ stepRecord) bool {
		return run.lockOff
	}},
	{"by design: --force-lock", regexp.MustCompile(`: parent version \d+ is not in progress`), func(run *interleavingRun, _ *requestFault, _ stepRecord) bool {
		return run.forced()
	}},
	// The release of the lock deletes it; the connection resets after the delete was applied, the
	// SDK sends it again on its own, and the 404 fails the command, which did all its work and
	// released the lock. retry.DeleteWith takes a 404 as success only for a repeat it made itself.
	{"lock-release-resent-delete-fails", regexp.MustCompile(`^unclean error: \w+: Error: file does not exist: \S*/state/deploy\.lock$`), nil},
	// The same for the delete of the bundle's root in destroy.
	{"destroy-root-resent-delete-fails", regexp.MustCompile(`^unclean error: destroy: Error: Path \(\S+\) doesn't exist`), func(_ *interleavingRun, f *requestFault, rec stepRecord) bool {
		return f.kind == faultReset && strings.HasSuffix(rec.path, "/workspace/delete")
	}},
	// CreateVersion is applied and the connection resets; the SDK sends it again, which the
	// service rejects: the version is taken, by this command. The CLI looks the version up only
	// when the error is transient or it holds the deploy lock unforced, so with the lock off (as in
	// development mode) or forced, its own version is left open: the lease holds the deployment
	// for two minutes, and this deploy's history is lost, or with the state in the service the
	// deploy fails.
	{"create-version-resent-unrecovered", regexp.MustCompile(`^history version leaked: \w+ after reset-after on POST dms/deployments/\[ID\]/versions$`), nil},
	// Lock acquisition writes the lock and reads it back; when the read fails for good, Lock
	// returns the error and leaves the lock it wrote. Other checkouts need --force-lock; the same
	// checkout removes it, since it recorded the lock as released.
	{"failed-acquire-leaves-lock", regexp.MustCompile(`^lock leaked: .* while acquiring the lock$`), nil},
	// destroy deleted the root, the lock with it; a failed stat of the lock makes Unlock read the
	// lock, find none, and fail with "unlock called when lock is not held" instead of the stat's
	// error, after a destroy that finished.
	{"unlock-misreports-failed-stat", regexp.MustCompile(`^unclean error: destroy: Error: unlock called when lock is not held: no active lock on target dir`), func(run *interleavingRun, f *requestFault, _ stepRecord) bool {
		return !run.forced()
	}},
	// By design: a release that fails for good keeps the lock, and the same checkout leaves it
	// alone for 15 minutes, since the failed delete may still be applied; --force-lock takes it.
	{"by design: failed release keeps the lock", regexp.MustCompile(`^lock leaked: .* while releasing the lock$|^lock leaked: \w+ after 400 on POST /api/2.0/workspace/delete$|^no recovery from the same checkout: \w+: Error: Failed to acquire deployment lock`), func(_ *interleavingRun, f *requestFault, _ stepRecord) bool {
		return f.kind == faultRejected
	}},
	// A CompleteVersion that fails for good leaves the version open for its lease (the concurrent
	// suite's complete-version-holds-lease).
	{"complete-version-holds-lease", regexp.MustCompile(`^history version leaked: \w+ after 400 on POST dms/deployments/\[ID\]/versions/\[ID\]/complete$`), nil},
	// By design: --force-lock takes the lock from a running command, whose release then finds
	// none.
	{"by design: --force-lock", regexp.MustCompile(`unlock called when lock is not held|^unclean error: \w+: Error: file does not exist: \S*/state/deploy\.lock$`), func(run *interleavingRun, _ *requestFault, _ stepRecord) bool {
		return run.forced()
	}},
}

// knownFaultBug returns the bug of knownFaultBugs that explains a kind of problem of run, or "".
func knownFaultBug(run *interleavingRun, kind string) string {
	f := firedFault(run)
	if f == nil {
		return ""
	}
	var rec stepRecord
	for _, r := range run.records {
		if r.fault != "" {
			rec = r
		}
	}
	for _, k := range knownFaultBugs {
		if k.kind.MatchString(kind) && (k.when == nil || k.when(run, f, rec)) {
			return k.bug
		}
	}
	return ""
}

// faultedRequest names the request a fault failed, without ids.
func faultedRequest(run *interleavingRun, f *requestFault) string {
	for _, r := range run.records {
		if r.fault != "" && r.cmd == f.cmd {
			return r.method + " " + requestKind(r.path)
		}
	}
	return "?"
}

// requestKind reduces a request path to what it is for.
func requestKind(path string) string {
	switch {
	case strings.HasSuffix(path, "/state/deploy.lock"):
		return "deploy.lock"
	case strings.Contains(path, "/state/"):
		return "state/" + path[strings.LastIndex(path, "/")+1:]
	case strings.HasPrefix(path, "/api/2.0/bundle/"):
		return dmsRequestKind(path)
	}
	return violationKind(path)
}

// dmsRequestKind names a history service request by its route.
func dmsRequestKind(path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/api/2.0/bundle/"), "/")
	for i := range parts {
		if i%2 == 1 {
			parts[i] = "[ID]"
		}
	}
	return "dms/" + strings.Join(parts, "/")
}

// endProblems checks the end after the convergence deploy: nothing left held, and with the state in
// the history service, the resources it records are the ones in the workspace.
func endProblems(a Variant, run *interleavingRun, census bool) []problem {
	var problems []problem
	if lockExists(run.ws, run.lockPath) {
		problems = append(problems, problem{"lock held at the end", run.lockPath})
	}
	if open := openVersions(run.ws); len(open) > 0 {
		problems = append(problems, problem{"history version open at the end", strings.Join(open, "\n")})
	}
	if census {
		if diff := historyCensus(a, run.ws); len(diff) > 0 {
			problems = append(problems, problem{"history census: " + censusKind(diff), strings.Join(diff, "\n")})
		}
	}
	return problems
}

func censusKind(diff []string) string {
	var kinds []string
	for _, d := range diff {
		k := d[strings.Index(d, " is ")+1:]
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	return strings.Join(kinds, "; ")
}
