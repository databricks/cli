// Package cloudsweep checks the cloud sweepers against the fake server: after a deploy and a
// second deploy that lost the first one's state, which leaves duplicates where the backend allows
// them, a sweep by the variant's unique name must leave nothing with that name in the workspace.
package cloudsweep

import (
	"context"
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
	if !invariant.CloudSweepable(v) {
		t.Skip("the config has a type without a cloud sweeper")
	}
	v.MustCLI("bundle", "deploy", "--auto-approve")
	invariant.ForgetDeploy(v)
	// A name-unique type rejects the second create, which the sweep doesn't care about.
	_, _, _ = v.RunCLI("bundle", "deploy", "--auto-approve")

	marker := v.UniqueName()
	counts, err := invariant.Sweep(context.Background(), invariant.CLIAPI{V: v}, nil, marker, func(name string) bool { return strings.Contains(name, marker) }, false, time.Minute, t.Logf)
	require.NoError(t, err)
	assert.Empty(t, counts.Leftovers)
	var snapshot any
	require.NoError(t, json.Unmarshal(v.WorkspaceSnapshot(), &snapshot))
	// A deleted experiment stays, on the cloud too: it has no purge API, and its name is free at
	// once (AWS, 2026-12).
	if experiments, ok := snapshot.(map[string]any)["Experiments"].(map[string]any); ok {
		maps.DeleteFunc(experiments, func(_ string, e any) bool {
			stage, _ := e.(map[string]any)["experiment"].(map[string]any)["lifecycle_stage"].(string)
			return stage == "deleted"
		})
	}
	assert.Empty(t, pathsWith(snapshot, "", marker), "the workspace still has something named after the variant")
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
