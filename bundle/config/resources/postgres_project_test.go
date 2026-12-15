package resources

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestPostgresProjectURLWithoutUid pins how `bundle summary` shows a project whose state has no
// uid, as one deployed by an older CLI has until its next deploy: no URL line, rather than the
// "(not deployed)" that ("", true) renders.
func TestPostgresProjectURLWithoutUid(t *testing.T) {
	baseURL := url.URL{Scheme: "https", Host: "example.cloud.databricks.com"}

	deployed := &PostgresProject{ID: "projects/my-project"}
	deployed.InitializeURL(baseURL)
	rawURL, supportsURL := deployed.GetURL()
	assert.False(t, supportsURL)
	assert.Empty(t, rawURL)

	notDeployed := &PostgresProject{}
	notDeployed.InitializeURL(baseURL)
	rawURL, supportsURL = notDeployed.GetURL()
	assert.True(t, supportsURL)
	assert.Empty(t, rawURL)

	withUid := &PostgresProject{ID: "projects/my-project", Uid: "4a0e7c2e-1b7d-4c55-9a51-2f0c7b8d9e10"}
	withUid.InitializeURL(baseURL)
	rawURL, supportsURL = withUid.GetURL()
	assert.True(t, supportsURL)
	assert.Equal(t, "https://example.cloud.databricks.com/lakebase/projects/4a0e7c2e-1b7d-4c55-9a51-2f0c7b8d9e10", rawURL)
}
