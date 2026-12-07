package cmd

import (
	"testing"

	"github.com/databricks/cli/cmd/root"
	skillscmd "github.com/databricks/cli/cmd/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRootCommandNamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	// The skills group is registered only behind DATABRICKS_SKILLS_PREVIEW, so
	// it is not in topLevelSpecs. It is checked here anyway, so a clash with a
	// workspace command is caught while the variable is off.
	specs := append(topLevelSpecs(), skillscmd.Spec)
	for _, spec := range specs {
		assert.False(t, seen[spec.Name()], "duplicate top-level command %q", spec.Name())
		seen[spec.Name()] = true
	}
}

func TestAirSSHIsRegisteredHidden(t *testing.T) {
	air := root.NewCommand(t.Context(), airSpec())

	ssh, _, err := air.Find([]string{"ssh"})

	require.NoError(t, err)
	assert.Equal(t, "ssh", ssh.Name())
	// Hidden until the backend that serves interactive runs is on.
	assert.True(t, ssh.Hidden)
}
