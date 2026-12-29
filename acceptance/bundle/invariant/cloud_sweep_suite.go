package invariant

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/env"
)

// The suites' side of the cloud sweepers, apart from cloud_sweep.go, which the harness runs for a
// whole batch: a file the harness uses counts as code of every suite.

// cloudSweepable reports whether every resource in the plan has a sweeper, and names the first
// one that hasn't.
func cloudSweepable(plan interruptedPlan) (bool, string) {
	for _, key := range slices.Sorted(maps.Keys(plan.Plan)) {
		if t := resourceType(key); t != "" && cloudSweepers[t].list == nil {
			return false, key
		}
	}
	return true, ""
}

// CloudSweepable reports whether every resource the config plans has a cloud sweeper.
func CloudSweepable(v Variant) bool {
	ok, _ := cloudSweepable(decodeInterruptedPlan(v.T(), v.MustCLI("bundle", "plan", "-o", "json")))
	return ok
}

// ForgetDeploy makes the next deploy of the variant's bundle start from nothing, as one that lost
// both the local and the remote state.
func ForgetDeploy(v Variant) {
	clearBundleDir(v)
	v.RenderConfig()
	// Every config names its bundle test-bundle-$UNIQUE_NAME, and deploys to the default target.
	v.MustCLI("workspace", "delete", "--recursive", "/Workspace/Users/"+v.CurrentUser()+"/.bundle/test-bundle-"+v.UniqueName()+"/default/state")
}

// sweepSubtest deletes what a cloud subtest may have left behind of the types in plan: whatever
// has the subtest's unique name. A leftover fails the subtest.
func sweepSubtest(v Variant, plan interruptedPlan) {
	t := v.T()
	// Not nil, which Sweep takes for every type: a plan without resources leaves the bundle's files.
	types := make([]string, 0, len(plan.Plan))
	for key := range plan.Plan {
		if rt := resourceType(key); rt != "" && !slices.Contains(types, rt) {
			types = append(types, rt)
		}
	}
	marker := v.UniqueName()
	// The subtest's context is canceled before its cleanups run.
	ctx := context.WithoutCancel(t.Context())
	dryRun := env.Get(ctx, CloudDryRunEnv) != ""
	counts, err := Sweep(ctx, CLIAPI{V: v}, types, marker, func(name string) bool { return strings.Contains(name, marker) }, dryRun, 30*time.Minute, t.Logf)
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
