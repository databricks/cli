package sandbox

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The display name is set through the API, so status, list, config and the delete prompt show it escaped, and the
// local state keeps it as set.
func TestDisplayNameControlCharactersAreEscaped(t *testing.T) {
	const name = `proj\u001b]0;t\u0007\u001b[2J\nError: forged`
	api := newLifecycleFaultAPI(t, "", func(w http.ResponseWriter, r *http.Request) {
		entry := `{"name":"sandboxes/test-id","display_name":"` + name + `","status":{"state":"SANDBOX_STATE_RUNNING"}}`
		if r.URL.Path == "/api/2.0/sandboxes" {
			_, _ = fmt.Fprintf(w, `{"sandboxes":[%s]}`, entry)
			return
		}
		_, _ = fmt.Fprint(w, entry)
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: api.w.Config.Host, Token: api.w.Config.Token})
	require.NoError(t, err)
	ctx, _ := stateCtx(t)
	ctx = cmdio.MockDiscard(cmdctx.SetWorkspaceClient(ctx, w))

	for _, tc := range []struct {
		name string
		run  func(out *bytes.Buffer) error
	}{
		{
			name: "status",
			run: func(stdout *bytes.Buffer) error {
				cmd := newStatusCommand()
				cmd.SetContext(ctx)
				cmd.SetOut(stdout)
				return cmd.RunE(cmd, []string{"test-id"})
			},
		},
		{
			name: "list",
			run: func(stdout *bytes.Buffer) error {
				cmd := newListCommand()
				cmd.SetContext(ctx)
				cmd.SetOut(stdout)
				return cmd.RunE(cmd, nil)
			},
		},
		{
			name: "config",
			run: func(stdout *bytes.Buffer) error {
				cmd := newConfigCommand()
				require.NoError(t, cmd.Flags().Set("name", "proj"))
				cmd.SetContext(ctx)
				cmd.SetOut(stdout)
				return cmd.RunE(cmd, []string{"test-id"})
			},
		},
		{
			name: "delete prompt",
			run: func(stderr *bytes.Buffer) error {
				// The prompt goes to stderr; answering no deletes nothing.
				cmd := newDeleteCommand()
				cmd.SetContext(cmdio.InContext(ctx, cmdio.NewTestIOWith(strings.NewReader("n\n"), io.Discard, stderr, cmdio.TestOptions{PromptSupported: true})))
				return cmd.RunE(cmd, []string{"test-id"})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			require.NoError(t, tc.run(&out))
			assert.Contains(t, out.String(), `proj\u001b]0;t\u0007\u001b[2J\nError: forged`)
			assert.NotContains(t, out.String(), "\x1b]")
			assert.NotContains(t, out.String(), "\nError: forged")
		})
	}
	assert.Equal(t, []cachedSandbox{{ID: "test-id", Name: "proj\x1b]0;t\x07\x1b[2J\nError: forged"}}, getSandboxes(ctx, w.Config.Host))
}
