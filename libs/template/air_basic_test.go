package template

import (
	"bytes"
	"os"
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

func TestAirBasicInteractiveInit(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(strings.NewReader("bad/name\nexample\n"), &stdout, &stderr))
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{
		Config: &workspaceConfig.Config{Host: "https://myhost.test"},
	})
	dir := t.TempDir()
	tmpl, err := (Resolver{TemplatePathOrUrl: string(AirBasic), OutputDir: dir}).Resolve(ctx)
	require.NoError(t, err)
	require.NoError(t, tmpl.Writer.Materialize(ctx, tmpl.Reader))

	assert.Contains(t, stderr.String(), "Name for this project [my_air_project]: ")
	assert.Contains(t, stderr.String(), "Name must consist of letters, numbers, and underscores.")
	workload, err := os.ReadFile(filepath.Join(dir, "example", "workload.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(workload), "experiment_name: example")
	assert.Equal(t, []string{"example/AGENTS.md", "example/workload.yaml"}, tmpl.Writer.InitResult().Outputs)
}
