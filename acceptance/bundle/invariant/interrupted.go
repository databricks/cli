package invariant

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/direct"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lastingFault fails every request of the node after the interrupted one. The backend keeps
// failing, so the CLI's retries fail too. A 502 is used because the CLI retries it a few times
// without waiting long; the SDK retries a 503 for minutes.
const lastingFault = testserver.FaultBadGateway

// InterruptedCreate is the interrupted_create suite. It checks that a deploy interrupted by a
// lasting backend error is finished by the next deploy.
//
// The suite first runs a reference deploy of the config from nothing, with no fault. It records
// the deploy's requests and captures the end state, then destroys the bundle. Every subtest of the
// variant reuses this reference.
//
// Then, for every request of every node the reference created, a subtest interrupts the deploy at
// that request. A node is a resource or its permissions or grants. A subtest is named
// <node>/<step>/<before|after>, for example jobs.foo/jobs-create/after:
//   - <node> is the node's key without "resources.".
//   - <step> names a request the node sent from its create on, such as jobs-create or the
//     jobs-get after it (see changeSteps). A request repeated as a poll is one step.
//   - before fails the request without applying it. after lets the backend apply it, and then the
//     CLI gets a 502, as when a gateway times out. A read only has before, since applying a read
//     changes nothing.
//
// Every later request of the node fails without applying (lastingFault). Requests of other nodes
// are not faulted. Each subtest uses a new workspace, so the subtests don't affect each other.
//
// The suite runs locally; on cloud only by hand (INVARIANT_CLOUD_SUITES in
// acceptance/invariant_test.go), through a proxy that fails the requests. There a subtest gets a new
// unique name instead of a new workspace, only the node's first step runs unless
// INVARIANT_CLOUD_UNSAMPLED (CloudUnsampledEnv) asks for every step, the end is compared on
// the engine state only, and what a subtest may leave behind is deleted by listing the workspace
// for its unique name (cloudSweepers).
// After the interrupted deploy, the subtest checks the plan:
//   - If the interrupted request was the node's create and it failed before applying, nothing
//     exists, so the plan must create the node. Otherwise the plan must update the node, not
//     create a second one, or skip it if a read after the create failed, the state recorded the
//     create and the plan read the remote settled, for a type in remoteSettled (resourceFault.want).
//   - The nodes that depend on the node were blocked, so the plan must not skip them. They
//     include a resource's own permissions or grants.
//   - A deploy that found out the work is done may succeed. Then nothing may be left to plan.
//
// Then it deploys again without the fault. The backend and the direct engine state must be the
// same as after the reference deploy (assertSameEnd).
//
// The fault tells the node's requests apart by their resource key, which the direct engine's
// planner and applier add to each request (direct.ResourceHeaderEnv, set for these deploys).
// Requests outside the engine are out of scope for now: the current user, the root path, the
// lock, file sync, artifact uploads, state and metadata, and telemetry. One-shot failures of those
// are covered by fault mode.
//
// EnvMatrixExclude names a subtest as SUBTEST=<its name>, and the value may be a pattern, such as
// SUBTEST=jobs.*/*-create/after.
//
// A possible optimization: the reference is the same for a config in every suite, so no_drift's
// first deploy could provide it.
func InterruptedCreate(v Variant) {
	runInterruptedSuite(v, configChange{v2: keepConfig, actions: []string{"create"}})
}

// InterruptedUpdate is interrupted_create for an update: v1 is the config, v2 drops its
// "# CAN_REMOVE" fields, as no_drift does. Steps start at the node's first change in v2's deploy.
// After the interruption the plan must show (resourceFault.want):
//   - update, if the update failed before it applied;
//   - skip, if the state already holds v2: the failed request came after the engine saved it,
//     such as the read after the update. A failed wait after the update comes after too, but must still
//     plan an update, so that the next deploy waits, unless a read of the wait failed and the plan
//     read the remote settled, for a type in remoteSettled;
//   - otherwise update: the backend has v2 and the state doesn't. A state-only update and a resent
//     update both converge; a skip leaves the state stale for good.
//
// Updates that change a value are in field_ops, recreates in InterruptedRecreate.
func InterruptedUpdate(v Variant) {
	raw, err := os.ReadFile(filepath.Join(v.TmpDir(), "databricks.yml"))
	require.NoError(v.T(), err)
	if !strings.Contains(string(raw), "# CAN_REMOVE") {
		v.T().Skip("the config tags no field \"# CAN_REMOVE\", so it has no update to interrupt")
	}
	runInterruptedSuite(v, configChange{deployFirst: true, v2: StripCanRemoveFields, actions: []string{"update"}})
}

// InterruptedRecreate is interrupted_update for a recreate: v2 applies the config's enabled
// "# RECREATE_TO:" markers. Steps cover the delete and the create. Which of recreate, create,
// update or skip the plan shows after the interruption depends on how far the deploy got, so only
// the end is compared: a duplicate or a lost resource shows there.
func InterruptedRecreate(v Variant) {
	markers, err := ParseMarkers(readConfig(v))
	require.NoError(v.T(), err)
	if len(RecreateMarkers(markers)) == 0 {
		v.T().Skip("the config has no enabled \"# RECREATE_TO:\" marker, so it has no recreate to interrupt")
	}
	runInterruptedSuite(v, configChange{deployFirst: true, v2: func(v Variant) { ApplyRecreateMarkers(v) }, actions: []string{"recreate"}})
}

// InterruptedDrift is InterruptedUpdate for a deploy that restores a remote changed outside the
// bundle (DriftRemote) by the config's first field-op step without a recreate. The config doesn't
// change, so the interrupted deploy and the next one must undo the drift. Configs without such a
// step skip.
func InterruptedDrift(v Variant) {
	step := driftStep(v)
	if step == nil {
		v.T().Skip("the config has no enabled field-op marker outside a recreate")
	}
	runInterruptedSuite(v, configChange{deployFirst: true, v2: func(v Variant) { DriftRemote(v, step) }, actions: []string{"update", "create"}})
}

// configChange is the change the interrupted deploy makes: from v1, the config as RenderConfig
// wrote it, to v2.
type configChange struct {
	// deployFirst deploys v1 first. A create starts from nothing.
	deployFirst bool
	// v2 edits the rendered databricks.yml in place, because an init hook can put values of the
	// workspace into it.
	v2 func(Variant)
	// actions picks the nodes to interrupt by their action in v2's plan.
	actions []string
}

// prepare deploys v1 if the change starts from it, and writes v2.
func (c configChange) prepare(v Variant, e *end) {
	if c.deployFirst {
		deployAndNote(v, e)
	}
	c.v2(v)
}

func keepConfig(Variant) {}

// runInterruptedSuite: see InterruptedCreate.
func runInterruptedSuite(v Variant, change configChange) {
	t := v.T()
	faults := v.RequestFaults()
	require.NotNil(t, faults, "the interrupted suites need the fake server, or a proxy on cloud")
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	// One resource at a time, so every run sends the reference deploy's requests in the same order.
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")

	// Read before anything is deployed, so a bad value fails at once.
	sampled := v.Cloud() && cloudSampled(v)
	var refSweep *referenceSweep
	if v.Cloud() {
		// v1's plan names every node, and is known before anything is deployed.
		v1Plan := decodeInterruptedPlan(t, v.MustCLI("bundle", "plan", "-o", "json"))
		if reason := cloudUnsweepable(v, v1Plan); reason != "" {
			t.Skipf("on cloud, a leftover couldn't be swept: %s", reason)
		}
		refSweep = newReferenceSweep(v, v1Plan)
		defer refSweep.fallback()
	}
	reference := newEnd(v)
	change.prepare(v, reference)
	referencePlanJSON := v.MustCLI("bundle", "plan", "-o", "json")
	referencePlan := decodeInterruptedPlan(t, referencePlanJSON)
	nodes := changedNodes(t, referencePlan, referencePlanJSON, change.actions)
	faults.SetRecording(true)
	deployAndNote(v, reference)
	requests := faults.Requests()
	faults.SetRecording(false)
	VerifyNoDrift(v)
	reference.capture(v)
	destroy(v)
	refSweep.sweep()

	normalize := pathNormalizer(v.UniqueName())
	for _, node := range nodes {
		nodeName := strings.TrimPrefix(node, "resources.")
		t.Run(nodeName, func(t *testing.T) {
			steps := changeSteps(node, requests, normalize)
			if len(steps) == 0 {
				t.Skipf("the deploy sends no request that changes %s:\n%s", node, formatRequests(requests))
			}
			// A cloud deploy takes minutes and leaves what a bug created again behind, so the cloud
			// run covers only the first change, such as the create, unless asked for all.
			if sampled {
				steps = steps[:1]
			}
			for _, step := range steps {
				t.Run(step.name, func(t *testing.T) {
					kinds := []string{testserver.FaultBadGateway, testserver.FaultBadGatewayLate}
					if step.read {
						kinds = kinds[:1]
					}
					for _, kind := range kinds {
						when := "before"
						if testserver.FaultRunsHandler(kind) {
							when = "after"
						}
						t.Run(when, func(t *testing.T) {
							if rule := v.ExcludedBy("SUBTEST=" + nodeName + "/" + step.name + "/" + when); rule != "" {
								t.Skipf("excluded by EnvMatrixExclude.%s", rule)
							}
							fault := &resourceFault{target: node, action: referencePlan.Plan[node].Action, step: step, kind: kind}
							runInterrupted(v.WithT(t), change, referencePlan, reference, fault)
						})
					}
				})
			}
		})
	}
	// The harness runs the config's cleanup hook at the end, so it needs a workspace to run in.
	useNewBundle(v)
}

// runInterrupted deploys change in a new workspace with fault, checks the plan, deploys again
// without the fault, and compares the end with reference. See InterruptedCreate for the checks.
func runInterrupted(v Variant, change configChange, referencePlan interruptedPlan, reference *end, fault *resourceFault) {
	t := v.T()
	target := fault.target
	useNewBundle(v)
	got := newEnd(v)
	if v.Cloud() {
		t.Cleanup(func() {
			// A failure skips the destroy below, which also removes the bundle's files and state.
			if t.Failed() {
				_, _, _ = v.WithoutDeadline().RunCLI("bundle", "destroy", "--auto-approve")
			}
			sweepSubtest(v, referencePlan)
		})
	}
	// On cloud the new bundle has a new unique name, which the step's key names as [NAME].
	fault.normalize = pathNormalizer(v.UniqueName())
	change.prepare(v, got)
	faults := v.RequestFaults()
	faults.SetInterceptor(fault)
	stdout, stderr, err := v.RunCLI("bundle", "deploy", "--auto-approve")
	faults.SetInterceptor(nil)
	AssertNoPanicOrInternalError(t, stdout+stderr, err)
	require.Truef(t, fault.fired(), "the deploy sent no request matching %s:\n%s%s", fault, stdout, stderr)
	got.noteIDs(v)

	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	if err == nil {
		require.Falsef(t, fault.appliedNothing(), "the deploy succeeded although %s:\n%s%s", fault, stdout, stderr)
		verifyNoDriftJSON(t, planJSON, "detected", capsWait(v))
	} else {
		plan := decodeInterruptedPlan(t, planJSON)
		// For an update v1's deploy wrote the state; a create interrupted before anything was
		// created leaves none.
		stateRecorded := stateWritten(v) && sameNodeState(t, reference, readState(v), got, target)
		// The engine saves the state of an update before its wait, so the state
		// doesn't tell a failed wait from a failed read after it; the error does.
		waitFailed := strings.Contains(stdout+stderr, "waiting after updating")
		if want := fault.want(stateRecorded, waitFailed, settled(target, plan.Plan[target].RemoteState)); want != nil {
			assert.Containsf(t, want, plan.Plan[target].Action, "after the deploy interrupted by %s, the plan must %s %s:\n%s", fault, strings.Join(want, " or "), target, planJSON)
		}
		for _, dependent := range dependents(plan, target) {
			// A dependent that the change leaves alone is rightly skipped.
			if referencePlan.Plan[dependent].Action == "skip" {
				continue
			}
			assert.NotEqualf(t, "skip", plan.Plan[dependent].Action, "%s depends on %s, so the deploy interrupted by %s skipped it, and the plan must show it pending:\n%s", dependent, target, fault, planJSON)
		}
	}

	deployAndNote(v, got)
	VerifyNoDrift(v)
	got.capture(v)
	assertSameEnd(t, reference, got)
	destroy(v)
}

func deployAndNote(v Variant, e *end) {
	v.MustCLI("bundle", "deploy", "--auto-approve")
	e.noteIDs(v)
}

// destroy destroys the bundle and runs the config's cleanup hook. The harness runs that hook only
// in the variant's last workspace. On cloud the sweep that follows runs the hook (sweepNamed).
func destroy(v Variant) {
	v.MustCLI("bundle", "destroy", "--auto-approve")
	if !v.Cloud() {
		v.Cleanup(false)
	}
}

// useNewBundle switches the variant to a new, empty workspace and renders the bundle again, which
// runs the config's init hook there. It empties the bundle dir first, removing the local state and
// the files of the init hook. It keeps databricks.yml, because the init hook's CLI calls need one.
// RenderConfig rewrites it.
func useNewBundle(v Variant) {
	v.UseNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()
}

// clearBundleDir removes everything from the bundle dir but databricks.yml.
func clearBundleDir(v Variant) {
	entries, err := os.ReadDir(v.TmpDir())
	require.NoError(v.T(), err)
	for _, entry := range entries {
		if entry.Name() != "databricks.yml" {
			require.NoError(v.T(), os.RemoveAll(filepath.Join(v.TmpDir(), entry.Name())))
		}
	}
}

type interruptedPlan struct {
	Plan map[string]planEntry `json:"plan"`
}

type planEntry struct {
	Action      string          `json:"action"`
	DependsOn   []dependsOn     `json:"depends_on"`
	RemoteState json.RawMessage `json:"remote_state"`
}

type dependsOn struct {
	Node string `json:"node"`
}

func decodeInterruptedPlan(t require.TestingT, planJSON string) interruptedPlan {
	var p interruptedPlan
	require.NoError(t, json.Unmarshal([]byte(planJSON), &p), "invalid plan JSON:\n%s", planJSON)
	return p
}

// changedNodes returns the sorted keys of the nodes whose action is one of actions. planJSON is
// only for the failure message.
func changedNodes(t require.TestingT, plan interruptedPlan, planJSON string, actions []string) []string {
	var keys []string
	for key, entry := range plan.Plan {
		if slices.Contains(actions, entry.Action) {
			keys = append(keys, key)
		}
	}
	require.NotEmptyf(t, keys, "the plan has no node to %v:\n%s", actions, planJSON)
	slices.Sort(keys)
	return keys
}

// dependents returns the keys of the nodes that depend on target, directly or through other nodes.
func dependents(plan interruptedPlan, target string) []string {
	blocked := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for node, entry := range plan.Plan {
			if blocked[node] || node == target {
				continue
			}
			for _, dep := range entry.DependsOn {
				if dep.Node == target || blocked[dep.Node] {
					blocked[node] = true
					changed = true
					break
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(blocked))
}

// changeStep is a request a node sends during its change (a create, an update), as the
// reference deploy sent it.
type changeStep struct {
	// name is the subtest name, such as jobs-create.
	name string
	// key is the request's method and normalized path. It is the same in every run.
	key string
	// occurrence counts the node's requests with this key up to and including this one, from 1.
	occurrence int
	// first is true for the node's first change that the backend accepted, such as its create.
	first bool
	// read is true for a GET or HEAD.
	read bool
}

// changeSteps returns the steps of node's change, in order: the distinct requests the reference
// sent for node from its first change on. It returns nil if the reference made no change to node.
//
// The first change is the first one the backend accepted. The backend can reject a create, and the
// CLI then sends it again, for example after making a missing parent folder. So a step records
// which occurrence of its request it is. A repeated request, such as a poll, is one step: its first
// occurrence. Writes of workspace files are not steps. The engine sends them for a resource, but
// they change only the deployment's files.
func changeSteps(node string, requests []testserver.RecordedRequest, normalize func(string) string) []changeStep {
	first := slices.IndexFunc(requests, func(r testserver.RecordedRequest) bool { return isChange(r, node) && r.Status/100 == 2 })
	if first < 0 {
		return nil
	}
	var steps []changeStep
	seen := map[string]int{}
	stepped := map[string]bool{}
	names := map[string]bool{}
	for i, r := range requests {
		if r.Resource != node || isWorkspaceFileRequest(r.Path) {
			continue
		}
		key := r.Method + " " + normalize(r.Path)
		seen[key]++
		if i < first || stepped[key] {
			continue
		}
		stepped[key] = true
		steps = append(steps, changeStep{
			name:       uniqueStepName(names, stepName(normalize(r.Path)), r.Method),
			key:        key,
			occurrence: seen[key],
			first:      i == first,
			read:       r.Method == http.MethodGet || r.Method == http.MethodHead,
		})
	}
	return steps
}

// isChange reports whether r is a request of target that changes something. Reads and writes of
// workspace files don't count.
func isChange(r testserver.RecordedRequest, target string) bool {
	return r.Resource == target && r.Method != http.MethodGet && r.Method != http.MethodHead && !isWorkspaceFileRequest(r.Path)
}

func isWorkspaceFileRequest(path string) bool {
	return strings.HasPrefix(path, "/api/2.0/workspace/") || strings.HasPrefix(path, "/api/2.0/workspace-files/")
}

// apiVersionSegment matches a path segment that is an API version, such as 2.2 or v1.
var apiVersionSegment = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(v\d+(\.\d+)?|\d+\.\d+)$`) })

// pathNormalizer returns a function that makes a request path the same in every run. It replaces
// the variant's unique name with [NAME], and a path segment that holds a digit, such as an id,
// with [ID]. API versions, such as 2.2 or v1, are kept.
func pathNormalizer(uniqueName string) func(string) string {
	return func(path string) string {
		segments := strings.Split(strings.ReplaceAll(path, uniqueName, "[NAME]"), "/")
		for i, s := range segments {
			if !apiVersionSegment().MatchString(s) && strings.ContainsAny(s, "0123456789") {
				segments[i] = "[ID]"
			}
		}
		return strings.Join(segments, "/")
	}
}

// stepName returns a short name for a request from its normalized path. It joins the path's
// segments with "-", leaving out "api", the API version, ids and names. For example,
// /api/2.2/jobs/create becomes jobs-create.
func stepName(path string) string {
	var parts []string
	for s := range strings.SplitSeq(path, "/") {
		if s == "" || s == "api" || apiVersionSegment().MatchString(s) || strings.Contains(s, "[") {
			continue
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "-")
}

// uniqueStepName returns name if no other step of the node has it yet. Otherwise it adds the
// request's method, as for a GET after a PUT to the same path, and then a number if needed.
func uniqueStepName(names map[string]bool, name, method string) string {
	if name == "" {
		name = strings.ToLower(method)
	}
	unique := name
	if names[unique] {
		name += "-" + strings.ToLower(method)
		unique = name
	}
	for i := 2; names[unique]; i++ {
		unique = fmt.Sprintf("%s-%d", name, i)
	}
	names[unique] = true
	return unique
}

// resourceFault is the testserver.RequestInterceptor that interrupts the deploy of target at step.
// It tells the requests of target apart by their resource key.
type resourceFault struct {
	mu     sync.Mutex
	target string
	// action is the target's action in the reference plan, such as create.
	action    string
	step      changeStep
	kind      string
	normalize func(string) string
	// seen counts the target's requests that match step, until the fault starts.
	seen int
	// failed holds the keys of the requests the fault failed, in order.
	failed []string
}

func (f *resourceFault) String() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fmt.Sprintf("a backend error on %s (%s at %s, failed %v)", f.target, f.kind, f.step.name, f.failed)
}

// remoteSettled holds, by resource type, the check that a plan's remote_state shows a resource
// with nothing left to apply. For these types a skip after a failed read is right when the remote
// it read had settled: the planner updates a resource that is still settling. The types are the
// ones checked against a cloud run so far. An app's Status reports only DELETING, so a skip can't
// tell it settled: the wait_plans_skip_* rules in interrupted_create/test.toml track what that
// loses.
var remoteSettled = map[string]func(remote json.RawMessage) bool{
	"model_serving_endpoints": func(remote json.RawMessage) bool {
		var r struct {
			EndpointDetails struct {
				State struct {
					ConfigUpdate string `json:"config_update"`
				} `json:"state"`
			} `json:"endpoint_details"`
		}
		return json.Unmarshal(remote, &r) == nil && r.EndpointDetails.State.ConfigUpdate == "NOT_UPDATING"
	},
}

// settled reports whether the plan's remote_state shows target settled, for a type in remoteSettled.
func settled(target string, remote json.RawMessage) bool {
	check := remoteSettled[resourceType(target)]
	return check != nil && len(remote) > 0 && check(remote)
}

// want returns the target's actions the plan may show after the interrupted deploy: the
// reference's, unless the deploy got further. A create that applied leaves an update; after a
// failed read, a skip too if the state recorded the create and the remote the plan read had settled
// (remoteSettled), as a serving endpoint without a config is at once. A failed write may have left
// work the state can't show. For an update, see InterruptedUpdate. stateRecorded: the state already
// holds the target as the reference's end does. waitFailed: the deploy failed in the wait after the
// update. readSettled: the plan's remote_state shows the target settled (settled).
func (f *resourceFault) want(stateRecorded, waitFailed, readSettled bool) []string {
	settledRead := f.step.read && stateRecorded && readSettled
	switch {
	case f.action == "create" && !f.appliedNothing() && settledRead:
		return []string{"update", "skip"}
	case f.action == "create" && !f.appliedNothing():
		return []string{"update"}
	case f.action == "update" && !f.appliedNothing() && stateRecorded && !waitFailed:
		return []string{"skip"}
	case f.action == "update" && !f.appliedNothing() && settledRead:
		// The wait's poll failed: as for a create, the plan read the remote settled since.
		return []string{"update", "skip"}
	case f.action == "recreate":
		// See InterruptedRecreate. Even a fault before anything applied can leave a create: a
		// parent's recreate already removed the target with it.
		return nil
	default:
		return []string{f.action}
	}
}

// appliedNothing reports whether the fault failed the node's first change before it applied.
func (f *resourceFault) appliedNothing() bool {
	return f.step.first && !testserver.FaultRunsHandler(f.kind)
}

// FaultKind returns the fault for r, or "" to let it through. It fails nothing before the step's
// request. It fails that request with kind, and every later request of target with lastingFault.
func (f *resourceFault) FaultKind(r testserver.RecordedRequest) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Resource != f.target {
		return ""
	}
	if len(f.failed) == 0 {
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
	f.failed = append(f.failed, r.Key)
	return lastingFault
}

func (f *resourceFault) Responded(testserver.RecordedRequest) {}

func (f *resourceFault) fired() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.failed) > 0
}

func formatRequests(requests []testserver.RecordedRequest) string {
	var lines []string
	for _, r := range requests {
		lines = append(lines, r.Key+" "+r.Resource)
	}
	return strings.Join(lines, "\n")
}
