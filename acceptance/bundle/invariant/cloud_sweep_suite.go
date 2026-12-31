package invariant

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stretchr/testify/require"
)

// The suites' side of the cloud sweepers, apart from cloud_sweep.go, which the harness runs for a
// whole batch: a file the harness uses counts as code of every suite.

// CloudUnsampledEnv set to true makes the cloud runs of the interrupted and crashed suites run every
// step and every cut a cloud deploy can be stopped at, instead of a sample of each node's. The cuts
// after WAL lines but before the first node write, which the fake server runs, skip on cloud.
const CloudUnsampledEnv = "INVARIANT_CLOUD_UNSAMPLED"

// cloudSampled reports whether a cloud run samples the steps and cuts: by default it does, since
// each one is a deploy, which takes minutes.
func cloudSampled(v Variant) bool {
	unsampled, err := envBool(v.T().Context(), CloudUnsampledEnv)
	require.NoError(v.T(), err)
	return !unsampled
}

// cloudUnsweepableConfigs names the configs that leave something no sweep by name finds, with why.
var cloudUnsweepableConfigs = map[string]string{
	// Renaming the volume would break the config's recorded migrate fixture.
	"volume_path_job_ref.yml.tmpl": "its volume is named after a job id, which carries no marker",
}

// cloudUnsweepable returns why what the variant's plan creates can't all be swept on cloud, or "".
func cloudUnsweepable(v Variant, plan interruptedPlan) string {
	if reason := cloudUnsweepableConfigs[v.InputConfig()]; reason != "" {
		return reason
	}
	for _, key := range slices.Sorted(maps.Keys(plan.Plan)) {
		if t := resourceType(key); t != "" && cloudSweepers[sweeperType(t)].list == nil {
			return key + ": " + CloudSkipped[t]
		}
	}
	return ""
}

// CloudUnsweepable returns why what the variant's config creates can't all be swept on cloud, or "".
func CloudUnsweepable(v Variant) string {
	return cloudUnsweepable(v, decodeInterruptedPlan(v.T(), v.MustCLI("bundle", "plan", "-o", "json")))
}

// ForgetDeploy makes the next deploy of the variant's bundle start from nothing, as one that lost
// both the local and the remote state.
func ForgetDeploy(v Variant) {
	// Only the local state goes: rendering the config again would run its init hook a second
	// time, and the schema or table the hook created is still there.
	require.NoError(v.T(), os.RemoveAll(filepath.Join(v.TmpDir(), ".databricks")))
	// Every config names its bundle test-bundle-$UNIQUE_NAME, and deploys to the default target.
	v.MustCLI("workspace", "delete", "--recursive", "/Workspace/Users/"+v.CurrentUser()+"/.bundle/test-bundle-"+v.UniqueName()+"/default/state")
}

// referenceSweep sweeps what the variant's bundle, as named when it is made, leaves behind of the
// types in plan. Methods on a nil one do nothing.
type referenceSweep struct {
	v    Variant
	plan interruptedPlan
	name string
	done bool
}

func newReferenceSweep(v Variant, plan interruptedPlan) *referenceSweep {
	return &referenceSweep{v: v, plan: plan, name: v.UniqueName()}
}

// sweep runs the sweep once, after the reference's destroy, which only trashes some types, such as
// dashboards.
func (s *referenceSweep) sweep() {
	if s == nil || s.done {
		return
	}
	s.done = true
	sweepNamed(s.v, s.plan, s.name)
}

// fallback is for a defer: a variant that failed before the reference's destroy would leave
// everything behind in a run without a batch sweep. It destroys first, since the sweep deletes the
// bundle's files and state, which a destroy needs for what a failed list leaves. A defer, not a
// cleanup: the proxy sends requests with the variant's context, which is canceled before cleanups.
func (s *referenceSweep) fallback() {
	if s == nil || s.done {
		return
	}
	// The failed deploy may still hold the lock.
	_, _, _ = s.v.WithoutDeadline().RunCLI("bundle", "destroy", "--force-lock", "--auto-approve")
	s.sweep()
}

// sweepSubtest deletes what a cloud subtest may have left behind of the types in plan: whatever
// has the subtest's unique name. A leftover fails the subtest.
func sweepSubtest(v Variant, plan interruptedPlan) {
	sweepNamed(v, plan, v.UniqueName())
}

// subtestSweepPoll is the Poll of sweepNamed; a test against fake sweepers shortens it.
var subtestSweepPoll = CloudPoll

// sweepNamed deletes whatever of the types in plan has marker in its name, then runs the config's
// cleanup hook, which on cloud waits for it: the features sweep finds a feature through the
// schema the init hook made, which the cleanup hook drops. A leftover fails the test.
func sweepNamed(v Variant, plan interruptedPlan, marker string) {
	t := v.T()
	defer v.WithoutDeadline().Cleanup(false)
	// Not nil, which Sweep takes for every type: a plan without resources leaves the bundle's files.
	types := make([]string, 0, len(plan.Plan))
	for key := range plan.Plan {
		if rt := resourceType(key); rt != "" && !slices.Contains(types, sweeperType(rt)) {
			types = append(types, sweeperType(rt))
		}
	}
	// The subtest's context is canceled before its cleanups run, and the variant's timeout would
	// cut the sweep's wait short.
	ctx := context.WithoutCancel(t.Context())
	dryRun, err := CloudDryRun(ctx)
	if err != nil {
		t.Errorf("%s", err)
		return
	}
	counts, err := Sweep(ctx, CLIAPI{V: v.WithoutDeadline()}, SweepOptions{Types: types, Substr: marker, DryRun: dryRun, Wait: 30 * time.Minute, Poll: subtestSweepPoll, Logf: t.Logf})
	if err != nil {
		t.Errorf("%s", err)
		return
	}
	if dryRun {
		return
	}
	for _, typ := range slices.Sorted(maps.Keys(counts.Leftovers)) {
		t.Errorf("sweep: %d %s left after the sweep: %v", len(counts.Leftovers[typ]), typ, counts.Leftovers[typ])
	}
}

// resourceType returns the type of a resource key such as resources.jobs.foo, or "" for the
// permissions and grants of a resource, which go with it.
func resourceType(key string) string {
	parts := strings.Split(key, ".")
	if len(parts) != 3 || parts[0] != "resources" {
		return ""
	}
	return parts[1]
}

// StateIDs returns the ids of the resources in the variant's engine state, by resource key.
func StateIDs(v Variant) map[string]string {
	e := newEnd(v)
	e.noteIDs(v)
	return e.ids
}
