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

func TestIsIdempotencyError(t *testing.T) {
	t.Run("returns true when error contains keyword", func(t *testing.T) {
		err := errors.New("app is already in ACTIVE state")
		assert.True(t, isIdempotencyError(err, "ACTIVE state"))
	})

	t.Run("returns true when error contains any keyword", func(t *testing.T) {
		err := errors.New("already running")
		assert.True(t, isIdempotencyError(err, "ACTIVE state", "already"))
	})

	t.Run("returns false when error does not contain keywords", func(t *testing.T) {
		err := errors.New("something went wrong")
		assert.False(t, isIdempotencyError(err, "ACTIVE state", "already"))
	})

	t.Run("returns false for nil error", func(t *testing.T) {
		assert.False(t, isIdempotencyError(nil, "ACTIVE state"))
	})

	t.Run("matches partial strings", func(t *testing.T) {
		err := errors.New("error: ACTIVE state detected")
		assert.True(t, isIdempotencyError(err, "ACTIVE state"))
	})
}

func TestFormatAppStatusMessage(t *testing.T) {
	t.Run("handles nil appInfo", func(t *testing.T) {
		msg := formatAppStatusMessage(nil, "test-app", "started")
		assert.Equal(t, "✔ App 'test-app' status: unknown", msg)
	})

	t.Run("handles unavailable app state", func(t *testing.T) {
		appInfo := &apps.App{
			AppStatus: &apps.ApplicationStatus{
				State: apps.ApplicationStateUnavailable,
			},
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateActive,
			},
		}
		msg := formatAppStatusMessage(appInfo, "test-app", "started")
		assert.Contains(t, msg, "unavailable")
		assert.Contains(t, msg, "ACTIVE")
	})

	t.Run("formats active state with 'is deployed' verb", func(t *testing.T) {
		appInfo := &apps.App{
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateActive,
			},
		}
		msg := formatAppStatusMessage(appInfo, "test-app", "is deployed")
		assert.Contains(t, msg, "already running")
		assert.Contains(t, msg, "ACTIVE")
	})

	t.Run("formats active state with 'started' verb", func(t *testing.T) {
		appInfo := &apps.App{
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateActive,
			},
		}
		msg := formatAppStatusMessage(appInfo, "test-app", "started")
		assert.Contains(t, msg, "started successfully")
		assert.Contains(t, msg, "ACTIVE")
	})

	t.Run("formats starting state", func(t *testing.T) {
		appInfo := &apps.App{
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateStarting,
			},
		}
		msg := formatAppStatusMessage(appInfo, "test-app", "started")
		assert.Contains(t, msg, "already starting")
		assert.Contains(t, msg, "STARTING")
	})

	t.Run("formats other compute states", func(t *testing.T) {
		appInfo := &apps.App{
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateStopped,
			},
		}
		msg := formatAppStatusMessage(appInfo, "test-app", "stopped")
		assert.Contains(t, msg, "status: STOPPED")
	})

	t.Run("handles nil compute status", func(t *testing.T) {
		appInfo := &apps.App{}
		msg := formatAppStatusMessage(appInfo, "test-app", "started")
		assert.Equal(t, "✔ App 'test-app' status: unknown", msg)
	})
}

func TestInferAppNameHint(t *testing.T) {
	t.Run("returns empty when no app config exists", func(t *testing.T) {
		t.Chdir(t.TempDir())

		assert.Empty(t, inferAppNameHint())
	})

	t.Run("returns dir name when app.yml exists", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		err := os.WriteFile(filepath.Join(dir, "app.yml"), []byte("command: [\"python\"]"), 0o644)
		assert.NoError(t, err)

		assert.Equal(t, filepath.Base(dir), inferAppNameHint())
	})

	t.Run("returns dir name when app.yaml exists", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte("command: [\"python\"]"), 0o644)
		assert.NoError(t, err)

		assert.Equal(t, filepath.Base(dir), inferAppNameHint())
	})

	t.Run("returns empty when cwd has been deleted", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		os.Remove(dir)

		assert.Empty(t, inferAppNameHint())
	})
}

func TestMissingAppNameError(t *testing.T) {
	t.Run("includes APP_NAME and usage info", func(t *testing.T) {
		t.Chdir(t.TempDir())

		err := missingAppNameError(nil)
		assert.Contains(t, err.Error(), "APP_NAME")
		assert.Contains(t, err.Error(), "bundle configuration file")
		assert.NotContains(t, err.Error(), "Did you mean")
	})

	t.Run("includes hint when app.yml exists", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		writeErr := os.WriteFile(filepath.Join(dir, "app.yml"), []byte("command: [\"python\"]"), 0o644)
		assert.NoError(t, writeErr)

		err := missingAppNameError(nil)
		assert.Contains(t, err.Error(), "Did you mean")
		assert.Contains(t, err.Error(), filepath.Base(dir))
	})

	t.Run("gracefully handles deleted cwd", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		os.Remove(dir)

		err := missingAppNameError(nil)
		assert.Contains(t, err.Error(), "APP_NAME")
		assert.NotContains(t, err.Error(), "Did you mean")
	})

	t.Run("renders usage and hint from cmd path per verb", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		writeErr := os.WriteFile(filepath.Join(dir, "app.yml"), []byte("command: [\"python\"]"), 0o644)
		assert.NoError(t, writeErr)

		for _, tc := range []struct {
			verb string
			use  string
			arg  string
		}{
			{"deploy", "deploy [APP_NAME]", "APP_NAME"},
			{"start", "start [NAME]", "NAME"},
			{"stop", "stop [NAME]", "NAME"},
			{"delete", "delete [NAME]", "NAME"},
		} {
			t.Run(tc.verb, func(t *testing.T) {
				root := &cobra.Command{Use: "databricks"}
				apps := &cobra.Command{Use: "apps"}
				sub := &cobra.Command{Use: tc.use}
				root.AddCommand(apps)
				apps.AddCommand(sub)

				err := missingAppNameError(sub)
				assert.Contains(t, err.Error(), "missing required argument: "+tc.arg)
				assert.Contains(t, err.Error(), "Usage: databricks apps "+tc.verb+" "+tc.arg)
				assert.Contains(t, err.Error(), "databricks apps "+tc.verb+" "+filepath.Base(dir))
			})
		}
	})

	t.Run("ignores non-regular app.yml entries", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		assert.NoError(t, os.Mkdir(filepath.Join(dir, "app.yml"), 0o755))

		err := missingAppNameError(nil)
		assert.NotContains(t, err.Error(), "Did you mean")
	})
}

func TestMakeArgsOptionalWithBundle(t *testing.T) {
	t.Run("updates command usage", func(t *testing.T) {
		cmd := &cobra.Command{}
		makeArgsOptionalWithBundle(cmd, "test [NAME]")
		assert.Equal(t, "test [NAME]", cmd.Use)
	})

	t.Run("sets Args validator", func(t *testing.T) {
		cmd := &cobra.Command{}
		makeArgsOptionalWithBundle(cmd, "test [NAME]")
		assert.NotNil(t, cmd.Args)
	})

	t.Run("returns missing app name error when no bundle config exists", func(t *testing.T) {
		t.Chdir(t.TempDir())

		cmd := &cobra.Command{}
		makeArgsOptionalWithBundle(cmd, "test [NAME]")

		err := cmd.Args(cmd, nil)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "missing required argument: NAME")
	})

	t.Run("accepts the same directory with different case", func(t *testing.T) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "Project")
		require.NoError(t, os.Mkdir(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Databricks.yml"), nil, 0o600))
		alias := filepath.Join(parent, "project")
		if _, err := os.Stat(filepath.Join(alias, "databricks.yml")); err != nil {
			t.Skip("filesystem is case sensitive")
		}
		t.Chdir(alias)
		t.Setenv(env.RootVariable, "")
		require.NoError(t, os.Unsetenv(env.RootVariable))
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		makeArgsOptionalWithBundle(cmd, "test [NAME]")
		assert.NoError(t, cmd.Args(cmd, nil))
	})

	t.Run("rejects a parent root even when the config has a hard link", func(t *testing.T) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "child")
		require.NoError(t, os.Mkdir(dir, 0o700))
		path := filepath.Join(parent, "databricks.yml")
		require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"parent"}}`), 0o600))
		if err := os.Link(path, filepath.Join(dir, "databricks.json")); err != nil {
			t.Skipf("cannot create hardlink: %v", err)
		}
		t.Chdir(dir)
		t.Setenv(env.RootVariable, "")
		require.NoError(t, os.Unsetenv(env.RootVariable))
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		makeArgsOptionalWithBundle(cmd, "test [NAME]")
		assert.ErrorContains(t, cmd.Args(cmd, nil), "missing required argument: NAME")
	})
}

func TestGetAppNameFromArgs(t *testing.T) {
	t.Run("returns arg when provided", func(t *testing.T) {
		cmd := &cobra.Command{}
		name, fromBundle, err := getAppNameFromArgs(cmd, []string{"my-app"})
		assert.NoError(t, err)
		assert.Equal(t, "my-app", name)
		assert.False(t, fromBundle)
	})
}

func TestUpdateCommandHelp(t *testing.T) {
	t.Run("sets Long help text", func(t *testing.T) {
		cmd := &cobra.Command{}
		updateCommandHelp(cmd, "Start", "start")
		assert.NotEmpty(t, cmd.Long)
	})

	t.Run("includes verb in help text", func(t *testing.T) {
		cmd := &cobra.Command{}
		updateCommandHelp(cmd, "Start", "start")
		assert.Contains(t, cmd.Long, "Start an app")
	})

	t.Run("includes command name in examples", func(t *testing.T) {
		cmd := &cobra.Command{}
		updateCommandHelp(cmd, "Stop", "stop")
		assert.Contains(t, cmd.Long, "databricks apps stop")
	})

	t.Run("includes all example scenarios", func(t *testing.T) {
		cmd := &cobra.Command{}
		updateCommandHelp(cmd, "Start", "start")
		assert.Contains(t, cmd.Long, "from a project directory")
		assert.Contains(t, cmd.Long, "--target prod")
		assert.Contains(t, cmd.Long, "my-app")
	})
}

func TestHandleAlreadyInStateError(t *testing.T) {
	t.Run("returns false when not an idempotency error", func(t *testing.T) {
		err := errors.New("some other error")
		cmd := &cobra.Command{}
		mockWrapper := func(cmd *cobra.Command, appName string, err error) error {
			return err
		}

		handled, _ := handleAlreadyInStateError(t.Context(), cmd, err, "test-app", []string{"ACTIVE"}, "is deployed", mockWrapper)
		assert.False(t, handled)
	})
}
