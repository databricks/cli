package aircmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assumedGroupBody is the identity/me response for a caller authorized by an assumed group.
const assumedGroupBody = `{"group": {"group_id": "3000033333", "group_name": "data-engineers"}}`

// assumedGroupServer answers identity/me with an assumed group, serves runsBody for the run
// listing, and returns 404 for anything else.
func assumedGroupServer(t *testing.T, runsBody string) *httptest.Server {
	t.Helper()
	iamutiltest.IsolateSCIMFallbackMemo(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.0/identity/me":
			_, _ = w.Write([]byte(assumedGroupBody))
		case "/api/2.2/jobs/runs/list":
			_, _ = w.Write([]byte(runsBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// assertAssumedGroupEnvelope checks that out is the JSON error envelope of an assumed-group
// rejection: PERMISSION_DENIED, permanent, not retryable.
func assertAssumedGroupEnvelope(t *testing.T, out string, err error) {
	t.Helper()
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var env struct {
		Error struct {
			Code      string `json:"code"`
			Kind      string `json:"kind"`
			Retryable bool   `json:"retryable"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &env), out)
	assert.Equal(t, "PERMISSION_DENIED", env.Error.Code)
	assert.Equal(t, "PERMANENT", env.Error.Kind)
	assert.False(t, env.Error.Retryable)
}

func TestRunDryRunAssumedGroupCallerIsPermissionDenied(t *testing.T) {
	srv := assumedGroupServer(t, runsListBodyForAssumedGroup(t))
	result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputJSON, srv.URL, minimalConfig, "--dry-run")
	assertAssumedGroupEnvelope(t, result.stdout, result.err)
}

func TestRunSubmitAssumedGroupCallerIsPermissionDenied(t *testing.T) {
	srv := assumedGroupServer(t, runsListBodyForAssumedGroup(t))
	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cmd := withOutput(newRunCommandWithValidationTimeout(dryRunValidationTimeout, true), flags.OutputJSON)
	require.NoError(t, cmd.ParseFlags([]string{"--file", cfgPath}))

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &stdout, &stderr, "", ""))
	w := newTestWorkspaceClient(t, srv.URL)
	ctx = cmdctx.SetWorkspaceClient(ctx, w)
	cmd.SetContext(ctx)

	err := cmd.RunE(cmd, nil)
	assertAssumedGroupEnvelope(t, stdout.String(), err)
}

func TestListAssumedGroupCallerIsPermissionDenied(t *testing.T) {
	srv := assumedGroupServer(t, runsListBodyForAssumedGroup(t))
	cmd := withOutput(newListCommand(), flags.OutputJSON)

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &stdout, &stderr, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL)))

	err := cmd.RunE(cmd, nil)
	assertAssumedGroupEnvelope(t, stdout.String(), err)
}

func TestCancelAllAssumedGroupCallerIsPermissionDenied(t *testing.T) {
	srv := assumedGroupServer(t, runsListBodyForAssumedGroup(t))
	var buf bytes.Buffer
	err := runCancelAll(t, newTestWorkspaceClient(t, srv.URL), flags.OutputJSON, nil, &buf)
	assertAssumedGroupEnvelope(t, buf.String(), err)
}

// runsListBodyForAssumedGroup lists one air run, so the commands reach the current-user lookup.
func runsListBodyForAssumedGroup(t *testing.T) string {
	t.Helper()
	return runsListBody(t, "", airBaseRun(1, "me@example.com", "GPU_1xA10", 1, "exp"))
}
