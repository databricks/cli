// Package generate checks that every deployed resource can be generated back into a bundle that
// validates, and that a resource of the generic generate command, bound to the deployed one,
// plans no change.
package generate

import (
	_ "embed"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("generate", run)
}

// The job generator downloads the notebooks a job references; the configs point at
// /Shared/notebook.
//
//go:embed notebook.py
var notebook []byte

// ownGenerators are the types with a generator of their own, which writes paths under the bundle
// it generates into (job deployment metadata, pipeline libraries, alert and dashboard parent
// paths): bound to the resources of another bundle, they plan an update by design.
var ownGenerators = []string{"alerts", "apps", "dashboards", "genie_spaces", "jobs", "pipelines"}

const generatedConfig = `bundle:
  name: generated

include:
  - resources/*.yml
`

func run(v invariant.Variant) {
	t := v.T()
	v.MustCLI("bundle", "deploy")

	notebookPath := filepath.Join(t.TempDir(), "notebook.py")
	require.NoError(t, os.WriteFile(notebookPath, notebook, 0o600))
	v.MustCLI("workspace", "mkdirs", "/Shared")
	v.MustCLI("workspace", "import", "/Shared/notebook", "--format", "SOURCE", "--language", "PYTHON", "--file", notebookPath)

	ids := stateIDs(v)

	generated := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(generated, "databricks.yml"), []byte(generatedConfig), 0o600))

	// The commands below act on the generated bundle; the cleanup destroys the deployed one.
	v.SetEnv("DATABRICKS_BUNDLE_ROOT", generated)
	defer v.SetEnv("DATABRICKS_BUNDLE_ROOT", v.TmpDir())

	var generatedKeys, bound []string
	for _, key := range slices.Sorted(maps.Keys(ids)) {
		// Sub-resources such as resources.jobs.foo.permissions and grants are not generated, only
		// their parent: generate reads the parent alone and its configuration has neither.
		parts := strings.Split(key, ".")
		if len(parts) != 3 {
			continue
		}
		group, name, id := parts[1], parts[2], ids[key]
		require.NotEmptyf(t, id, "no ID for %s in the deployment state", key)
		generatedKeys = append(generatedKeys, key)

		// The directories are absolute: the job, pipeline and app generators resolve relative
		// ones against the working directory, not the bundle root.
		args := []string{"bundle", "generate", group, "--existing-id", id, "--key", name, "-d", filepath.Join(generated, "resources")}
		own := slices.Contains(ownGenerators, group)
		if own {
			sourceDir := filepath.Join(generated, "src")
			// Each app's files go to a directory of their own, so two apps do not collide.
			if group == "apps" {
				sourceDir = filepath.Join(sourceDir, name)
			}
			args = append(args, "-s", sourceDir)
		}
		v.MustCLI(args...)

		if !own {
			v.MustCLI("bundle", "deployment", "bind", name, id, "--auto-approve")
			bound = append(bound, key)
		}
	}
	// Every config deploys a resource; finding none means the state was not read, and the
	// suite would pass without generating anything.
	require.NotEmpty(t, generatedKeys, "no resource found in the deployment state to generate")

	if len(bound) > 0 {
		planJSON := v.MustCLI("bundle", "plan", "-o", "json")
		var plan struct {
			Plan map[string]struct {
				Action string `json:"action"`
			} `json:"plan"`
		}
		require.NoErrorf(t, json.Unmarshal([]byte(planJSON), &plan), "invalid plan JSON:\n%s", planJSON)
		var changed []string
		for _, key := range bound {
			if entry, ok := plan.Plan[key]; !ok || entry.Action != "skip" {
				changed = append(changed, key)
			}
		}
		require.Emptyf(t, changed, "bundle plan changes generated %s:\n%s", strings.Join(changed, ", "), planJSON)
	}

	v.MustCLI("bundle", "validate", "--strict")
}

// stateIDs returns the ID of every resource in the deployment state of the default target, by
// resource key.
func stateIDs(v invariant.Variant) map[string]string {
	raw, err := os.ReadFile(filepath.Join(v.TmpDir(), ".databricks", "bundle", "default", "resources.json"))
	require.NoError(v.T(), err)
	var state struct {
		State map[string]struct {
			ID string `json:"__id__"`
		} `json:"state"`
	}
	require.NoError(v.T(), json.Unmarshal(raw, &state))
	ids := make(map[string]string, len(state.State))
	for key, entry := range state.State {
		ids[key] = entry.ID
	}
	return ids
}
