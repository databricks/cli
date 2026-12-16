package template

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go"
	workspaceConfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAirBasicMaterializesQuickstart(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(strings.NewReader(""), &stdout, &stderr))
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{
		Config: &workspaceConfig.Config{Host: "https://myhost.test"},
	})
	dir := t.TempDir()
	tmpl, err := (Resolver{TemplatePathOrUrl: string(AirBasic), OutputDir: dir}).Resolve(ctx)
	require.NoError(t, err)
	require.NoError(t, tmpl.Writer.Materialize(ctx, tmpl.Reader))

	names := []string{"README.md", "main.py", "workload.yaml"}
	assert.Equal(t, []string{
		"python-quickstart/README.md",
		"python-quickstart/main.py",
		"python-quickstart/workload.yaml",
	}, tmpl.Writer.InitResult().Outputs)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "python-quickstart", entries[0].Name())
	entries, err = os.ReadDir(filepath.Join(dir, "python-quickstart"))
	require.NoError(t, err)
	require.Len(t, entries, len(names))
	for _, name := range names {
		want, err := fs.ReadFile(builtinTemplates, path.Join("templates/air-basic/template/python-quickstart", name))
		require.NoError(t, err)
		got, err := os.ReadFile(filepath.Join(dir, "python-quickstart", name))
		require.NoError(t, err)
		assert.Equal(t, want, got, name)
	}
}
