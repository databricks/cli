package rules

import (
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newCurrentUserTestClient builds a workspace client the way the bundle's
// workspace client is built, with the health-checked transport that repeats a
// failing read.
func newCurrentUserTestClient(t *testing.T, host string) *databricks.WorkspaceClient {
	cfg := &sdkconfig.Config{
		Host:  host,
		Token: testserver.UserNameTokenPrefix + "test",
	}
	cfg.HTTPTransport = httptransport.HealthChecked(cfg.InsecureSkipVerify)
	httptransport.RetryReads(cfg)

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	return w
}

// setupCurrentUserTest returns a bundle wired to a fresh test server and the
// server, with the user cache writing to a temporary directory.
func setupCurrentUserTest(t *testing.T) (*bundle.Bundle, *testserver.Server) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)

	root := vfs.MustNew(t.TempDir())
	b := &bundle.Bundle{BundleRoot: root, SyncRoot: root}
	b.Config.Bundle = config.Bundle{Name: "test", Target: "dev"}
	b.Config.Workspace.Host = server.URL
	b.SetWorkpaceClient(w)
	b.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b.Metrics)
	return b, server
}

func TestCurrentUserRecordsScimRead(t *testing.T) {
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	user, err := currentUser(t.Context(), b, b.WorkspaceClient(t.Context()))
	require.NoError(t, err)
	require.NotNil(t, user)

	// The read went to the service, so the deploy measuring it starts the
	// identity/me shadow call after the lineage is attached.
	assert.True(t, b.CurrentUserReadFromSCIM)
}

func TestCurrentUserCacheHitRecordsNothing(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_ENABLED", "true")
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	_, err := currentUser(t.Context(), b, b.WorkspaceClient(t.Context()))
	require.NoError(t, err)
	assert.True(t, b.CurrentUserReadFromSCIM)

	// A second bundle with the same fingerprint hits the cache: it records no
	// read, so there is nothing for the deploy to measure.
	b2 := &bundle.Bundle{BundleRoot: b.BundleRoot, SyncRoot: b.SyncRoot}
	b2.Config.Bundle = config.Bundle{Name: "test", Target: "dev"}
	b2.Config.Workspace.Host = b.Config.Workspace.Host
	b2.SetWorkpaceClient(b.WorkspaceClient(t.Context()))
	b2.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b2.Metrics)

	user, err := currentUser(t.Context(), b2, b2.WorkspaceClient(t.Context()))
	require.NoError(t, err)
	require.NotNil(t, user)

	assert.False(t, b2.CurrentUserReadFromSCIM)
}
