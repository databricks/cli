package sandbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetiredCommandsReturnMigrationErrorsWithoutConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"register", []string{"register"}, []string{"sandbox register command has been retired, and is no longer required for sandbox SSH connection.", "databricks sandbox ssh <sandbox>", "databricks sandbox ssh-setup <sandbox> --name ALIAS --profile PROFILE"}},
		{"register name flag", []string{"register", "--name", "laptop"}, []string{"sandbox register command has been retired, and is no longer required for sandbox SSH connection."}},
		{"register equals flag", []string{"register", "--name=laptop"}, []string{"sandbox register command has been retired, and is no longer required for sandbox SSH connection."}},
		{"register help", []string{"register", "--help"}, []string{"sandbox register command has been retired, and is no longer required for sandbox SSH connection."}},
		{"register extra arguments", []string{"register", "old-argument", "--unknown"}, []string{"sandbox register command has been retired, and is no longer required for sandbox SSH connection."}},
		{"ssh-key", []string{"ssh-key"}, []string{"sandbox ssh-key list/delete have been retired"}},
		{"ssh-key list json", []string{"ssh-key", "list", "--json"}, []string{"databricks api get /api/2.0/lakebox/ssh-keys --profile PROFILE"}},
		{"ssh-key delete", []string{"ssh-key", "delete", "old-key-hash"}, []string{"databricks api delete /api/2.0/lakebox/ssh-keys/KEY_HASH --profile PROFILE", "selected existing key"}},
		{"ssh-key delete flags", []string{"ssh-key", "delete", "old-key-hash", "--profile", "missing", "--unknown"}, []string{"sandbox ssh-key list/delete have been retired"}},
		{"ssh-key help", []string{"ssh-key", "list", "--help"}, []string{"sandbox ssh-key list/delete have been retired"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homeDir := t.TempDir()
			ctx := env.WithUserHomeDir(t.Context(), homeDir)
			ctx = env.Set(ctx, "DATABRICKS_CONFIG_FILE", filepath.Join(homeDir, "missing-config"))
			ctx = env.Set(ctx, "DATABRICKS_CONFIG_PROFILE", "missing-profile")
			var output bytes.Buffer
			tree := root.NewTree(ctx)
			tree.Add(Spec)
			tree.AddGroups()
			tree.SetOut(&output)
			tree.SetErr(&output)
			err := tree.Execute(ctx, append([]string{"sandbox"}, tc.args...))
			require.Error(t, err)
			assert.Equal(t, 1, root.ExitStatus(err))
			for _, text := range tc.want {
				assert.ErrorContains(t, err, text)
			}
			assert.NotContains(t, err.Error(), "No SSH keys, configuration, or server registrations were changed")
			entries, readErr := os.ReadDir(homeDir)
			require.NoError(t, readErr)
			assert.Empty(t, entries)
		})
	}
}

func TestRetiredCommandHelpExplainsMigration(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    string
	}{
		{"register", "databricks sandbox ssh-setup <sandbox> --name ALIAS --profile PROFILE"},
		{"ssh-key", "databricks api delete /api/2.0/lakebox/ssh-keys/KEY_HASH --profile PROFILE"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			var output bytes.Buffer
			tree := root.NewTree(t.Context())
			tree.Add(Spec)
			tree.AddGroups()
			tree.SetOut(&output)
			tree.SetErr(&output)
			require.NoError(t, tree.Execute(t.Context(), []string{"help", "sandbox", tc.command}))
			assert.Contains(t, output.String(), tc.want)
		})
	}
}

func TestRetiredCommandsDoNotCompleteFiles(t *testing.T) {
	for _, command := range []string{"register", "ssh-key"} {
		t.Run(command, func(t *testing.T) {
			var output, stderr bytes.Buffer
			tree := root.NewTree(t.Context())
			tree.Add(Spec)
			tree.AddGroups()
			tree.SetOut(&output)
			tree.SetErr(&stderr)
			require.NoError(t, tree.Execute(t.Context(), []string{"__complete", "sandbox", command, ""}))
			assert.Equal(t, ":4\n", output.String())
		})
	}
}
