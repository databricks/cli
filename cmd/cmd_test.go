package cmd

import (
	"testing"

	skillscmd "github.com/databricks/cli/cmd/skills"
	"github.com/stretchr/testify/assert"
)

func TestRootCommandNamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	// The skills group is registered separately so it can be disabled, but it
	// still must not clash with a workspace command.
	specs := append(topLevelSpecs(), skillscmd.Spec)
	for _, spec := range specs {
		assert.False(t, seen[spec.Name()], "duplicate top-level command %q", spec.Name())
		seen[spec.Name()] = true
	}
}
