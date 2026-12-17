package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateProfileHostConflict(t *testing.T) {
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{Name: "logfood", Host: "https://logfood.cloud.databricks.com"},
			{Name: "staging", Host: "https://staging.cloud.databricks.com"},
			{Name: "no-host", Host: ""},
		},
	}

	cases := []struct {
		name        string
		profileName string
		host        string
		wantErr     string
	}{
		{
			name:        "matching hosts are allowed",
			profileName: "logfood",
			host:        "https://logfood.cloud.databricks.com",
		},
		{
			name:        "matching hosts with trailing slash",
			profileName: "logfood",
			host:        "https://logfood.cloud.databricks.com/",
		},
		{
			// auth login saves --host to the profile, so accepting another
			// spelling would change the profile's host and its token cache key.
			name:        "default port on --host conflicts",
			profileName: "logfood",
			host:        "https://logfood.cloud.databricks.com:443",
			wantErr:     `--profile "logfood" has host "https://logfood.cloud.databricks.com", which conflicts with --host "https://logfood.cloud.databricks.com:443"`,
		},
		{
			name:        "conflicting hosts produce error",
			profileName: "logfood",
			host:        "https://other.cloud.databricks.com",
			wantErr:     `--profile "logfood" has host "https://logfood.cloud.databricks.com", which conflicts with --host "https://other.cloud.databricks.com". Use --profile only to select a profile`,
		},
		{
			name:        "profile not found skips check",
			profileName: "nonexistent",
			host:        "https://any.cloud.databricks.com",
		},
		{
			name:        "profile with no host skips check",
			profileName: "no-host",
			host:        "https://any.cloud.databricks.com",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			err := validateProfileHostConflict(ctx, tc.profileName, tc.host, profiler)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestProfileHostConflictViaCobra verifies that the conflict check runs
// through Cobra's lifecycle (PreRunE on login) and that the root command's
// PersistentPreRunE is NOT shadowed (it initializes logging, IO, user agent).
func TestProfileHostConflictViaCobra(t *testing.T) {
	// Point at a config file that has "profile-1" with host https://www.host1.test.
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")

	ctx := t.Context()
	cli := root.NewTree(ctx)
	cli.Add(Spec)

	err := cli.Execute(ctx, []string{
		"auth", "login",
		"--profile", "profile-1",
		"--host", "https://other.host.test",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `--profile "profile-1" has host "https://www.host1.test", which conflicts with --host "https://other.host.test"`)
	assert.Contains(t, err.Error(), "Use --profile only to select a profile")
}

// TestProfileHostConflictTokenViaCobra verifies the conflict check on the token subcommand.
func TestProfileHostConflictTokenViaCobra(t *testing.T) {
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")

	ctx := t.Context()
	cli := root.NewTree(ctx)
	cli.Add(Spec)

	err := cli.Execute(ctx, []string{
		"auth", "token",
		"--profile", "profile-1",
		"--host", "https://other.host.test",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `--profile "profile-1" has host "https://www.host1.test", which conflicts with --host "https://other.host.test"`)
}

// TestProfileHostCompatibleViaCobra verifies that matching --profile and --host
// pass the conflict check (the command will fail later for other reasons, but
// NOT with a conflict error).
func TestProfileHostCompatibleViaCobra(t *testing.T) {
	// Copy the fixture into a temp directory so the auth login flow's writes
	// (e.g. silent plaintext-fallback persistence on CI runners without a
	// usable keyring) cannot dirty the checked-in fixture.
	configPath := filepath.Join(t.TempDir(), ".databrickscfg")
	fixture, err := os.ReadFile("./testdata/.databrickscfg")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, fixture, 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	ctx := t.Context()
	cli := root.NewTree(ctx)
	cli.Add(Spec)

	err = cli.Execute(ctx, []string{
		"auth", "login",
		"--profile", "profile-1",
		"--host", "https://www.host1.test",
	})
	// The command may fail for other reasons (no browser, non-interactive, etc.)
	// but it should NOT fail with a conflict error.
	if err != nil {
		assert.NotContains(t, err.Error(), "conflicts with --host")
	}
}

func TestPromptForHostRejectsEmptyHost(t *testing.T) {
	tm := cmdiotest.StartOnPipeterm(t, promptForHost)
	tm.WaitForScreen("Databricks host")
	tm.Type(termemu.KeyEnter)
	tm.Golden("01-empty")
	tm.Type("  " + termemu.KeyEnter)
	tm.Golden("02-spaces")
	tm.Type("https://workspace.test " + termemu.KeyEnter)
	host, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "https://workspace.test", host)
}

func TestPromptForHostRejectsHostEmptyAfterNormalization(t *testing.T) {
	tm := cmdiotest.StartOnPipeterm(t, promptForHost)
	tm.WaitForScreen("Databricks host")
	tm.Type("?o=123" + termemu.KeyEnter)
	tm.Golden("01-query-params")
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("?o=123")) + "https://workspace.test/?o=123" + termemu.KeyEnter)
	host, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "https://workspace.test/?o=123", host)
}
