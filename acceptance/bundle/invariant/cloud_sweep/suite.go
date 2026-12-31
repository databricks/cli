// Package cloudsweep checks the cloud sweepers against the fake server: after a deploy and a
// second deploy that lost the first one's state, which leaves duplicates where the backend allows
// them, a sweep by the variant's unique name must leave nothing with that name in the workspace.
package cloudsweep

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("cloud_sweep", run)
}

func run(v invariant.Variant) {
	t := v.T()
	if reason := invariant.CloudUnsweepable(v); reason != "" {
		t.Skip(reason)
	}
	v.MustCLI("bundle", "deploy", "--auto-approve")
	ids := invariant.StateIDs(v)
	jobs := 0
	for key := range ids {
		if strings.HasPrefix(key, "resources.jobs.") && strings.Count(key, ".") == 2 {
			jobs++
		}
	}
	invariant.ForgetDeploy(v)
	// A name-unique type rejects the second create, which the sweep doesn't care about.
	_, _, _ = v.RunCLI("bundle", "deploy", "--auto-approve")
	// The second deploy has the same keys with other ids: both copies must be gone.
	idSets := []map[string]string{ids, invariant.StateIDs(v)}

	marker := v.UniqueName()
	api := invariant.CLIAPI{V: v}
	if jobs > 0 {
		// Job names aren't unique, so the second deploy made a second copy of each: what the sweep
		// must find without a state that records it.
		found, err := invariant.Sweep(t.Context(), api, invariant.SweepOptions{Types: []string{"jobs"}, Substr: marker, DryRun: true, Logf: t.Logf})
		require.NoError(t, err)
		require.Equal(t, 2*jobs, found.Before["jobs"], "jobs after the second deploy")
	}
	// The fake finishes a delete at once, an app's on the second list after it.
	counts, err := invariant.Sweep(t.Context(), api, invariant.SweepOptions{Substr: marker, Wait: time.Minute, Poll: time.Millisecond, Logf: t.Logf})
	require.NoError(t, err)
	assert.Empty(t, counts.Leftovers)
	var snapshot any
	require.NoError(t, json.Unmarshal(v.WorkspaceSnapshot(), &snapshot))
	// The fake's records of materialization set creates and of long-running operations name what
	// they made; they are no workspace objects.
	for _, records := range []string{"MaterializationSetCreates", "Operations", "PostgresOperations"} {
		delete(snapshot.(map[string]any), records)
	}
	// A deleted experiment stays, on the cloud too: it has no purge API, and its name is free at
	// once (AWS, 2026-12).
	if experiments, ok := snapshot.(map[string]any)["Experiments"].(map[string]any); ok {
		maps.DeleteFunc(experiments, func(_ string, e any) bool {
			stage, _ := e.(map[string]any)["experiment"].(map[string]any)["lifecycle_stage"].(string)
			return stage == "deleted"
		})
	}
	assert.Empty(t, pathsWith(snapshot, "", marker), "the workspace still has something named after the variant")
	// What the deploys created must be gone whatever its name: a name without the marker is a
	// leftover no sweep finds. The fake keeps a deleted object's permissions and libraries by its
	// id, where the cloud drops them with it; nothing reads them for a deleted id.
	objects := maps.Clone(snapshot.(map[string]any))
	delete(objects, "Permissions")
	delete(objects, "ClusterLibraries")
	// Short ids, such as a job's number, would match unrelated values.
	for _, ids := range idSets {
		for key, id := range ids {
			if len(id) >= 8 {
				assert.Emptyf(t, pathsWith(objects, "", id), "%s (%s) is still in the workspace after the sweep", key, id)
			}
		}
	}
}

// pathsWith returns the paths in v of the strings and object keys that contain s.
func pathsWith(v any, at, s string) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if strings.Contains(k, s) {
				out = append(out, at+"/"+k)
				continue
			}
			out = append(out, pathsWith(v[k], at+"/"+k, s)...)
		}
	case []any:
		for i, x := range v {
			out = append(out, pathsWith(x, fmt.Sprintf("%s[%d]", at, i), s)...)
		}
	case string:
		if strings.Contains(v, s) {
			out = append(out, at)
		}
	}
	return out
}
