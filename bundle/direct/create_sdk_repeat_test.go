package direct

import (
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resetFirstPost sends the first POST to the server and then fails it as a connection reset, as
// when the backend applied it and the response was lost; the SDK repeats such a request on its
// own, and the backend rejects the repeat as existing. With denyReads, every GET fails with a 403.
type resetFirstPost struct {
	resets    int
	denyReads bool
}

func (r *resetFirstPost) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.denyReads && req.Method == http.MethodGet {
		return &http.Response{
			StatusCode: http.StatusForbidden,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error_code":"PERMISSION_DENIED","message":"denied"}`)),
			Request:    req,
		}, nil
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || req.Method != http.MethodPost || r.resets > 0 {
		return resp, err
	}
	r.resets++
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return nil, &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
}

// createSchemaAfterSDKRepeat creates schema main.foo through a transport whose first POST the SDK
// repeats, with a stale entry recorded at its name when staleID is set, and returns the entry
// recorded afterwards, if any, and the create's error.
func createSchemaAfterSDKRepeat(t *testing.T, transport *resetFirstPost, staleID bool) (*dstate.ResourceEntry, error) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	cfg := &config.Config{Host: server.URL, Token: "testtoken", HTTPTransport: transport}
	// As the CLI configures its clients: the wrapper also records writes for WriteMayHaveApplied.
	httptransport.RetryReads(cfg)
	client, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	adapter, err := dresources.NewAdapter((*dresources.ResourceSchema)(nil), "schemas", client)
	require.NoError(t, err)

	d := &DeploymentUnit{ResourceKey: "resources.schemas.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	path := filepath.Join(t.TempDir(), "resources.json")
	if staleID {
		// Recorded by an earlier deploy: the deploy reads the entry's state as it opened it.
		earlier := &dstate.DeploymentState{}
		require.NoError(t, earlier.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
		require.NoError(t, earlier.SaveState(t.Context(), d.ResourceKey, "main.foo", &dresources.SchemaState{CatalogName: "main", Name: "foo"}, nil))
		finalizeEmptyIDState(t, earlier)
	}
	db := &dstate.DeploymentState{}
	require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))

	ctx := dresources.WithCurrentUser(t.Context(), testserver.TestUser.UserName)
	createErr := d.Create(ctx, db, &dresources.SchemaState{CatalogName: "main", Name: "foo"})

	finalizeEmptyIDState(t, db)
	saved := &dstate.DeploymentState{}
	require.NoError(t, saved.Open(t.Context(), path, dstate.ReadingFile, dstate.WithRecovery(false), dstate.OpenDmsArgs{}))
	entry, ok := saved.GetResourceEntry(d.ResourceKey)
	if !ok {
		return nil, createErr
	}
	return &entry, createErr
}

func TestCreateBindsAfterSDKRepeatedCreate(t *testing.T) {
	transport := &resetFirstPost{}
	entry, err := createSchemaAfterSDKRepeat(t, transport, false)
	require.NoError(t, err)
	assert.Equal(t, 1, transport.resets, "the SDK repeated the reset create")
	require.NotNil(t, entry)
	assert.Equal(t, "main.foo", entry.ID)
}

func TestCreateKeepsEntryAfterSDKRepeatedCreateWhenLookupFails(t *testing.T) {
	// The repeat's rejection is certain, but the first attempt may have created the schema: the
	// lookup cannot tell, so the entry at the name stays for the next plan to read.
	transport := &resetFirstPost{denyReads: true}
	entry, err := createSchemaAfterSDKRepeat(t, transport, true)
	require.Error(t, err)
	assert.True(t, dresources.IsAlreadyExists(err), "the create's rejection: %v", err)
	assert.NotContains(t, err.Error(), "no longer recorded")
	require.NotNil(t, entry)
	assert.Equal(t, "main.foo", entry.ID)
}
