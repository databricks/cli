package invariant

import (
	"maps"
	"net/http"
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

// Recovery is a state-changing command other than deploy, such as bind, unbind or destroy, that the
// recovery suites stop at every point and run again. See RunRecovery.
type Recovery struct {
	// Targets returns what the command acts on, from the plan of the config before anything is
	// deployed: the resources to bind or unbind, one "bundle" for destroy. Each target is a subtest
	// with its own reference.
	Targets func(plan map[string]planEntry) []RecoveryTarget
	// Setup makes what the command starts from, in place of the deploy of the config. Nil deploys.
	Setup func(v Variant)
	// Before runs after the deploy and before the command, such as the unbind that leaves a
	// resource for bind to bind.
	Before func(v Variant, tg RecoveryTarget)
	// Command is the command under test, with --auto-approve where it asks.
	Command func(tg RecoveryTarget) []string
	// Rerun is the command run again, Command with --force-lock if nil.
	Rerun func(tg RecoveryTarget) []string
	// Tolerated reports whether an error of the command run again after the crash or the failure is
	// what a command that had finished may answer, such as bind's "already bound to the requested
	// ID". Nil tolerates none.
	Tolerated func(output string) bool
	// After runs after the command that recovers, before the end is captured: the deploy after a
	// bind. Nil runs nothing.
	After func(v Variant)
	// NoState says the command leaves no engine state, as destroy does: only the backend and the
	// local files' absence are compared.
	NoState bool
}

// RecoveryTarget is a node the command acts on, by state key, such as resources.jobs.foo, and its
// config key (jobs.foo) and id once deployed.
type RecoveryTarget struct {
	Key, ConfigKey, ID string
}

// BindTargets returns the top-level resources the plan creates: each can be bound and unbound.
func BindTargets(plan map[string]planEntry) []RecoveryTarget {
	var out []RecoveryTarget
	for _, key := range slices.Sorted(maps.Keys(plan)) {
		parts := strings.Split(key, ".")
		if len(parts) != 3 || parts[0] != "resources" || plan[key].Action != "create" {
			continue
		}
		out = append(out, RecoveryTarget{Key: key, ConfigKey: parts[1] + "." + parts[2]})
	}
	return out
}

// RunRecovery checks that a command other than deploy that stops at any point, because its process
// died or the backend kept failing, is finished by running it again: the backend, the engine state
// and the plan end as after the command that ran through.
//
// For every target (Recovery.Targets) the suite makes a reference in a recorded workspace: it
// deploys the config, runs Before, records the command's timeline as the crashed suites do
// (recordCommand: its writes, its WAL changes and the changes of .databricks), runs After, and
// captures the end: the backend, the engine state and every node's action in the next plan.
//
// Then two kinds of subtest, each on a new fake server with the recording replayed up to its start:
//   - <target>/crash/<event>: the process died at the cut after the event, as in CrashedCreate. The
//     WAL lines written so far and .databricks as the event left it are restored.
//   - <target>/interrupt/<step>/<before|after>: the backend failed the command's request at step,
//     before or after applying it, and every request after it (lastingFault): the process ran its
//     error paths, then exited. Reads only have before.
//
// After that, the command runs again with --force-lock: the dead process may hold the lock, and the
// failed one couldn't release it. It must succeed or fail as Tolerated allows; then After runs, and
// the end must equal the reference's.
func RunRecovery(v Variant, r Recovery) {
	t := v.T()
	if !v.InProcess() {
		t.Skip("the recovery suites need the in-process CLI: its WAL is in memory")
	}
	if v.Cloud() {
		t.Skip("the recovery suites replay recordings of the fake server")
	}
	v.SetEnv(direct.ResourceHeaderEnv, "1")
	v.SetEnv(bundleenv.EngineParallelismVariable, "1")

	plan := decodeInterruptedPlan(t, v.MustCLI("bundle", "plan", "-o", "json"))
	targets := r.Targets(plan.Plan)
	if len(targets) == 0 {
		t.Skip("the config has no target for the command")
	}
	for _, tg := range targets {
		t.Run(strings.TrimPrefix(tg.Key, "resources."), func(t *testing.T) {
			runRecoveryTarget(v.WithT(t), r, tg)
		})
	}
}

// recoveryReference is what the command did when it ran through.
type recoveryReference struct {
	tl      *timeline
	end     *end
	actions map[string]string
	// deployIDs are the ids the deploy before the command noted: unbind drops a target's id from
	// the state, but the backend still names the resource by it.
	deployIDs map[string]string
	target    RecoveryTarget
}

func runRecoveryTarget(v Variant, r Recovery, tg RecoveryTarget) {
	t := v.T()
	ws := v.RecordNewWorkspace()
	clearBundleDir(v)
	v.RenderConfig()

	ref := &recoveryReference{end: newEnd(v)}
	if r.Setup != nil {
		r.Setup(v)
		ref.end.noteIDs(v)
	} else {
		deployAndNote(v, ref.end)
	}
	ref.deployIDs = maps.Clone(ref.end.ids)
	if tg.Key != "bundle" {
		tg.ID = ref.end.ids[tg.Key]
		require.NotEmptyf(t, tg.ID, "the deploy left no id for %s", tg.Key)
	}
	ref.target = tg
	if r.Before != nil {
		r.Before(v, tg)
	}
	ref.tl = recordCommand(v, crashOptions{recording: ws}, -1, r.Command(tg)...)
	if r.After != nil {
		r.After(v)
	}
	ref.end.noteIDs(v)
	ref.actions = planActions(v)
	captureRecoveryEnd(v, r, ref.end)

	t.Run("crash", func(t *testing.T) {
		for _, c := range ref.tl.cuts() {
			t.Run(c.name, func(t *testing.T) {
				runRecoveryCase(v.WithT(t), r, ref, "crash/"+c.name, func(v Variant) {
					v.UseReplayedWorkspace(ref.tl.recording, ref.tl.requestsAt(c))
					wal, files := ref.tl.at(t, c)
					restoreLocalFiles(v, files)
					store := dstate.NewMemoryWALStore()
					for path, data := range wal {
						require.NoError(t, store.WriteFile(path, data))
					}
					v.SetWALStore(store)
				})
			})
		}
	})

	normalize := pathNormalizer(v.UniqueName())
	t.Run("interrupt", func(t *testing.T) {
		for _, step := range commandSteps(ref.tl.recording.Requests[ref.tl.startRequests:], normalize) {
			kinds := []string{testserver.FaultBadGateway, testserver.FaultBadGatewayLate}
			if step.read {
				kinds = kinds[:1]
			}
			for _, kind := range kinds {
				when := "before"
				if testserver.FaultRunsHandler(kind) {
					when = "after"
				}
				t.Run(step.name+"/"+when, func(t *testing.T) {
					runRecoveryCase(v.WithT(t), r, ref, "interrupt/"+step.name+"/"+when, func(v Variant) {
						v.UseReplayedWorkspace(ref.tl.recording, ref.tl.startRequests)
						restoreLocalFiles(v, ref.tl.startFiles)
						v.SetWALStore(dstate.NewMemoryWALStore())
						fault := &commandFault{step: step, kind: kind, normalize: normalize}
						faults := v.RequestFaults()
						faults.SetInterceptor(fault)
						stdout, stderr, err := v.RunCLI(r.Command(tg)...)
						faults.SetInterceptor(nil)
						AssertNoPanicOrInternalError(v.T(), stdout+stderr, err)
						require.Truef(v.T(), fault.fired(), "the command sent no request matching %s:\n%s%s", step.key, stdout, stderr)
					})
				})
			}
		}
	})

	// The harness destroys the bundle in the variant's last workspace, with the local files the
	// reference left.
	restoreLocalFiles(v, ref.tl.endFiles)
}

// runRecoveryCase stops the command with stop, runs it again and compares the end with the
// reference.
func runRecoveryCase(v Variant, r Recovery, ref *recoveryReference, name string, stop func(v Variant)) {
	t := v.T()
	if rule := v.ExcludedBy("SUBTEST=" + strings.TrimPrefix(ref.target.Key, "resources.") + "/" + name); rule != "" {
		t.Skipf("excluded by EnvMatrixExclude.%s", rule)
	}
	stop(v)
	args := append(r.Command(ref.target), "--force-lock")
	if r.Rerun != nil {
		args = r.Rerun(ref.target)
	}
	stdout, stderr, err := v.RunCLI(args...)
	AssertNoPanicOrInternalError(t, stdout+stderr, err)
	if err != nil && (r.Tolerated == nil || !r.Tolerated(stdout+stderr)) {
		require.NoErrorf(t, err, "%s after the stop failed:\n%s%s", strings.Join(args, " "), stdout, stderr)
	}
	if r.After != nil {
		r.After(v)
	}
	got := newEnd(v)
	maps.Copy(got.ids, ref.deployIDs)
	got.noteIDs(v)
	actions := planActions(v)
	assert.Equalf(t, ref.actions, actions, "the plan after the recovered command differs from the reference's:\n%s%s", stdout, stderr)
	captureRecoveryEnd(v, r, got)
	assertSameEnd(t, ref.end, got)
}

// captureRecoveryEnd is end.capture, also for a command that leaves no engine state.
func captureRecoveryEnd(v Variant, r Recovery, e *end) {
	if !r.NoState {
		e.capture(v)
		return
	}
	if snapshot := v.WorkspaceSnapshot(); len(snapshot) > 0 {
		e.backendText = indentJSON(v.T(), decodeBackend(v.T(), string(snapshot), e))
	}
	files := slices.Sorted(maps.Keys(snapshotLocalFiles(v)))
	e.stateText = strings.Join(files, "\n")
}

// planActions returns every node's action in the plan, by key.
func planActions(v Variant) map[string]string {
	plan := decodeInterruptedPlan(v.T(), v.MustCLI("bundle", "plan", "-o", "json"))
	out := map[string]string{}
	for key, entry := range plan.Plan {
		out[key] = entry.Action
	}
	return out
}

// commandSteps returns the distinct requests of a command, in order, by method and normalized
// path, as changeSteps does for a node. Concurrent file uploads are left out: their order differs
// between runs.
func commandSteps(requests []testserver.RecordedRequest, normalize func(string) string) []changeStep {
	var steps []changeStep
	seen := map[string]int{}
	names := map[string]bool{}
	for _, r := range requests {
		if strings.HasPrefix(r.Path, "/api/2.0/workspace-files/import-file/") && !strings.HasSuffix(r.Path, "/resources.json") && !strings.HasSuffix(r.Path, "/deploy.lock") {
			continue
		}
		key := r.Method + " " + normalize(r.Path)
		seen[key]++
		if seen[key] > 1 {
			continue
		}
		node := nodeName(r.Resource)
		steps = append(steps, changeStep{
			name:       node + "/" + uniqueStepName(names, strings.TrimPrefix(writeName(r.Path, normalize), "write-"), r.Method),
			key:        key,
			occurrence: 1,
			read:       r.Method == http.MethodGet || r.Method == http.MethodHead,
		})
	}
	return steps
}

// commandFault fails the first request matching step with kind, and every request after it with
// lastingFault: the backend became unreachable at step.
type commandFault struct {
	mu        sync.Mutex
	step      changeStep
	kind      string
	normalize func(string) string
	failed    []string
}

func (f *commandFault) FaultKind(r testserver.RecordedRequest) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.failed) == 0 {
		if r.Method+" "+f.normalize(r.Path) != f.step.key {
			return ""
		}
		f.failed = append(f.failed, r.Key)
		return f.kind
	}
	f.failed = append(f.failed, r.Key)
	return lastingFault
}

func (f *commandFault) Responded(testserver.RecordedRequest) {}

func (f *commandFault) fired() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.failed) > 0
}

// bindAlreadyBound is bind's answer when the state already holds the resource with the same id.
const bindAlreadyBound = "and it is bound to the requested ID"

// BindRecovery is bind_recovery: bind a resource that was deployed and then unbound, then deploy.
var BindRecovery = Recovery{
	Targets: BindTargets,
	Before: func(v Variant, tg RecoveryTarget) {
		v.MustCLI("bundle", "deployment", "unbind", tg.ConfigKey)
	},
	Command: func(tg RecoveryTarget) []string {
		return []string{"bundle", "deployment", "bind", tg.ConfigKey, tg.ID, "--auto-approve"}
	},
	Tolerated: func(output string) bool { return strings.Contains(output, bindAlreadyBound) },
	After: func(v Variant) {
		v.MustCLI("bundle", "deploy", "--auto-approve")
		VerifyNoDrift(v)
	},
}

// UnbindRecovery is unbind_recovery: unbind a deployed resource. The resource stays in the
// workspace, and the state drops it and its permissions or grants.
var UnbindRecovery = Recovery{
	Targets: BindTargets,
	Command: func(tg RecoveryTarget) []string {
		return []string{"bundle", "deployment", "unbind", tg.ConfigKey}
	},
}

// MigrateRecovery is migrate_recovery: migrate the config's recorded Terraform deployment (see the
// migrate suite) to the direct engine.
var MigrateRecovery = Recovery{
	Targets: func(map[string]planEntry) []RecoveryTarget {
		return []RecoveryTarget{{Key: "bundle"}}
	},
	Setup: func(v Variant) {
		v.ReplayTFState(v.FixturePath(".requests.json"), v.FixturePath(".tfstate"))
	},
	Command: func(RecoveryTarget) []string {
		// --noplancheck: see the migrate suite; the plan after the command checks the same.
		return []string{"bundle", "deployment", "migrate", "--noplancheck"}
	},
	// migrate takes no lock.
	Rerun: func(RecoveryTarget) []string {
		return []string{"bundle", "deployment", "migrate", "--noplancheck"}
	},
	Tolerated: func(output string) bool { return strings.Contains(output, "already using direct engine") },
	After:     VerifyNoDriftAfterReplay,
}

// DestroyRecovery is destroy_recovery: destroy the deployed bundle.
var DestroyRecovery = Recovery{
	Targets: func(map[string]planEntry) []RecoveryTarget {
		return []RecoveryTarget{{Key: "bundle"}}
	},
	Command: func(RecoveryTarget) []string {
		return []string{"bundle", "destroy", "--auto-approve"}
	},
	NoState: true,
}
