package software_artifacts

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImportHasTheLaunchStageOfItsGroup(t *testing.T) {
	group := &cobra.Command{Use: Spec.Use}
	buildCommand(t.Context(), group)

	cmd, _, err := group.Find([]string{"import"})

	require.NoError(t, err)
	assert.Equal(t, "import", cmd.Name())
	assert.Equal(t, group.Annotations, cmd.Annotations)
}
