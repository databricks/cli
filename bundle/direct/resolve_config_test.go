package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resolveAppAgainstState(t *testing.T, yml string) (*config.Root, error) {
	t.Helper()
	root, diags := config.LoadFromBytes("databricks.yml", []byte(yml))
	require.Empty(t, diags)
	// Nothing is deployed: every reference falls back to the config.
	b := &DeploymentBundle{}
	b.StateDB.Path = "state.json"
	return root, b.ResolveConfigAgainstState(root, structpath.NewPath(nil, "resources", "apps", "target"))
}

// A field that is not set resolves to its zero value, as references in the configuration do,
// so a list element that refers to it keeps its place.
func TestResolveConfigAgainstStateUnsetField(t *testing.T) {
	root, err := resolveAppAgainstState(t, `
resources:
  jobs:
    j:
      name: jobname
  apps:
    target:
      name: target
      source_code_path: ./app
      config:
        command: ["${resources.jobs.j.description}", "${resources.jobs.j.name}", "tail"]
        env:
          - name: A
            value: "desc=${resources.jobs.j.description}"
`)
	require.NoError(t, err)
	app := root.Resources.Apps["target"]
	assert.Equal(t, []string{"", "jobname", "tail"}, app.Config.Command)
	assert.Equal(t, "desc=", app.Config.Env[0].Value)
}

// A resolved value that doesn't fit its field fails the command instead of dropping the field.
func TestResolveConfigAgainstStateWrongType(t *testing.T) {
	_, err := resolveAppAgainstState(t, `
resources:
  apps:
    base:
      name: base
      source_code_path: ./base
    target:
      name: target
      source_code_path: ./app
      config:
        command: ${resources.apps.base.name}
        env:
          - name: A
            value: b
`)
	assert.ErrorContains(t, err, "resources.apps.target.config.command: expected")
}
