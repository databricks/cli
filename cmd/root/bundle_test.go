package root

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupDatabricksCfg(t *testing.T) {
	tempHomeDir := t.TempDir()
	homeEnvVar := "HOME"
	if runtime.GOOS == "windows" {
		homeEnvVar = "USERPROFILE"
	}

	cfg := []byte("[PROFILE-1]\nhost = https://a.test\ntoken = a\n[PROFILE-2]\nhost = https://a.test\ntoken = b\n")
	err := os.WriteFile(filepath.Join(tempHomeDir, ".databrickscfg"), cfg, 0o644)
	assert.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", "")
	t.Setenv(homeEnvVar, tempHomeDir)
}

func emptyCommand(t *testing.T) *cobra.Command {
	ctx := t.Context()
	ctx = cmdio.MockDiscard(ctx)
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	initProfileFlag(cmd)
	return cmd
}

func setupWithHost(t *testing.T, cmd *cobra.Command, host string) []diag.Diagnostic {
	setupDatabricksCfg(t)

	rootPath := t.TempDir()
	t.Chdir(rootPath)

	contents := fmt.Sprintf(`
workspace:
  host: %q
`, host)
	err := os.WriteFile(filepath.Join(rootPath, "databricks.yml"), []byte(contents), 0o644)
	require.NoError(t, err)

	ctx := logdiag.InitContext(cmd.Context())
	logdiag.SetCollect(ctx, true)
	cmd.SetContext(ctx)
	_ = MustConfigureBundle(cmd)
	return logdiag.FlushCollected(ctx)
}

// setupBundleNameOnly writes a databricks.yml that declares only the bundle
// name (no workspace host, no profile). Used to exercise the
// [__settings__].default_profile fallback in configureProfile.
func setupBundleNameOnly(t *testing.T, cmd *cobra.Command) []diag.Diagnostic {
	rootPath := t.TempDir()
	t.Chdir(rootPath)

	contents := `bundle:
  name: test-default-profile
`
	err := os.WriteFile(filepath.Join(rootPath, "databricks.yml"), []byte(contents), 0o644)
	require.NoError(t, err)

	ctx := logdiag.InitContext(cmd.Context())
	logdiag.SetCollect(ctx, true)
	cmd.SetContext(ctx)
	_ = MustConfigureBundle(cmd)
	return logdiag.FlushCollected(ctx)
}

func setupWithProfile(t *testing.T, cmd *cobra.Command, profile string) []diag.Diagnostic {
	setupDatabricksCfg(t)

	rootPath := t.TempDir()
	t.Chdir(rootPath)

	contents := fmt.Sprintf(`
workspace:
  profile: %q
`, profile)
	err := os.WriteFile(filepath.Join(rootPath, "databricks.yml"), []byte(contents), 0o644)
	require.NoError(t, err)

	ctx := logdiag.InitContext(cmd.Context())
	logdiag.SetCollect(ctx, true)
	cmd.SetContext(ctx)
	_ = MustConfigureBundle(cmd)
	return logdiag.FlushCollected(ctx)
}

func TestBundleConfigureDefault(t *testing.T) {
	testutil.CleanupEnvironment(t)
	// Restrict PATH to system directories to prevent the SDK from invoking
	// external tools (e.g. az) during auth resolution.
	// Bundle loading requires a shell so PATH cannot be fully cleared.
	if runtime.GOOS == "windows" {
		t.Setenv("PATH", `C:\Windows\System32`)
	} else {
		t.Setenv("PATH", "/usr/bin:/bin")
	}

	cmd := emptyCommand(t)
	diags := setupWithHost(t, cmd, "https://x.test")
	require.Empty(t, diags)

	assert.Equal(t, "https://x.test", cmdctx.ConfigUsed(cmd.Context()).Host)
}

func TestBundleConfigureWithMultipleMatches(t *testing.T) {
	testutil.CleanupEnvironment(t)

	cmd := emptyCommand(t)
	diags := setupWithHost(t, cmd, "https://a.test")
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "multiple profiles matched: PROFILE-1, PROFILE-2")
	assert.Contains(t, diags[0].Summary, "Matching workspace profiles: PROFILE-1, PROFILE-2")
	assert.Contains(t, diags[0].Summary, "DATABRICKS_CONFIG_PROFILE=PROFILE-1")
}

func TestBundleConfigureWithNonExistentProfileFlag(t *testing.T) {
	testutil.CleanupEnvironment(t)

	cmd := emptyCommand(t)
	err := cmd.Flag("profile").Value.Set("NOEXIST")
	require.NoError(t, err)

	diags := setupWithHost(t, cmd, "https://x.test")
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "has no NOEXIST profile configured")
}

func TestBundleConfigureWithMismatchedProfile(t *testing.T) {
	testutil.CleanupEnvironment(t)

	cmd := emptyCommand(t)
	err := cmd.Flag("profile").Value.Set("PROFILE-1")
	require.NoError(t, err)

	diags := setupWithHost(t, cmd, "https://x.test")
	require.Len(t, diags, 1)
	assert.Error(t, diags[0].Cause)
	assert.Equal(t, []diag.Diagnostic{{Summary: "cannot resolve bundle auth configuration: the host in the profile (https://a.test) doesn’t match the host configured in the bundle (https://x.test)", Cause: diags[0].Cause}}, diags)
}

func TestBundleConfigureWithCorrectProfile(t *testing.T) {
	testutil.CleanupEnvironment(t)

	cmd := emptyCommand(t)
	err := cmd.Flag("profile").Value.Set("PROFILE-1")
	require.NoError(t, err)
	diags := setupWithHost(t, cmd, "https://a.test")

	require.Empty(t, diags)
	assert.Equal(t, "https://a.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "PROFILE-1", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureWithMismatchedProfileEnvVariable(t *testing.T) {
	testutil.CleanupEnvironment(t)

	t.Setenv("DATABRICKS_CONFIG_PROFILE", "PROFILE-1")
	cmd := emptyCommand(t)

	diags := setupWithHost(t, cmd, "https://x.test")
	require.Len(t, diags, 1)
	assert.Error(t, diags[0].Cause)
	assert.Equal(t, []diag.Diagnostic{{Summary: "cannot resolve bundle auth configuration: the host in the profile (https://a.test) doesn’t match the host configured in the bundle (https://x.test)", Cause: diags[0].Cause}}, diags)
}

func TestBundleConfigureWithProfileFlagAndEnvVariable(t *testing.T) {
	testutil.CleanupEnvironment(t)

	t.Setenv("DATABRICKS_CONFIG_PROFILE", "NOEXIST")
	cmd := emptyCommand(t)
	err := cmd.Flag("profile").Value.Set("PROFILE-1")
	require.NoError(t, err)

	diags := setupWithHost(t, cmd, "https://a.test")
	require.Empty(t, diags)
	assert.Equal(t, "https://a.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "PROFILE-1", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureProfileDefault(t *testing.T) {
	testutil.CleanupEnvironment(t)

	// The profile in the databricks.yml file is used
	cmd := emptyCommand(t)

	diags := setupWithProfile(t, cmd, "PROFILE-1")
	require.Empty(t, diags)
	assert.Equal(t, "https://a.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "a", cmdctx.ConfigUsed(cmd.Context()).Token)
	assert.Equal(t, "PROFILE-1", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureProfileFlag(t *testing.T) {
	testutil.CleanupEnvironment(t)

	// The --profile flag takes precedence over the profile in the databricks.yml file
	cmd := emptyCommand(t)
	err := cmd.Flag("profile").Value.Set("PROFILE-2")
	require.NoError(t, err)

	diags := setupWithProfile(t, cmd, "PROFILE-1")
	require.Empty(t, diags)
	assert.Equal(t, "https://a.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "b", cmdctx.ConfigUsed(cmd.Context()).Token)
	assert.Equal(t, "PROFILE-2", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureProfileEnvVariable(t *testing.T) {
	testutil.CleanupEnvironment(t)

	// The DATABRICKS_CONFIG_PROFILE environment variable takes precedence over the profile in the databricks.yml file
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "PROFILE-2")
	cmd := emptyCommand(t)

	diags := setupWithProfile(t, cmd, "PROFILE-1")
	require.Empty(t, diags)
	assert.Equal(t, "https://a.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "b", cmdctx.ConfigUsed(cmd.Context()).Token)
	assert.Equal(t, "PROFILE-2", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

// setupDatabricksCfgWithDefault writes a databrickscfg with two profiles
// and an explicit [__settings__].default_profile.
func setupDatabricksCfgWithDefault(t *testing.T, defaultProfile string) {
	tempHomeDir := t.TempDir()
	homeEnvVar := "HOME"
	if runtime.GOOS == "windows" {
		homeEnvVar = "USERPROFILE"
	}

	cfg := fmt.Sprintf(`[PROFILE-1]
host = https://a.test
token = a

[PROFILE-2]
host = https://b.test
token = b

[__settings__]
default_profile = %s
`, defaultProfile)
	err := os.WriteFile(filepath.Join(tempHomeDir, ".databrickscfg"), []byte(cfg), 0o644)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", "")
	t.Setenv(homeEnvVar, tempHomeDir)
}

func TestBundleConfigureWithDefaultProfile(t *testing.T) {
	testutil.CleanupEnvironment(t)
	setupDatabricksCfgWithDefault(t, "PROFILE-1")

	cmd := emptyCommand(t)
	diags := setupBundleNameOnly(t, cmd)
	require.Empty(t, diags)
	assert.Equal(t, "https://a.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "PROFILE-1", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureWithDefaultProfile_ProfileFlagOverrides(t *testing.T) {
	testutil.CleanupEnvironment(t)
	setupDatabricksCfgWithDefault(t, "PROFILE-1")

	cmd := emptyCommand(t)
	require.NoError(t, cmd.Flag("profile").Value.Set("PROFILE-2"))
	diags := setupBundleNameOnly(t, cmd)
	require.Empty(t, diags)
	assert.Equal(t, "PROFILE-2", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureWithDefaultProfile_EnvVarOverrides(t *testing.T) {
	testutil.CleanupEnvironment(t)
	setupDatabricksCfgWithDefault(t, "PROFILE-1")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "PROFILE-2")

	cmd := emptyCommand(t)
	diags := setupBundleNameOnly(t, cmd)
	require.Empty(t, diags)
	assert.Equal(t, "PROFILE-2", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureWithDefaultProfile_BundleHostWins(t *testing.T) {
	testutil.CleanupEnvironment(t)
	// PROFILE-1 points at https://a.test, but the bundle pins https://b.test.
	// The host-empty guard in configureProfile must NOT apply default_profile,
	// otherwise the user would silently end up at the wrong host. Instead, the
	// SDK matches the bundle's host against PROFILE-2 (which has host=b.test).
	setupDatabricksCfgWithDefault(t, "PROFILE-1")

	rootPath := t.TempDir()
	t.Chdir(rootPath)

	contents := `workspace:
  host: "https://b.test"
`
	err := os.WriteFile(filepath.Join(rootPath, "databricks.yml"), []byte(contents), 0o644)
	require.NoError(t, err)

	cmd := emptyCommand(t)
	ctx := logdiag.InitContext(cmd.Context())
	logdiag.SetCollect(ctx, true)
	cmd.SetContext(ctx)
	_ = MustConfigureBundle(cmd)
	diags := logdiag.FlushCollected(ctx)
	require.Empty(t, diags)
	assert.Equal(t, "https://b.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "PROFILE-2", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureProfileFlagAndEnvVariable(t *testing.T) {
	testutil.CleanupEnvironment(t)

	// The --profile flag takes precedence over the DATABRICKS_CONFIG_PROFILE environment variable
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "NOEXIST")
	cmd := emptyCommand(t)
	err := cmd.Flag("profile").Value.Set("PROFILE-2")
	require.NoError(t, err)

	diags := setupWithProfile(t, cmd, "PROFILE-1")
	require.Empty(t, diags)
	assert.Equal(t, "https://a.test", cmdctx.ConfigUsed(cmd.Context()).Host)
	assert.Equal(t, "b", cmdctx.ConfigUsed(cmd.Context()).Token)
	assert.Equal(t, "PROFILE-2", cmdctx.ConfigUsed(cmd.Context()).Profile)
}

func TestBundleConfigureMultiMatchInteractivePromptFires(t *testing.T) {
	testutil.CleanupEnvironment(t)

	setupDatabricksCfg(t)

	rootPath := t.TempDir()
	t.Chdir(rootPath)

	contents := `
workspace:
  host: "https://a.test"
`
	err := os.WriteFile(filepath.Join(rootPath, "databricks.yml"), []byte(contents), 0o644)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	ctx, io := cmdio.SetupTest(ctx, cmdio.TestOptions{PromptSupported: true})
	defer io.Done()

	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	initProfileFlag(cmd)

	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx := logdiag.InitContext(cmd.Context())
		logdiag.SetCollect(ctx, true)
		cmd.SetContext(ctx)
		_ = MustConfigureBundle(cmd)
	}()

	// Verify the prompt fires by reading output from stderr.
	// cmdio.RunSelect with StartInSearchMode writes a search cursor first.
	line, _, readErr := io.Stderr.ReadLine()
	if assert.NoError(t, readErr, "expected prompt output on stderr") {
		assert.Contains(t, string(line), "Search:")
	}

	// Cancel to unblock the prompt.
	cancel()
	<-done
}

func TestTargetFlagFull(t *testing.T) {
	cmd := emptyCommand(t)
	initTargetFlag(cmd)

	ctx := t.Context()
	err := execute(ctx, cmd, []string{"version", "--target", "development"})
	assert.NoError(t, err)

	assert.Equal(t, "development", getTarget(cmd))
}

func TestTargetFlagShort(t *testing.T) {
	cmd := emptyCommand(t)
	initTargetFlag(cmd)

	ctx := t.Context()
	err := execute(ctx, cmd, []string{"version", "-t", "production"})
	assert.NoError(t, err)

	assert.Equal(t, "production", getTarget(cmd))
}

// TODO: remove when environment flag is fully deprecated
func TestTargetEnvironmentFlag(t *testing.T) {
	cmd := emptyCommand(t)
	initTargetFlag(cmd)
	initEnvironmentFlag(cmd)

	ctx := t.Context()
	err := execute(ctx, cmd, []string{"version", "--environment", "development"})
	assert.NoError(t, err)

	assert.Equal(t, "development", getTarget(cmd))
}

func TestTargetFlagInheritedBySubcommand(t *testing.T) {
	cmd := emptyCommand(t)
	initTargetFlag(cmd)
	sub := &cobra.Command{Use: "sub", Run: func(*cobra.Command, []string) {}}
	cmd.AddCommand(sub)

	err := execute(t.Context(), cmd, []string{"sub", "--target", "development"})
	assert.NoError(t, err)

	assert.Equal(t, "development", getTarget(sub))
}

func TestTargetFlagShadowedBySubcommand(t *testing.T) {
	cmd := emptyCommand(t)
	initTargetFlag(cmd)
	initEnvironmentFlag(cmd)
	sub := &cobra.Command{Use: "sub", Run: func(*cobra.Command, []string) {}}
	sub.Flags().String("target", "", "not a bundle target")
	cmd.AddCommand(sub)

	err := execute(t.Context(), cmd, []string{"sub", "--target", "my-instance"})
	assert.NoError(t, err)

	assert.Equal(t, "my-instance", sub.Flags().Lookup("target").Value.String())
	_, isSet := targetFlagValue(sub)
	assert.False(t, isSet)
	assert.Empty(t, getTarget(sub))
}

// A command's own --target (a Postgres instance, a pipeline's schema) must not
// select a bundle target: the bundle's default target decides the workspace.
func TestBundleConfigureShadowedTargetUsesDefaultTargetHost(t *testing.T) {
	testutil.CleanupEnvironment(t)
	if runtime.GOOS == "windows" {
		t.Setenv("PATH", `C:\Windows\System32`)
	} else {
		t.Setenv("PATH", "/usr/bin:/bin")
	}
	setupDatabricksCfg(t)

	rootPath := t.TempDir()
	t.Chdir(rootPath)
	contents := `
bundle:
  name: shadowed-target
targets:
  dev:
    default: true
    workspace:
      host: https://dev.test
  prod:
    workspace:
      host: https://prod.test
`
	require.NoError(t, os.WriteFile(filepath.Join(rootPath, "databricks.yml"), []byte(contents), 0o644))

	cmd := emptyCommand(t)
	initTargetFlag(cmd)
	sub := &cobra.Command{Use: "sub", Run: func(*cobra.Command, []string) {}}
	sub.Flags().String("target", "", "not a bundle target")
	cmd.AddCommand(sub)
	require.NoError(t, execute(t.Context(), cmd, []string{"sub", "--target", "prod"}))

	ctx := logdiag.InitContext(cmd.Context())
	logdiag.SetCollect(ctx, true)
	sub.SetContext(ctx)
	_ = MustConfigureBundle(sub)
	require.Empty(t, logdiag.FlushCollected(ctx))

	assert.Equal(t, "https://dev.test", cmdctx.ConfigUsed(sub.Context()).Host)
}
