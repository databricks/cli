package bundle

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runInitInTerminal(t *testing.T, args []string, flags map[string]string) *cmdiotest.Program[struct{}] {
	cmd := newInitCommand()
	for name, value := range flags {
		require.NoError(t, cmd.Flags().Set(name, value))
	}
	return cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		cmd.SetContext(ctx)
		return struct{}{}, cmd.RunE(cmd, args)
	})
}

func pickTemplate(tm *cmdiotest.Program[struct{}], filter, item string) {
	tm.WaitForScreen("Template to use")
	tm.Type(filter)
	tm.WaitForScreen(item)
	tm.Type(termemu.KeyEnter)
}

// An empty argument (e.g. an unset variable in `bundle init "$TEMPLATE"`) gets
// the same prompt as no argument, including its handling of the choices that
// are not regular templates.
func TestInitEmptyTemplateArgPromptsLikeNoArg(t *testing.T) {
	for _, args := range [][]string{nil, {""}} {
		t.Run(fmt.Sprintf("args=%q", args), func(t *testing.T) {
			t.Run("custom", func(t *testing.T) {
				tm := runInitInTerminal(t, args, nil)
				pickTemplate(tm, "custom", "custom...")
				_, err := tm.Result()
				require.NoError(t, err)
				assert.Contains(t, tm.Raw(), "Please specify a path or Git repository to use a custom template.")
			})

			// The --template-dir check runs first in the AppKit init, so its
			// error shows the choice reached it without starting the init.
			t.Run("appkit", func(t *testing.T) {
				tm := runInitInTerminal(t, args, map[string]string{"template-dir": "subdir"})
				pickTemplate(tm, "appkit", "app-appkit")
				_, err := tm.Result()
				require.ErrorContains(t, err, "--template-dir is not supported for app-appkit")
			})

			t.Run("no terminal", func(t *testing.T) {
				cmd := newInitCommand()
				cmd.SetContext(cmdio.MockDiscard(t.Context()))
				err := cmd.RunE(cmd, args)
				assert.EqualError(t, err, "prompting is not supported. Please specify the path, name or URL of the template to use")
			})
		})
	}
}

func TestInitWritesLocalBundleMarkerOnDBR(t *testing.T) {
	// A DBR image is always based on Linux.
	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on Windows")
	}

	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	templateDir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(templateDir, "databricks_template_schema.json"), `{"properties": {}}`)
	testutil.WriteFile(t, filepath.Join(templateDir, "template", "my_project", "databricks.yml"), "bundle:\n  name: my_project\n")

	ctx := dbr.MockRuntime(t.Context(), dbr.Environment{IsDbr: true})
	ctx = cmdctx.SetWorkspaceClient(ctx, w)
	ctx = cmdio.MockDiscard(ctx)

	cmd := newInitCommand()
	output := flags.OutputText
	cmd.Flags().Var(&output, "output", "")
	require.NoError(t, cmd.Flags().Set("output-dir", "/Workspace/Users/me/out"))
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, []string{templateDir}))

	info, err := w.Workspace.GetStatusByPath(ctx, "/Workspace/Users/me/out/my_project/.databricks/.local_bundle")
	require.NoError(t, err)
	assert.Equal(t, int64(0), info.Size)
}
