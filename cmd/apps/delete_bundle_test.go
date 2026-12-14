package apps

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBundleDeleteOverrideWithWrapper(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	overrideFunc := BundleDeleteOverrideWithWrapper(mockWrapper)
	assert.NotNil(t, overrideFunc)

	cmd := &cobra.Command{}
	deleteReq := &apps.DeleteAppRequest{}

	overrideFunc(cmd, deleteReq)

	assert.Equal(t, "delete [NAME]", cmd.Use)
	assert.NotNil(t, cmd.Flags().Lookup("auto-approve"))
	assert.NotNil(t, cmd.Flags().Lookup("force-lock"))
}

func TestBundleDeleteOverrideFlags(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	cmd := &cobra.Command{}
	deleteReq := &apps.DeleteAppRequest{}

	overrideFunc := BundleDeleteOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deleteReq)

	t.Run("auto-approve flag defaults to false", func(t *testing.T) {
		flag := cmd.Flags().Lookup("auto-approve")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})

	t.Run("force-lock flag defaults to false", func(t *testing.T) {
		flag := cmd.Flags().Lookup("force-lock")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})
}

func TestBundleDeleteOverrideHelpText(t *testing.T) {
	mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
		return err
	}

	cmd := &cobra.Command{}
	deleteReq := &apps.DeleteAppRequest{}

	overrideFunc := BundleDeleteOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deleteReq)

	assert.NotEmpty(t, cmd.Long)
	assert.Contains(t, cmd.Long, "Delete an app")
	assert.Contains(t, cmd.Long, "project directory")
	assert.Contains(t, cmd.Long, "bundle configuration file")
}

func TestBundleDeleteOverrideErrorWrapping(t *testing.T) {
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
	deleteReq := &apps.DeleteAppRequest{Name: "test-app"}

	overrideFunc := BundleDeleteOverrideWithWrapper(mockWrapper)
	overrideFunc(cmd, deleteReq)

	err := cmd.RunE(cmd, []string{"test-app"})
	assert.Error(t, err)
	assert.True(t, wrapperCalled)
}

func TestBundleProjectExplicitRootDirectoryBoundary(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "Project")
	child := filepath.Join(project, "child")
	sibling := filepath.Join(base, "Project-other")
	for _, dir := range []string{child, sibling} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}
	path := filepath.Join(project, "databricks.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	for _, selected := range []string{project, path} {
		t.Run(filepath.Base(selected), func(t *testing.T) {
			t.Setenv(env.RootVariable, selected)
			for _, verb := range []string{"delete", "deploy"} {
				t.Run(verb, func(t *testing.T) {
					cmd := &cobra.Command{}
					cmd.SetContext(t.Context())
					want := "apps delete without NAME requires a bundle configuration"
					if verb == "delete" {
						BundleDeleteOverrideWithWrapper(nil)(cmd, &apps.DeleteAppRequest{})
					} else {
						BundleDeployOverrideWithWrapper(nil)(cmd, &apps.CreateAppDeploymentRequest{})
						want = "apps deploy without APP_NAME requires a bundle configuration"
					}
					for _, cwd := range []string{project, child, sibling, base} {
						t.Run(filepath.Base(cwd), func(t *testing.T) {
							t.Chdir(cwd)
							err := cmd.Args(cmd, nil)
							if cwd == project {
								assert.NoError(t, err)
							} else {
								assert.ErrorContains(t, err, want)
							}
							assert.NoError(t, cmd.Args(cmd, []string{"my-app"}))
						})
					}
				})
			}
		})
	}
}

func TestBundleDeleteExplicitRootDirectoryAliases(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "Project")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{project, outside} {
		require.NoError(t, os.Mkdir(dir, 0o700))
	}
	require.NoError(t, os.WriteFile(filepath.Join(project, "databricks.yml"), nil, 0o600))
	t.Setenv(env.RootVariable, project)
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	BundleDeleteOverrideWithWrapper(nil)(cmd, &apps.DeleteAppRequest{})
	t.Run("case alias", func(t *testing.T) {
		alias := filepath.Join(base, "project")
		if _, err := os.Stat(alias); err != nil {
			t.Skip("filesystem is case sensitive")
		}
		t.Chdir(alias)
		assert.NoError(t, cmd.Args(cmd, nil))
	})
	t.Run("symlink", func(t *testing.T) {
		alias := filepath.Join(base, "alias")
		if err := os.Symlink(project, alias); err != nil {
			t.Skipf("cannot create directory symlink: %v", err)
		}
		t.Chdir(alias)
		assert.NoError(t, cmd.Args(cmd, nil))
		link := filepath.Join(project, "outside-link")
		require.NoError(t, os.Symlink(outside, link))
		t.Chdir(link)
		assert.ErrorContains(t, cmd.Args(cmd, nil), "apps delete without NAME requires a bundle configuration")
	})
}

func TestBundleProjectExplicitOverrideFromAnotherBundle(t *testing.T) {
	selected := filepath.Join(t.TempDir(), "custom.json")
	require.NoError(t, os.WriteFile(selected, []byte(`{"bundle":{"name":"selected"}}`), 0o600))
	t.Setenv(env.RootVariable, selected)
	for _, tc := range []struct {
		name     string
		filename string
		content  string
		accepted bool
	}{
		{
			name:     "yaml project",
			filename: "databricks.yml",
			content:  "bundle:\n  name: project\n",
			accepted: true,
		},
		{
			name:     "json project",
			filename: "databricks.json",
			content:  `{"bundle":{"name":"project"}}`,
			accepted: true,
		},
		{
			name:     "job json",
			filename: "databricks.json",
			content:  `{"name":"job","tasks":[]}`,
		},
		{
			name:     "json array",
			filename: "databricks.json",
			content:  `[]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, tc.filename), []byte(tc.content), 0o600))
			t.Chdir(dir)
			for _, verb := range []string{"delete", "deploy"} {
				cmd := &cobra.Command{}
				cmd.SetContext(t.Context())
				if verb == "delete" {
					BundleDeleteOverrideWithWrapper(nil)(cmd, &apps.DeleteAppRequest{})
				} else {
					BundleDeployOverrideWithWrapper(nil)(cmd, &apps.CreateAppDeploymentRequest{})
				}
				err := cmd.Args(cmd, nil)
				if tc.accepted {
					assert.NoError(t, err)
				} else {
					assert.ErrorContains(t, err, "requires a bundle configuration")
				}
			}
		})
	}
}
