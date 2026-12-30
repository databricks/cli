package direct

import (
	"io"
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

// denyReads fails every GET with a 403, as a lookup the deploying identity may not make. The test
// server's faults inject only 5xx, 429 and connection failures.
type denyReads struct {
	base http.RoundTripper
}

func (d denyReads) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		return d.base.RoundTrip(req)
	}
	return &http.Response{
		StatusCode: http.StatusForbidden,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error_code":"PERMISSION_DENIED","message":"denied"}`)),
		Request:    req,
	}, nil
}

// createSchemaAfterSDKRepeat creates schema main.foo. The server applies the first POST and then
// resets the connection, as when the response is lost; the SDK repeats such a request on its own,
// and the server rejects the repeat as existing. With staleID, an entry is recorded at the name
// first, and with deny, every lookup fails. It returns the POSTs sent, the entry recorded
// afterwards, if any, and the create's error.
func createSchemaAfterSDKRepeat(t *testing.T, staleID, deny bool) (int, *dstate.ResourceEntry, error) {
	server := testserver.NewInMemory(t)
	testserver.AddDefaultHandlers(server)
	faults := server.RequestFaults("")
	require.NoError(t, faults.Set(testserver.RequestFault{Request: "POST /api/2.1/unity-catalog/schemas", Occurrence: 1, Kind: testserver.FaultResetLate}))
	faults.SetRecording(true)
	transport := server.RoundTripper()
	if deny {
		transport = denyReads{transport}
	}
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
		// Recorded by an earlier deploy: the deploy reads the entry's state as it opened it. It has
		// no schema_id, as an entry saved before the internal ID was recorded: with one,
		// dropStaleName keeps the entry whatever the create's outcome.
		earlier := &dstate.DeploymentState{}
		require.NoError(t, earlier.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
		require.NoError(t, earlier.SaveState(t.Context(), d.ResourceKey, "main.foo", &dresources.SchemaState{CatalogName: "main", Name: "foo"}, nil))
		finalizeEmptyIDState(t, earlier)
	}
	db := &dstate.DeploymentState{}
	require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))

	ctx := dresources.WithCurrentUser(t.Context(), testserver.TestUser.UserName)
	createErr := d.Create(ctx, db, &dresources.SchemaState{CatalogName: "main", Name: "foo"})

	posts := 0
	for _, r := range faults.Requests() {
		if r.Method == http.MethodPost {
			posts++
		}
	}
	finalizeEmptyIDState(t, db)
	saved := &dstate.DeploymentState{}
	require.NoError(t, saved.Open(t.Context(), path, dstate.ReadingFile, dstate.WithRecovery(false), dstate.OpenDmsArgs{}))
	entry, ok := saved.GetResourceEntry(d.ResourceKey)
	if !ok {
		return posts, nil, createErr
	}
	return posts, &entry, createErr
}

func TestCreateBindsAfterSDKRepeatedCreate(t *testing.T) {
	posts, entry, err := createSchemaAfterSDKRepeat(t, false, false)
	require.NoError(t, err)
	assert.Equal(t, 2, posts, "the SDK repeated the reset create")
	require.NotNil(t, entry)
	assert.Equal(t, "main.foo", entry.ID)
}

func TestCreateKeepsEntryAfterSDKRepeatedCreateWhenLookupFails(t *testing.T) {
	// The repeat's rejection is certain, but the first attempt may have created the schema: the
	// lookup cannot tell, so the entry at the name stays for the next plan to read.
	posts, entry, err := createSchemaAfterSDKRepeat(t, true, true)
	require.Error(t, err)
	assert.Equal(t, 2, posts, "the SDK repeated the reset create")
	assert.True(t, dresources.IsAlreadyExists(err), "the create's rejection: %v", err)
	// dropStaleName adds this to the error when it drops the entry.
	assert.NotContains(t, err.Error(), "no longer recorded")
	require.NotNil(t, entry)
	assert.Equal(t, "main.foo", entry.ID)
}
