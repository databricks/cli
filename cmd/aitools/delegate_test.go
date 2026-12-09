package aitools

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunDelegatedInstallRecordsSkillsOnlyOnlyWhenAsked(t *testing.T) {
	for _, tc := range []struct {
		name             string
		recordSkillsOnly bool
	}{
		{
			name: "a caller that adds --skills-only itself",
		},
		{
			name:             "a caller that forwards the user's --skills-only",
			recordSkillsOnly: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupTestAgents(t)
			calls := setupInstallMock(t)

			cmd := &cobra.Command{Use: "caller"}
			cmd.SetContext(telemetry.WithNewLogger(cmdio.MockDiscard(t.Context())))
			err := RunDelegatedInstall(cmd, []string{"--skills-only", "--skills", "databricks-ai-runtime"}, tc.recordSkillsOnly)
			require.NoError(t, err)

			require.Len(t, *calls, 1)
			assert.Equal(t, []string{"databricks-ai-runtime"}, (*calls)[0].opts.SpecificSkills)
			assert.Equal(t, tc.recordSkillsOnly, (*calls)[0].opts.SkillsOnly)
		})
	}
}

func TestRunDelegatedInstallReturnsInstallError(t *testing.T) {
	cmd := &cobra.Command{Use: "caller"}
	cmd.SetContext(telemetry.WithNewLogger(cmdio.MockDiscard(t.Context())))
	err := RunDelegatedInstall(cmd, []string{"--skills-only", "--path", "x"}, false)
	assert.EqualError(t, err, "cannot use --skills-only with --path; --path always writes raw skill files")
}
