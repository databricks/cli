package apps

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBundleDeployOverrideWithWrapper(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	overrideFunc := BundleDeployOverrideWithWrapper(mockWrapper)
	assert.NotNil(t, overrideFunc)

	cmd := &cobra.Command{}
	deployReq := &apps.CreateAppDeploymentRequest{}

	overrideFunc(cmd, deployReq)

	assert.Equal(t, "deploy [APP_NAME]", cmd.Use)
}

func TestBundleDeployOverrideFlags(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	cmd := &cobra.Command{}
	deployReq := &apps.CreateAppDeploymentRequest{}

	overrideFunc := BundleDeployOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deployReq)

	tests := []struct {
		name       string
		defaultVal string
	}{
		{"force", "false"},
		{"force-lock", "false"},
		{"fail-on-active-runs", "false"},
		{"compute-id", ""},
		{"cluster-id", ""},
		{"auto-approve", "false"},
		{"verbose", "false"},
		{"plan", ""},
		{"skip-validation", "false"},
		{"skip-tests", "true"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			flag := cmd.Flags().Lookup(tc.name)
			require.NotNil(t, flag, "flag %q should be registered", tc.name)
			assert.Equal(t, tc.defaultVal, flag.DefValue)
		})
	}
}

func TestBundleDeployOverrideDeprecatedAndHiddenFlags(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	cmd := &cobra.Command{}
	deployReq := &apps.CreateAppDeploymentRequest{}

	overrideFunc := BundleDeployOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deployReq)

	computeID := cmd.Flags().Lookup("compute-id")
	require.NotNil(t, computeID)
	assert.NotEmpty(t, computeID.Deprecated, "compute-id should be deprecated")

	verbose := cmd.Flags().Lookup("verbose")
	require.NotNil(t, verbose)
	assert.True(t, verbose.Hidden, "verbose should be hidden")
}

func TestBundleDeployOverrideClusterIDShorthand(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	cmd := &cobra.Command{}
	deployReq := &apps.CreateAppDeploymentRequest{}

	overrideFunc := BundleDeployOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deployReq)

	flag := cmd.Flags().Lookup("cluster-id")
	require.NotNil(t, flag)
	assert.Equal(t, "c", flag.Shorthand)
}

func TestBundleDeployOverrideHelpText(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	cmd := &cobra.Command{}
	deployReq := &apps.CreateAppDeploymentRequest{}

	overrideFunc := BundleDeployOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deployReq)

	assert.NotEmpty(t, cmd.Long)
	assert.Contains(t, cmd.Long, "app deployment")
	assert.Contains(t, cmd.Long, "project directory")
	assert.Contains(t, cmd.Long, "databricks.yml")
	assert.Contains(t, cmd.Long, "--auto-approve")
	assert.Contains(t, cmd.Long, "--force-lock")
}

func TestApplyDeployFlags(t *testing.T) {
	noopWrapper := func(cmd *cobra.Command, appName string, err error) error { return err }

	tests := []struct {
		name string
		args []string
		opts bundleDeployOptions
		// configure seeds the bundle config as if it had been loaded from
		// databricks.yml, so a test can assert a flag does not clobber it.
		configure func(*bundle.Bundle)
		assertion func(*testing.T, *bundle.Bundle)
	}{
		{
			name: "force and autoApprove always apply",
			opts: bundleDeployOptions{force: true, autoApprove: true},
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.True(t, b.Config.Bundle.Force)
				assert.True(t, b.AutoApprove)
			},
		},
		{
			name: "forceLock ignored when force-lock flag unchanged",
			opts: bundleDeployOptions{forceLock: true},
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.Nil(t, b.Config.Bundle.Deployment.Lock.Force)
			},
		},
		{
			name:      "lock.force from databricks.yml survives an unset force-lock flag",
			opts:      bundleDeployOptions{},
			configure: func(b *bundle.Bundle) { b.Config.Bundle.Deployment.Lock.Force = new(true) },
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.True(t, config.IsExplicitlyEnabled(b.Config.Bundle.Deployment.Lock.Force))
			},
		},
		{
			name: "forceLock applies when --force-lock is set",
			args: []string{"--force-lock"},
			opts: bundleDeployOptions{forceLock: true},
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.True(t, config.IsExplicitlyEnabled(b.Config.Bundle.Deployment.Lock.Force))
			},
		},
		{
			name: "clusterId ignored when cluster-id flag unchanged",
			opts: bundleDeployOptions{clusterId: "should-not-leak"},
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.Empty(t, b.Config.Bundle.ClusterId)
			},
		},
		{
			name: "clusterId applies when --cluster-id is set",
			args: []string{"--cluster-id=my-cluster"},
			opts: bundleDeployOptions{clusterId: "my-cluster"},
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.Equal(t, "my-cluster", b.Config.Bundle.ClusterId)
			},
		},
		{
			name: "clusterId applies when --compute-id is set",
			args: []string{"--compute-id=my-compute"},
			opts: bundleDeployOptions{clusterId: "my-compute"},
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.Equal(t, "my-compute", b.Config.Bundle.ClusterId)
			},
		},
		{
			name:      "failOnActiveRuns ignored when flag unchanged",
			opts:      bundleDeployOptions{failOnActiveRuns: true},
			assertion: func(t *testing.T, b *bundle.Bundle) { assert.Nil(t, b.Config.Bundle.Deployment.FailOnActiveRuns) },
		},
		{
			name: "failOnActiveRuns applies when --fail-on-active-runs is set",
			args: []string{"--fail-on-active-runs"},
			opts: bundleDeployOptions{failOnActiveRuns: true},
			assertion: func(t *testing.T, b *bundle.Bundle) {
				assert.True(t, config.IsExplicitlyEnabled(b.Config.Bundle.Deployment.FailOnActiveRuns))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: "deploy"}
			BundleDeployOverrideWithWrapper(noopWrapper)(cmd, &apps.CreateAppDeploymentRequest{})
			require.NoError(t, cmd.ParseFlags(tc.args))

			b := &bundle.Bundle{}
			if tc.configure != nil {
				tc.configure(b)
			}
			applyDeployFlags(cmd, b, tc.opts)

			tc.assertion(t, b)
		})
	}
}

func TestBundleDeployOverrideErrorWrapping(t *testing.T) {
	wrapperCalled := false
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		wrapperCalled = true
		assert.Equal(t, "test-app", appName)
		return err
	}

	cmd := &cobra.Command{
		RunE: func(cmd *cobra.Command, args []string) error {
			return errors.New("api error")
		},
	}
	deployReq := &apps.CreateAppDeploymentRequest{AppName: "test-app"}

	overrideFunc := BundleDeployOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deployReq)

	err := cmd.RunE(cmd, []string{"test-app"})
	assert.Error(t, err)
	assert.True(t, wrapperCalled)
}

func TestBundleDeployOverrideNoNameAndBundleFailsToLoad(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "my bundle.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"bundle": {"name": "app"}}`), 0o644))
	t.Setenv("DATABRICKS_BUNDLE_ROOT", path)

	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	cmd := &cobra.Command{
		RunE: func(cmd *cobra.Command, args []string) error {
			return errors.New("API deploy of " + args[0])
		},
	}
	cmd.SetContext(ctx)
	BundleDeployOverrideWithWrapper(func(_ *cobra.Command, _ string, err error) error { return err })(cmd, &apps.CreateAppDeploymentRequest{})

	require.NoError(t, cmd.Args(cmd, nil))
	err := cmd.RunE(cmd, nil)
	assert.ErrorIs(t, err, root.ErrAlreadyPrinted)
	diags := logdiag.FlushCollected(ctx)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "Invalid bundle root")
}

func TestDeployStepDeployedApp(t *testing.T) {
	const key = "resources.apps.my_app"
	tests := []struct {
		name      string
		action    deployplan.ActionType
		applied   bool
		notWaited bool
		stateOnly bool
		noPlan    bool
		noEntry   bool
		want      bool
	}{
		{
			name:    "create",
			action:  deployplan.Create,
			applied: true,
			want:    true,
		},
		{
			name:    "update",
			action:  deployplan.Update,
			applied: true,
			want:    true,
		},
		{
			name:    "recreate",
			action:  deployplan.Recreate,
			applied: true,
			want:    true,
		},
		{
			name:      "create not waited",
			action:    deployplan.Create,
			applied:   true,
			notWaited: true,
		},
		{
			name:      "recreate not waited",
			action:    deployplan.Recreate,
			applied:   true,
			notWaited: true,
		},
		{
			name:   "create failed",
			action: deployplan.Create,
		},
		{
			name:   "skip",
			action: deployplan.Skip,
		},
		{
			// A saved plan can delete an app that the current config still defines.
			name:    "delete",
			action:  deployplan.Delete,
			applied: true,
		},
		{
			// An edge-only update, or an update lowered to a skip at apply: no request was sent.
			name:      "state-only update",
			action:    deployplan.Update,
			applied:   true,
			stateOnly: true,
		},
		{
			name:    "no plan",
			applied: true,
			noPlan:  true,
		},
		{
			name:    "no plan entry",
			applied: true,
			noEntry: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{}
			if !tc.noPlan {
				b.DeploymentBundle.Plan = &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{}}
				if !tc.noEntry {
					b.DeploymentBundle.Plan.Plan[key] = &deployplan.PlanEntry{Action: tc.action, StateOnly: tc.stateOnly}
				}
			}
			if tc.applied {
				b.DeploymentBundle.DeployDurations.Store(key, time.Second)
			}
			if tc.notWaited {
				b.DeploymentBundle.CreatedNotWaited.Store(key, struct{}{})
			}
			assert.Equal(t, tc.want, deployStepDeployedApp(b, "my_app"))
		})
	}
}
