package sdkgo

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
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

// newGetPolicyCommands returns constructors of a legacy and a modular command that both
// get a policy through sdk-go from w, so that only NewCommand's handling of their errors
// differs.
func newGetPolicyCommands(w *databricks.WorkspaceClient) (legacy, modular func() *cobra.Command) {
	runE := func(cmd *cobra.Command, args []string) error {
		_, err := getPolicyModular(cmd.Context(), w)
		return err
	}
	legacy = func() *cobra.Command { return &cobra.Command{Use: "legacy", RunE: runE} }
	modular = func() *cobra.Command { return &cobra.Command{Use: "modular", RunE: runE} }
	return legacy, modular
}

func TestNewCommandReportsOnlyModularDecodeErrors(t *testing.T) {
	testCases := []struct {
		name       string
		value      string
		wantReport bool
	}{
		{
			name:  "legacy",
			value: "legacy",
		},
		{
			name:       "modular",
			value:      "modular",
			wantReport: true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := newTestServer(t)
			w, _ := clients(t, server, &databricks.Config{})
			legacy, modular := newGetPolicyCommands(w)
			cmd := newCommand(env.Set(t.Context(), EnvVar, tc.value), "cluster-policies", nil, legacy, modular)
			require.Equal(t, tc.value, cmd.Use)

			// The slot on the legacy command's context would give its error the report if
			// NewCommand wrapped its RunE too.
			var err error
			server.record(func() {
				require.NoError(t, runPreRun(withDecodeErrorSlot(t.Context()), cmd))
				err = cmd.RunE(cmd, nil)
			}, respond(http.StatusOK, nil, `[1]`))

			require.Error(t, err)
			const sdkGoErr = "failed to unmarshal response body: json: cannot unmarshal array into Go value of type clusterpolicies.policyWire"
			if tc.wantReport {
				assert.True(t, strings.HasPrefix(err.Error(), sdkGoErr+". This is likely a bug"), err.Error())
				assert.Contains(t, err.Error(), "\nGET /api/2.0/policies/clusters/get?policy_id=a-policy\n")
			} else {
				assert.EqualError(t, err, sdkGoErr)
			}
		})
	}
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
