package wrapup2026

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func newWrapCommand() *cobra.Command {
	var enabled bool
	var statsFile string
	cmd := &cobra.Command{}
	AddFlags(cmd, &enabled, &statsFile)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return Run(cmd.Context(), cmd, cmdctx.WorkspaceClient(cmd.Context()), statsFile, time.Now())
	}
	return cmd
}

func withOutput(cmd *cobra.Command, output flags.Output) *cobra.Command {
	cmd.Flags().Var(&output, "output", "")
	return cmd
}

func newTestWorkspaceClient(t *testing.T, host string) *databricks.WorkspaceClient {
	t.Helper()
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: host, Token: "token"})
	require.NoError(t, err)
	return w
}

func writeConfigFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}
