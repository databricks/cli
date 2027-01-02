package invariant

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/direct"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

// Concurrent runs two bundle commands at once, from two checkouts of the bundle, and controls in
// which order their requests reach the workspace (scheduler). It enumerates the interleavings of
// the two commands' steps (enumerateSchedules) and checks in each (checkInterleaving):
//
//   - exclusion: a command writes to the workspace only while it holds the deploy lock, and with
//     deployment history only while its version is open;
//   - clean errors: a command that fails, fails with an error the concurrency explains (the lock is
//     held, the history version is taken), never a panic or a broken state;
//   - atomic view: a reader (plan, summary) reports what it reports run before the writer or
//     after it, never something in between;
//   - no lost update: the last command that succeeded plans nothing more to do from its checkout;
//   - convergence: a deploy afterwards succeeds, plans no drift, and leaves the workspace as a
//     single deploy does (no duplicate or orphaned resource).
//
// The pair is PAIR=<first>-<second> from the suite's matrix, the commands in concurrentCommands.
func Concurrent(v Variant) {
	t := v.T()
	if !v.InProcess() {
		t.Skip("the concurrent suite needs the in-process CLI and in-memory server")
	}
	pairName := envValue(v, "PAIR")
	require.NotEmpty(t, pairName, "PAIR must be set")
	first, second, ok := strings.Cut(pairName, "-")
	require.True(t, ok, "PAIR=%s must be <command>-<command>", pairName)
	cmds := [2]concurrentCommand{lookupCommand(t, first), lookupCommand(t, second)}

	// One resource at a time, so a command sends its requests in the same order in every run.
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")
	// The resource key on each request tells which resource a write belongs to.
	v.SetEnv(direct.ResourceHeaderEnv, "1")

	setup := pairSetup(cmds)
	depth := interleaveDepth()

	// Solo runs: each command alone from the setup, to count its steps, and the readers' outputs
	// before and after the other command.
	var solo [2]*interleavingRun
	for i := range cmds {
		solo[i] = runInterleaving(v.WithT(t), fmt.Sprintf("solo-%c", 'A'+i), cmds, setup, soloSchedule(i), nil)
	}
	counts := [2]int{solo[0].steps[0], solo[1].steps[1]}
	t.Logf("%s: A=%s has %d steps, B=%s has %d steps", pairName, cmds[0].name, counts[0], cmds[1].name, counts[1])

	schedules := enumerateSchedules(counts, depth)
	t.Logf("%s: %d schedules at depth %d", pairName, len(schedules), depth)
	report := &concurrentReport{pair: pairName}
	defer func() { t.Log(report.String()) }()
	for _, sched := range schedules {
		name := sched.String()
		t.Run(name, func(t *testing.T) {
			run := runInterleaving(v.WithT(t), name, cmds, setup, sched, nil)
			checkInterleaving(v.WithT(t), cmds, solo, run, report)
		})
	}
}

// concurrentCommand is one command of a pair and what the suite knows about it.
type concurrentCommand struct {
	name string
	args func(v Variant) []string
	// mutates is set for a command that takes the deploy lock and writes.
	mutates bool
	// needsDeployed and needsUnbound say what the setup must leave for the command to have work.
	needsDeployed bool
	needsUnbound  bool
	// reader is set for a command whose output is compared with its solo runs (atomic view).
	reader bool
	// normalize reduces a reader's output to what atomic view compares.
	normalize func(t *testing.T, stdout string) string
	// prepare edits the checkout's config after the setup, for the command that runs from it as
	// the pair's cmd-th command.
	prepare func(v Variant, cmd int)
}

var concurrentCommands = []concurrentCommand{
	{name: "deploy", args: fixed("bundle", "deploy", "--auto-approve"), mutates: true},
	// update deploys a change to the deployed config: checkout A applies the config's first
	// field-op marker step, B its second, so a lost update of either shows.
	{name: "update", args: fixed("bundle", "deploy", "--auto-approve"), mutates: true, needsDeployed: true, prepare: applyMarkerStep},
	// forceupdate is update with --force-lock, as a user runs it who takes the lock is stale.
	{name: "forceupdate", args: fixed("bundle", "deploy", "--auto-approve", "--force-lock"), mutates: true, needsDeployed: true, prepare: applyMarkerStep},
	{name: "destroy", args: fixed("bundle", "destroy", "--auto-approve"), mutates: true, needsDeployed: true},
	{name: "plan", args: fixed("bundle", "plan", "-o", "json"), reader: true, normalize: normalizePlan},
	{name: "summary", args: fixed("bundle", "summary", "-o", "json"), reader: true, needsDeployed: true, normalize: normalizeSummary},
	{name: "bind", args: bindArgs, mutates: true, needsDeployed: true, needsUnbound: true},
	{name: "unbind", args: unbindArgs, mutates: true, needsDeployed: true},
}

func fixed(args ...string) func(Variant) []string {
	return func(Variant) []string { return args }
}

func lookupCommand(t *testing.T, name string) concurrentCommand {
	for _, c := range concurrentCommands {
		if c.name == name {
			return c
		}
	}
	t.Fatalf("unknown command %q in PAIR", name)
	return concurrentCommand{}
}

// setupKind is what the workspace holds when the two commands start.
type setupKind int

const (
	setupFresh    setupKind = iota // nothing deployed
	setupDeployed                  // the config deployed from checkout A
	setupUnbound                   // deployed, then the bound resource unbound: it exists, unmanaged
)

func pairSetup(cmds [2]concurrentCommand) setupKind {
	switch {
	case cmds[0].needsUnbound || cmds[1].needsUnbound:
		return setupUnbound
	case cmds[0].needsDeployed || cmds[1].needsDeployed:
		return setupDeployed
	default:
		return setupFresh
	}
}

// interleaveDepth is INVARIANT_INTERLEAVE_DEPTH: 1 (default) switches between the commands once,
// 2 twice (see enumerateSchedules).
func interleaveDepth() int {
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	if d, err := strconv.Atoi(os.Getenv("INVARIANT_INTERLEAVE_DEPTH")); err == nil && d > 0 {
		return d
	}
	return 1
}

func soloSchedule(cmd int) schedule {
	return schedule{{cmd: cmd, steps: -1}}
}

// enumerateSchedules lists the schedules that preempt the running command at most depth times
// (preemption bounding): depth 1 is A[0:i] B A[i:] and B[0:j] A B[j:] for every i and j, which
// includes both sequential orders; depth 2 adds A[0:i] B[0:j] A[i:] B[j:] and its mirror. Most
// concurrency bugs need one or two preemptions, and the count grows as n^depth instead of the
// binomial of all interleavings.
func enumerateSchedules(n [2]int, depth int) []schedule {
	var out []schedule
	seen := map[string]bool{}
	add := func(s schedule) {
		if !seen[s.String()] {
			seen[s.String()] = true
			out = append(out, s)
		}
	}
	for first := range 2 {
		other := 1 - first
		for i := 0; i <= n[first]; i++ {
			if first == 1 && (i == 0 || i == n[1]) {
				// B0.A*.B* is A*.B*, and B*.A* is A0.B*.A*: already listed.
				continue
			}
			add(schedule{{first, i}, {other, -1}, {first, -1}})
		}
	}
	if depth >= 2 {
		for first := range 2 {
			other := 1 - first
			for i := 1; i < n[first]; i++ {
				for j := 1; j < n[other]; j++ {
					add(schedule{{first, i}, {other, j}, {first, -1}, {other, -1}})
				}
			}
		}
	}
	return out
}

// interleavingRun is what one schedule did.
type interleavingRun struct {
	name     string
	sched    schedule
	stdout   [2]string
	stderr   [2]string
	err      [2]error
	steps    [2]int
	records  []stepRecord
	finished []int // the order the commands returned in
	// violations are writes a command made without holding the lock (exclusion).
	violations []string
	stalls     int
	// after are the results of the checks that ran after both commands.
	checkouts [2]Variant
	// faults are the injected faults, killed the commands a fault killed, and lockPath the
	// workspace path of the deploy lock, once a command wrote it.
	faults   []*requestFault
	killed   [2]bool
	lockPath string
	ws       *testserver.FakeWorkspace
	// forcedLock is set when a command takes the lock with --force-lock, and lockOff when the
	// deploy lock is off.
	forcedLock bool
	lockOff    bool
}

func (r *interleavingRun) forced() bool { return r.forcedLock }

// runInterleaving sets up a new workspace as setup says, runs the two commands from checkouts A
// and B as sched orders their requests, and returns what they did.
func runInterleaving(v Variant, name string, cmds [2]concurrentCommand, setup setupKind, sched schedule, faults []*requestFault) *interleavingRun {
	t := v.T()
	v.UseNewWorkspace()
	a := v.Checkout("a-" + sanitize(name))
	b := v.Checkout("b-" + sanitize(name))
	if envValue(v, "LOCK") == "off" {
		disableLock(a)
		disableLock(b)
	}
	if envValue(v, "STATE") == "dms" {
		seedDMSOnlyState(a)
		seedDMSOnlyState(b)
	}
	switch setup {
	case setupFresh:
	case setupDeployed:
		a.MustCLI("bundle", "deploy", "--auto-approve")
	case setupUnbound:
		a.MustCLI("bundle", "deploy", "--auto-approve")
		a.MustCLI("bundle", "deployment", "unbind", bindKey(a))
	}

	checkoutsBefore := [2]Variant{a, b}
	for i := range 2 {
		if cmds[i].prepare != nil {
			cmds[i].prepare(checkoutsBefore[i], i)
		}
	}

	s := newScheduler(sched)
	locks := newLockTracker(v.UniqueName())
	locks.lockOff = envValue(v, "LOCK") == "off"
	locks.done = &s.done
	for i := range 2 {
		locks.forced[i] = isForced(checkoutsBefore[i], cmds[i])
		// --force-lock takes the lock by design; then only the history version can keep the
		// commands apart.
		locks.lockOff = locks.lockOff || locks.forced[i]
	}
	s.observe = locks.observe
	ws := v.FakeWorkspace()
	for _, f := range faults {
		f.ws = ws
	}
	s.faults = faults
	var killedFiles [2]killedLocal
	s.onKill = func(cmd int) { killedFiles[cmd] = snapshotKilled(checkoutsBefore[cmd]) }
	checkouts := [2]Variant{
		a.WithTransport(s.gate(0, isStep)),
		b.WithTransport(s.gate(1, isStep)),
	}
	run := &interleavingRun{name: name, sched: sched, checkouts: [2]Variant{a, b}, faults: faults, ws: ws}
	var wg sync.WaitGroup
	var finishMu sync.Mutex
	for i := range 2 {
		wg.Go(func() {
			defer s.finish(i)
			run.stdout[i], run.stderr[i], run.err[i] = checkouts[i].RunCLI(cmds[i].args(checkouts[i])...)
			finishMu.Lock()
			run.finished = append(run.finished, i)
			finishMu.Unlock()
		})
	}
	wg.Wait()
	run.killed = s.dead
	for i := range 2 {
		if run.killed[i] {
			killedFiles[i].restore(checkoutsBefore[i])
		}
	}
	run.lockPath = locks.lockPath
	run.forcedLock = locks.forced[0] || locks.forced[1]
	run.lockOff = envValue(v, "LOCK") == "off"
	run.records = s.records()
	run.steps = s.steps
	run.stalls = s.stalls
	run.violations = locks.violations
	if t.Failed() {
		t.Logf("requests:\n%s", formatRecords(run.records))
	}
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	if os.Getenv("INVARIANT_INTERLEAVE_VERBOSE") != "" {
		for i := range 2 {
			t.Logf("%c (%s): err=%v\nstdout:\n%s\nstderr:\n%s", 'A'+i, cmds[i].name, run.err[i], run.stdout[i], run.stderr[i])
		}
	}
	return run
}

// applyMarkerStep applies the cmd-th field-op marker step of the checkout's config.
func applyMarkerStep(v Variant, cmd int) {
	t := v.T()
	raw := readConfig(v)
	markers, err := ParseMarkers(raw)
	require.NoError(t, err)
	steps := MarkerSteps(markers)
	require.Greater(t, len(steps), cmd, "update needs %d field-op marker steps in the config", cmd+1)
	config, err := ApplyMarkers(raw, steps[cmd])
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath(v), []byte(config), 0o600))
}

// disableLock turns the deploy lock off in the checkout's config, as development mode does by
// default, so only the deployment history service (DMS=true) can keep two deploys apart.
func disableLock(v Variant) {
	raw := readConfig(v)
	// Windows checkouts have CRLF line endings; keep whichever the config uses.
	first, rest, ok := strings.Cut(raw, "\n")
	require.True(v.T(), ok && strings.TrimSuffix(first, "\r") == "bundle:", "the config must start with a bundle: block")
	eol := "\n"
	if strings.HasSuffix(first, "\r") {
		eol = "\r\n"
	}
	config := first + "\n" + strings.Join([]string{"  deployment:", "    lock:", "      enabled: false"}, eol) + eol + rest
	require.NoError(v.T(), os.WriteFile(configPath(v), []byte(config), 0o600))
}

// seedDMSOnlyState makes the checkout's first deploy keep its resource state in the deployment
// history service instead of resources.json: an empty local state with the deployment_history
// feature, which new deployments don't get on their own yet.
func seedDMSOnlyState(v Variant) {
	path := statePath(v)
	require.NoError(v.T(), os.MkdirAll(filepath.Dir(path), 0o755))
	state := `{"state_version": 3, "features": {"deployment_history": {}}, "lineage": "concurrent-dms-only", "serial": 0, "state": {}}`
	require.NoError(v.T(), os.WriteFile(path, []byte(state), 0o600))
}

func sanitize(name string) string {
	return strings.NewReplacer("*", "x", ".", "_").Replace(name)
}

// bindKey is the resource bind and unbind act on: the first job of the config.
func bindKey(v Variant) string {
	return "foo"
}

func bindArgs(v Variant) []string {
	return []string{"bundle", "deployment", "bind", bindKey(v), boundJobID(v), "--auto-approve"}
}

func unbindArgs(v Variant) []string {
	return []string{"bundle", "deployment", "unbind", bindKey(v)}
}

// boundJobID finds the id of the job the setup deployed and unbound, by its name.
func boundJobID(v Variant) string {
	out := v.MustCLI("jobs", "list", "--name", "test-job-"+v.UniqueName(), "-o", "json")
	var jobs []struct {
		JobID int64 `json:"job_id"`
	}
	require.NoError(v.T(), json.Unmarshal([]byte(out), &jobs))
	require.Len(v.T(), jobs, 1, "jobs named test-job-%s: %s", v.UniqueName(), out)
	return strconv.FormatInt(jobs[0].JobID, 10)
}

// isStep reports whether a request is a point where the other command may run. Reads of the
// caller's identity and of settings no command writes are not: they can't observe the other
// command, so interleaving there only multiplies the schedules.
func isStep(req *http.Request) bool {
	p := req.URL.Path
	switch {
	case strings.HasPrefix(p, "/api/2.0/preview/scim/v2/Me"),
		strings.HasPrefix(p, "/.well-known/"),
		strings.HasPrefix(p, "/oidc/"),
		strings.HasPrefix(p, "/telemetry-ext"),
		strings.HasPrefix(p, "/api/2.0/workspace-conf"),
		strings.Contains(p, "enrollments"),
		// Creating a directory that may exist changes nothing another command can see.
		strings.HasSuffix(p, "/workspace/mkdirs"),
		// Both checkouts upload the same files, so the order of two uploads changes nothing; the
		// exclusion check still sees each upload.
		strings.Contains(p, "/import-file/") && strings.Contains(p, "/files/"):
		return false
	}
	return true
}

func formatRecords(recs []stepRecord) string {
	var b strings.Builder
	for _, r := range recs {
		b.WriteString(r.String())
		b.WriteByte('\n')
	}
	return b.String()
}

func envValue(v Variant, key string) string {
	for _, kv := range v.Environ() {
		if k, val, _ := strings.Cut(kv, "="); k == key {
			return val
		}
	}
	return ""
}

// lockTracker follows who holds the deploy lock and the deployment history version from the
// requests the workspace answered, and records a write a command made without holding it.
type lockTracker struct {
	uniqueName string
	// holder is the command whose lock file is in the workspace, or -1.
	holder int
	// version is the command whose history version is open, or -1.
	version int
	// lockOff checks writes against the history version instead of the lock, which is off.
	lockOff    bool
	violations []string
	// done are the commands that returned or were killed, forced those that take the lock with --force-lock,
	// and lockPath is the workspace path of the lock file once a command wrote it.
	done     *[2]bool
	forced   [2]bool
	lockPath string
	// deletedRoot are the commands that deleted the bundle's root, and the lock in it.
	deletedRoot [2]bool
}

func newLockTracker(uniqueName string) *lockTracker {
	return &lockTracker{uniqueName: uniqueName, holder: -1, version: -1}
}

var lockPathPattern = regexp.MustCompile(`/state/deploy\.lock$`)

func (l *lockTracker) observe(cmd int, req *http.Request, resp *http.Response) {
	if resp == nil || resp.StatusCode >= 300 {
		return
	}
	path := req.URL.Path
	body := requestBody(req)
	switch {
	case isLockWrite(req, path, body):
		if l.lockPath == "" {
			l.lockPath = lockFilePath(path, body)
		}
		// A forced write takes the lock from whoever holds it, by design; any other write that
		// takes a lock a running command holds makes two holders.
		if l.holder >= 0 && l.holder != cmd && !l.forced[cmd] && l.done != nil && !l.done[l.holder] {
			l.violations = append(l.violations, fmt.Sprintf("%c took the deploy lock while %c held it and was running", 'A'+cmd, 'A'+l.holder))
		}
		l.holder = cmd
		return
	case isLockDelete(req, body):
		l.holder = -1
		return
	case l.deletesLockDir(req, body):
		// Destroy deletes the bundle's root, the lock with it, and then cleans up after it.
		l.holder = -1
		l.deletedRoot[cmd] = true
		return
	case req.Method == http.MethodPost && strings.HasSuffix(path, "/versions") && strings.Contains(path, "/bundle/deployments/"):
		l.version = cmd
		return
	case req.Method == http.MethodPost && strings.HasSuffix(path, "/complete"):
		if l.version == cmd {
			l.version = -1
		}
		return
	}
	if !isWorkspaceWrite(req, path) {
		return
	}
	if l.lockOff {
		// Only the history version keeps two deploys apart, and only from when the version is
		// created, after the files are uploaded: so only resource writes count.
		if !strings.HasPrefix(path, "/api/2.0/workspace") && !strings.Contains(path, "/bundle/") && l.version != cmd {
			l.violations = append(l.violations, fmt.Sprintf("%c wrote %s %s while the history version was held by %s", 'A'+cmd, req.Method, path, holderName(l.version)))
		}
		return
	}
	if l.holder != cmd && !l.deletedRoot[cmd] {
		l.violations = append(l.violations, fmt.Sprintf("%c wrote %s %s while the deploy lock was held by %s", 'A'+cmd, req.Method, path, holderName(l.holder)))
	}
}

var violationPathPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`/Workspace/\S*/default/files/\S*`), "bundle files"},
	{regexp.MustCompile(`/Workspace/\S*/default/state/`), "state/"},
	{regexp.MustCompile(`/api/2.0/workspace-files/import-file`), "import"},
	{regexp.MustCompile(`/\d{6,}`), "/[ID]"},
	{regexp.MustCompile(`/versions/\d+`), "/versions/[N]"},
}

// violationKind names a violation by what was written, without ids and file names.
func violationKind(viol string) string {
	for _, p := range violationPathPatterns {
		viol = p.re.ReplaceAllString(viol, p.repl)
	}
	return viol
}

func holderName(h int) string {
	if h < 0 {
		return "nobody"
	}
	return string(rune('A' + h))
}

// isWorkspaceWrite reports whether a request changes what the bundle deployed or its state: every
// write but the ones that are reads in POST form.
func isWorkspaceWrite(req *http.Request, path string) bool {
	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		return false
	}
	switch {
	case strings.HasPrefix(path, "/telemetry-ext"),
		strings.Contains(path, "enrollments"),
		strings.HasSuffix(path, "/heartbeat"),
		// Taking the lock creates its directory first.
		strings.HasSuffix(path, "/workspace/mkdirs"):
		return false
	}
	return true
}

func isLockWrite(req *http.Request, path string, body []byte) bool {
	if req.Method != http.MethodPost && req.Method != http.MethodPut {
		return false
	}
	return lockPathPattern.MatchString(path) || (strings.HasSuffix(path, "/workspace/import") && bytes.Contains(body, []byte("deploy.lock")))
}

// deletesLockDir reports whether a request deletes a directory that holds the lock file, as
// destroy does with the bundle's root.
func (l *lockTracker) deletesLockDir(req *http.Request, body []byte) bool {
	if l.lockPath == "" || req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/workspace/delete") {
		return false
	}
	var del struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	_ = json.Unmarshal(body, &del)
	return del.Recursive && strings.HasPrefix(l.lockPath, strings.TrimSuffix(del.Path, "/")+"/")
}

// lockFilePath returns the workspace path of the lock file a lock write wrote.
func lockFilePath(path string, body []byte) string {
	if p, ok := strings.CutPrefix(path, "/api/2.0/workspace-files/import-file"); ok {
		return p
	}
	var req struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(body, &req)
	return req.Path
}

func isLockDelete(req *http.Request, body []byte) bool {
	return req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/workspace/delete") && bytes.Contains(body, []byte("deploy.lock"))
}

// requestBody returns the body the gate kept of req.
func requestBody(req *http.Request) []byte {
	if req.GetBody == nil {
		return nil
	}
	r, err := req.GetBody()
	if err != nil {
		return nil
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	return b
}

// problem is one invariant a schedule broke. kind names the invariant and what broke it, without
// ids, so the schedules that hit the same bug group under one kind in the report.
type problem struct {
	kind   string
	detail string
}

// concurrentReport counts what a pair's schedules found.
type concurrentReport struct {
	mu     sync.Mutex
	pair   string
	ran    int
	failed int
	// kinds maps a problem kind to the schedules that hit it.
	kinds map[string][]string
}

func (r *concurrentReport) add(schedule string, problems []problem) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ran++
	if len(problems) > 0 {
		r.failed++
	}
	if r.kinds == nil {
		r.kinds = map[string][]string{}
	}
	seen := map[string]bool{}
	for _, p := range problems {
		if !seen[p.kind] {
			seen[p.kind] = true
			r.kinds[p.kind] = append(r.kinds[p.kind], schedule)
		}
	}
}

func (r *concurrentReport) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d schedules, %d broke an invariant", r.pair, r.ran, r.failed)
	for _, kind := range slices.Sorted(maps.Keys(r.kinds)) {
		scheds := r.kinds[kind]
		shown := scheds
		if len(shown) > 6 {
			shown = append(slices.Clone(shown[:6]), "...")
		}
		fmt.Fprintf(&b, "\n  %3d x %s [%s]", len(scheds), kind, strings.Join(shown, " "))
	}
	return b.String()
}

// expectedConcurrencyErrors are the errors a command may fail with because the other one ran:
// the deploy lock is held, or the history version it meant to create is taken.
var expectedConcurrencyErrors = []*regexp.Regexp{
	regexp.MustCompile(`deploy lock (force-)?acquired by`),
	regexp.MustCompile(`previous_version_id is outdated`),
	regexp.MustCompile(`is locked by version`),
	// The other bind won.
	regexp.MustCompile(`Resource already managed`),
}

// errorKind reduces a command's error output to its first "Error:" line without ids.
func errorKind(out string) string {
	line := firstLine(out, "Error:")
	return idPattern.ReplaceAllString(line, "[ID]")
}

var idPattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2} [\d:.]+ \+0000 UTC|[0-9a-f]{8}-[0-9a-f-]{27}|\d{4}-\d{2}-\d{2}T[\d:.]+Z?|/tmp/\S+|\d{6,}|test-bundle-\w+|test-job-\w+`)

func checkInterleaving(v Variant, cmds [2]concurrentCommand, solo [2]*interleavingRun, run *interleavingRun, report *concurrentReport) {
	t := v.T()
	problems := findProblems(t, cmds, solo, run, envValue(v, "STATE") == "dms")
	report.add(run.name, problems)
	var kinds []string
	var b strings.Builder
	for _, p := range problems {
		kinds = append(kinds, p.kind)
		fmt.Fprintf(&b, "[%s]\n%s\n\n", p.kind, p.detail)
	}
	writeRecord(t, run, kinds)
	if len(problems) == 0 {
		return
	}
	msg := fmt.Sprintf("schedule %s:\n%srequests:\n%s", run.name, b.String(), formatRecords(run.records))
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	if known := runKnownBugs(run, kinds); known != "" && os.Getenv("INVARIANT_INTERLEAVE_STRICT") == "" {
		t.Logf("%s", msg)
		t.Skipf("known bug: %s", known)
	}
	t.Error(msg)
}

// writeRecord appends the schedule's outcome to the JSON lines file INVARIANT_INTERLEAVE_RECORDS,
// if set, for a report across runs.
func writeRecord(t *testing.T, run *interleavingRun, kinds []string) {
	//nolint:forbidigo // a knob of the go test run, not of the CLI under test
	path := os.Getenv("INVARIANT_INTERLEAVE_RECORDS")
	if path == "" {
		return
	}
	line, err := json.Marshal(map[string]any{
		"test":  t.Name(),
		"steps": run.steps,
		"kinds": kinds,
		"known": runKnownBugs(run, kinds),
		// Each kind's bug, "" if none is known for it.
		"kind_bugs": kindBugs(run, kinds),
	})
	require.NoError(t, err)
	recordsMu.Lock()
	defer recordsMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	require.NoError(t, err)
}

var recordsMu sync.Mutex

// findProblems checks the invariants of Concurrent on one run.
func findProblems(t *testing.T, cmds [2]concurrentCommand, solo [2]*interleavingRun, run *interleavingRun, dmsState bool) []problem {
	var problems []problem
	add := func(kind, detail string) { problems = append(problems, problem{kind, detail}) }
	for i := range 2 {
		out := run.stdout[i] + run.stderr[i]
		for _, bad := range []string{"panic:", "internal error"} {
			if strings.Contains(out, bad) {
				add("panic or internal error", out)
			}
		}
		if run.err[i] != nil && !isExpectedConcurrencyError(run.stderr[i]) && !faultExplains(run, i) {
			add(fmt.Sprintf("unclean error: %s: %s", cmds[i].name, errorKind(out)), fmt.Sprintf("%c (%s) failed with an error the concurrency doesn't explain: %v\n%s", 'A'+i, cmds[i].name, run.err[i], out))
		}
	}
	for _, viol := range run.violations {
		add("exclusion: "+violationKind(viol), viol)
	}
	if run.stalls > 0 {
		add("harness: stalled", fmt.Sprintf("the schedule stalled %d times", run.stalls))
	}

	// Atomic view: a reader reports what it reports alone before or after the other command.
	for i := range 2 {
		if !cmds[i].reader || run.err[i] != nil {
			continue
		}
		got := cmds[i].normalize(t, run.stdout[i])
		// solo[i] ran the reader before the other command; solo[1-i] ran the other command first,
		// and its reader ran after it.
		before := cmds[i].normalize(t, solo[i].stdout[i])
		after := cmds[i].normalize(t, solo[1-i].stdout[i])
		if got != before && got != after {
			add(fmt.Sprintf("torn read: %s during %s", cmds[i].name, cmds[1-i].name), fmt.Sprintf("%c (%s) saw neither the state before %s nor after it:\ngot:\n%s\nbefore:\n%s\nafter:\n%s", 'A'+i, cmds[i].name, cmds[1-i].name, got, before, after))
		}
	}

	// No lost update: the checkout of the last mutating command that succeeded plans nothing for a
	// deploy or bind.
	last := -1
	for _, i := range run.finished {
		if cmds[i].mutates && run.err[i] == nil {
			last = i
		}
	}
	if last >= 0 && slices.Contains([]string{"deploy", "update", "bind"}, cmds[last].name) {
		planJSON, stderr, err := run.checkouts[last].RunCLI("bundle", "plan", "-o", "json")
		drift := planChanges(planJSON)
		if cmds[last].name == "bind" {
			// A bind records the resource and applies nothing, so what the config adds to it, such
			// as its permissions, is left to plan; the bound resource must not plan a create.
			drift = slices.DeleteFunc(drift, func(c string) bool { return c != "resources.jobs."+bindKey(nil)+": create" })
		}
		if err != nil {
			add("plan of the last writer failed: "+errorKind(stderr), fmt.Sprintf("plan from %c after it finished last failed: %v\n%s", 'A'+last, err, stderr))
		} else if len(drift) > 0 {
			add(fmt.Sprintf("lost update: %s finished last and still plans %s", cmds[last].name, strings.Join(drift, ", ")), planJSON)
		}
	}

	problems = append(problems, faultProblems(cmds, run)...)

	// Convergence: a deploy from A afterwards succeeds and leaves nothing to plan, with no
	// duplicate of a resource.
	a := run.checkouts[0]
	if stdout, stderr, err := a.RunCLI("bundle", "deploy", "--auto-approve"); err != nil {
		add("no convergence: deploy failed: "+errorKind(stdout+stderr), stdout+stderr)
	} else {
		planJSON, stderr, err := a.RunCLI("bundle", "plan", "-o", "json")
		if err != nil {
			add("no convergence: plan failed: "+errorKind(stderr), stderr)
		} else if drift := planChanges(planJSON); len(drift) > 0 {
			add("no convergence: drift "+strings.Join(drift, ", "), planJSON)
		}
	}
	// Unbinding leaves the job in the workspace, and the next deploy creates another one.
	unbinds := cmds[0].name == "unbind" || cmds[1].name == "unbind" || cmds[0].needsUnbound || cmds[1].needsUnbound
	if dups := duplicateJobs(a); len(dups) > 0 && !unbinds {
		kind := "duplicate resource"
		if dmsState {
			// The history service checks previous_version_id, which is meant to reject a plan
			// made against an outdated deployment.
			kind += " despite the version check"
		}
		add(kind, strings.Join(dups, ", "))
	}
	if run.faults != nil {
		problems = append(problems, endProblems(a, run, dmsState && !unbinds)...)
	}
	return problems
}

// knownBugsByKind are the bugs the suite finds today, by the problem kinds they cause. A schedule
// whose problems are all known skips with the bug's name; INVARIANT_INTERLEAVE_STRICT=1 fails it.
var knownBugsByKind = []struct {
	bug  string
	kind *regexp.Regexp
}{
	// deploy, destroy and bind read the state before they take the deploy lock, and don't read it
	// again after: a command that ran in between is not seen. A deploy then creates the resources a
	// second time and overwrites the state with another lineage; with the history service the
	// state points at a deployment the other command deleted; with the state in the service the
	// command fails instead.
	{"stale-state-before-lock", regexp.MustCompile(`^duplicate resource$|lineage mismatch in state files|^lost update: (deploy|update) finished last and still plans|^plan of the last writer failed: Error: lineage mismatch|^no convergence: drift |recording operation for \S+: deployment \[ID\] does not exist|^unclean error: \w+: Error: deployment \[ID\] does not exist|a deployment already exists under|failed to create deployment version: deployment \[ID\] does not exist|failed to read remote state|updating id=\[ID\]:  \(403`)},
	// With the state in the history service, a command that reads the deployment while another
	// command's version is open takes that version as its previous_version_id and its resources as
	// they are so far. Once the other version completes, the create of the next version passes
	// the previous_version_id check, and the stale plan is applied: duplicate resources.
	{"dms-anchor-on-open-version", regexp.MustCompile(`^duplicate resource despite the version check$`)},
	// A command whose lock write finds the lock taken reads it back to name the holder. If the
	// holder released it in between, the read finds no lock, and the command fails with "no active
	// lock" reported as a possible permission error, though the lock is free.
	{"lock-released-during-contention", regexp.MustCompile(`Failed to acquire deployment lock: no active lock on target dir`)},
	// plan and summary take no lock and read the state and each resource in turn, so a command
	// that writes meanwhile shows half done.
	{"torn-read", regexp.MustCompile(`^torn read: |^unclean error: (plan|summary): Error: inconsistent deployment state`)},
	// With the state in the history service, a checkout whose local state file was written by a
	// deploy fails every command once another checkout destroyed the bundle: the file's serial
	// is ahead of the new deployment's.
	{"dms-stale-local-serial", regexp.MustCompile(`Error: inconsistent deployment state: resource state serial \(\d+\) is ahead of deployment history version`)},
	// DeleteDeployment answers a deployment already in Trash with 400 "already deleted", which
	// destroy takes as a failure: a second destroy, or the retry of a delete whose response was
	// lost, fails.
	{"dms-delete-already-deleted", regexp.MustCompile(`failed to delete deployment: deployment \[ID\] is already deleted`)},
	// Without the deploy lock (development mode) nothing keeps two commands apart: the history
	// service's version lease only makes the recording fail, and the deploy goes on.
	{"no-exclusion-without-lock", regexp.MustCompile(`while the history version was held by|^unclean error: destroy: Error: Path \(\S+\) doesn't exist`)},
}

// kindBugs returns the known bug of each kind, "" for a kind no known bug explains.
func kindBugs(run *interleavingRun, kinds []string) []string {
	out := make([]string, len(kinds))
	for i, kind := range kinds {
		out[i] = knownBug(run, kind)
	}
	// A job in the workspace that no deployment records is what a duplicate leaves, so it has the
	// duplicate's bug.
	for i, kind := range kinds {
		if out[i] != "" || !strings.HasPrefix(kind, "history census: is in the workspace") {
			continue
		}
		for j, other := range kinds {
			if out[j] != "" && strings.HasPrefix(other, "duplicate resource") {
				out[i] = out[j]
			}
		}
	}
	return out
}

// knownBug returns the known bug that explains a kind of problem of run, or "". The bugs that
// need a fault (knownFaultBugs) come first: a fault can cause what a bug of the concurrent suite
// also causes, such as a duplicate.
func knownBug(run *interleavingRun, kind string) string {
	if bug := knownFaultBug(run, kind); bug != "" {
		return bug
	}
	for _, k := range knownBugsByKind {
		if k.kind.MatchString(kind) {
			return k.bug
		}
	}
	return ""
}

// runKnownBugs returns the known bugs that explain every kind, or "" if one is not explained.
func runKnownBugs(run *interleavingRun, kinds []string) string {
	var bugs []string
	for _, found := range kindBugs(run, kinds) {
		if found == "" {
			return ""
		}
		if !slices.Contains(bugs, found) {
			bugs = append(bugs, found)
		}
	}
	return strings.Join(bugs, ", ")
}

func isExpectedConcurrencyError(stderr string) bool {
	for _, re := range expectedConcurrencyErrors {
		if re.MatchString(stderr) {
			return true
		}
	}
	return false
}

// jobIDs lists the ids of the jobs in the workspace.
func jobIDs(v Variant) []string {
	out := v.MustCLI("jobs", "list", "-o", "json")
	var jobs []struct {
		JobID int64 `json:"job_id"`
	}
	require.NoError(v.T(), json.Unmarshal([]byte(out), &jobs))
	var ids []string
	for _, j := range jobs {
		ids = append(ids, strconv.FormatInt(j.JobID, 10))
	}
	return ids
}

// duplicateJobs lists the job names the workspace has more than once: a create the state lost.
func duplicateJobs(v Variant) []string {
	out := v.MustCLI("jobs", "list", "-o", "json")
	var jobs []struct {
		Settings struct {
			Name string `json:"name"`
		} `json:"settings"`
	}
	require.NoError(v.T(), json.Unmarshal([]byte(out), &jobs))
	count := map[string]int{}
	for _, j := range jobs {
		count[j.Settings.Name]++
	}
	var dups []string
	for name, n := range count {
		if n > 1 {
			dups = append(dups, fmt.Sprintf("%d jobs named %s", n, name))
		}
	}
	slices.Sort(dups)
	return dups
}

// normalizePlan reduces a JSON plan to its actions by resource.
func normalizePlan(t *testing.T, raw string) string {
	return strings.Join(planActions(t, raw), "\n")
}

func planActions(t *testing.T, raw string) []string {
	p := decodePlan(t, raw)
	var out []string
	for key, entry := range p.Plan {
		out = append(out, key+"="+entry.Action)
	}
	slices.Sort(out)
	return out
}

// normalizeSummary reduces a JSON summary to which resources have an id.
func normalizeSummary(t *testing.T, raw string) string {
	var s struct {
		Resources map[string]map[string]struct {
			ID string `json:"id"`
		} `json:"resources"`
	}
	require.NoErrorf(t, json.Unmarshal([]byte(raw), &s), "invalid summary JSON:\n%s", raw)
	var out []string
	for group, resources := range s.Resources {
		for key, r := range resources {
			out = append(out, fmt.Sprintf("%s.%s deployed=%v", group, key, r.ID != ""))
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}
