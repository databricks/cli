package sdkgo

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestCommands returns constructors of a legacy and a modular command that record
// which of their pre-run hooks ran.
func newTestCommands(ran *[]string) (legacy, modular func() *cobra.Command) {
	legacy = func() *cobra.Command {
		return &cobra.Command{
			Use: "legacy",
			PreRunE: func(*cobra.Command, []string) error {
				*ran = append(*ran, "legacy")
				return nil
			},
		}
	}
	modular = func() *cobra.Command {
		return &cobra.Command{
			Use: "modular",
			PreRunE: func(*cobra.Command, []string) error {
				*ran = append(*ran, "modular")
				return nil
			},
		}
	}
	return legacy, modular
}

// runPreRun runs cmd's PreRunE with ctx, as cobra does once it parsed the flags.
func runPreRun(ctx context.Context, cmd *cobra.Command) error {
	cmd.SetContext(ctx)
	return cmd.PreRunE(cmd, nil)
}

func TestNewCommandSelectsTheSDK(t *testing.T) {
	testCases := []struct {
		name     string
		value    string
		defaults map[string]bool
		want     string
		wantLog  string
	}{
		{
			name:    "unset",
			want:    "legacy",
			wantLog: "Using the legacy Go SDK for cluster-policies commands",
		},
		{
			name:     "unset uses the default table",
			defaults: map[string]bool{"cluster-policies": true},
			want:     "modular",
			wantLog:  "Using the modular Go SDK for cluster-policies commands",
		},
		{
			name:    "legacy",
			value:   "legacy",
			want:    "legacy",
			wantLog: "Using the legacy Go SDK for cluster-policies commands",
		},
		{
			name:     "legacy overrides the default table",
			value:    "legacy",
			defaults: map[string]bool{"cluster-policies": true},
			want:     "legacy",
			wantLog:  "Using the legacy Go SDK for cluster-policies commands",
		},
		{
			name:    "modular",
			value:   "modular",
			want:    "modular",
			wantLog: "Using the modular Go SDK for cluster-policies commands",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var ran []string
			legacy, modular := newTestCommands(&ran)
			buildCtx, buildLogs := captureLogs(env.Set(t.Context(), EnvVar, tc.value))
			cmd := newCommand(buildCtx, "cluster-policies", tc.defaults, legacy, modular)
			assert.Equal(t, tc.want, cmd.Use)
			assert.Empty(
				t,
				buildLogs.String(),
				"the command logs the selection when it runs",
			)

			runCtx, runLogs := captureLogs(t.Context())
			require.NoError(t, runPreRun(runCtx, cmd))
			assert.Equal(t, []string{tc.want}, ran)
			assert.Contains(t, runLogs.String(), tc.wantLog)
		})
	}
}

func TestNewCommandFailsOnAnInvalidValue(t *testing.T) {
	var ran []string
	legacy, modular := newTestCommands(&ran)
	ctx := env.Set(t.Context(), EnvVar, "new")
	cmd := newCommand(ctx, "cluster-policies", nil, legacy, modular)
	assert.Equal(t, "legacy", cmd.Use)
	err := runPreRun(t.Context(), cmd)
	assert.EqualError(t, err, `invalid value "new" for DATABRICKS_CLI_GO_SDK: `+
		`valid values are "legacy" and "modular", `+
		`or unset for the default of each command`)
	assert.Empty(t, ran)
}

func TestNewCommandRunsPreRun(t *testing.T) {
	ran := false
	legacy := func() *cobra.Command {
		return &cobra.Command{
			Use:    "legacy",
			PreRun: func(*cobra.Command, []string) { ran = true },
		}
	}
	cmd := newCommand(t.Context(), "cluster-policies", nil, legacy, nil)
	assert.Nil(t, cmd.PreRun)
	require.NoError(t, runPreRun(t.Context(), cmd))
	assert.True(t, ran)
}

func TestNewCommandWithoutPreRun(t *testing.T) {
	legacy := func() *cobra.Command { return &cobra.Command{Use: "legacy"} }
	cmd := newCommand(t.Context(), "cluster-policies", nil, legacy, nil)
	assert.NoError(t, runPreRun(t.Context(), cmd))
}

func TestNewCommandUsesTheDefaultTable(t *testing.T) {
	ctx := env.Set(t.Context(), EnvVar, "")
	groups := slices.Collect(maps.Keys(modularByDefault))
	for _, group := range append(groups, "not-a-group") {
		var ran []string
		legacy, modular := newTestCommands(&ran)
		cmd := NewCommand(ctx, group, legacy, modular)
		want := "legacy"
		if modularByDefault[group] {
			want = "modular"
		}
		assert.Equal(t, want, cmd.Use, group)
	}
}
