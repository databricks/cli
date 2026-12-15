package workspaceurls

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeDotSeparatedID(t *testing.T) {
	tests := []struct {
		name         string
		resourceType string
		id           string
		expected     string
	}{
		{"registered_models converts dots to slashes", "registered_models", "catalog.schema.model", "catalog/schema/model"},
		{"registered_models preserves slashes", "registered_models", "catalog/schema/model", "catalog/schema/model"},
		{"registered_models single part", "registered_models", "model", "model"},
		{"jobs ID unchanged", "jobs", "123", "123"},
		{"pipelines ID unchanged", "pipelines", "abc-def", "abc-def"},
		{"notebooks path unchanged", "notebooks", "/Users/user@example.com/nb", "/Users/user@example.com/nb"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeDotSeparatedID(tt.resourceType, tt.id)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestJobRunPath(t *testing.T) {
	assert.Equal(t, "jobs/123/runs/456", JobRunPath("123", "456"))
}

func TestJobRunURL(t *testing.T) {
	base := url.URL{Scheme: "https", Host: "host.com"}
	assert.Equal(t, "https://host.com/jobs/123/runs/456", JobRunURL(base, "123", "456"))

	withWorkspace := url.URL{Scheme: "https", Host: "host.com", RawQuery: "w=789"}
	assert.Equal(t, "https://host.com/jobs/123/runs/456?w=789", JobRunURL(withWorkspace, "123", "456"))
}

func TestResourceTypes(t *testing.T) {
	types := ResourceTypes()
	assert.NotEmpty(t, types)

	// Verify the list is sorted.
	for i := range len(types) - 1 {
		assert.Less(t, types[i], types[i+1])
	}
}

func TestWorkspaceBaseURL(t *testing.T) {
	tests := []struct {
		name        string
		host        string
		workspaceID string
		expected    string
	}{
		{"no workspace ID", "https://myworkspace.databricks.com", "", "https://myworkspace.databricks.com"},
		{"with workspace ID", "https://myworkspace.databricks.com", "123456", "https://myworkspace.databricks.com?w=123456"},
		{"trailing slash stripped", "https://myworkspace.databricks.com/", "", "https://myworkspace.databricks.com/"},
		{"trailing slash with workspace ID", "https://myworkspace.databricks.com/", "789", "https://myworkspace.databricks.com/?w=789"},
		{"adb hostname skips query param", "https://adb-123456.azuredatabricks.net", "123456", "https://adb-123456.azuredatabricks.net"},
		{"adb hostname mismatch adds param", "https://adb-999.azuredatabricks.net", "123456", "https://adb-999.azuredatabricks.net?w=123456"},
		{"connection-id-style workspace ID passes through", "https://spog.example.com", "123e4567-e89b-12d3-a456-426614174000", "https://spog.example.com?w=123e4567-e89b-12d3-a456-426614174000"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := workspaceBaseURL(tt.host, tt.workspaceID)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got.String())
		})
	}
}

func TestWorkspaceBaseURLInvalidHost(t *testing.T) {
	_, err := workspaceBaseURL("://invalid", "")
	assert.ErrorContains(t, err, "invalid workspace host")
}

func TestBuildResourceURL(t *testing.T) {
	tests := []struct {
		name         string
		host         string
		resourceType string
		id           string
		workspaceID  string
		expected     string
	}{
		{"simple path", "https://host.com", "jobs", "123", "", "https://host.com/jobs/123"},
		{"path with workspace ID", "https://host.com", "jobs", "123", "456", "https://host.com/jobs/123?w=456"},
		{
			name:         "notebook path",
			host:         "https://host.test",
			resourceType: "notebooks",
			id:           "12345",
			expected:     "https://host.test/editor/notebooks/12345",
		},
		{
			name:         "notebook path with workspace ID",
			host:         "https://host.test/",
			resourceType: "notebooks",
			id:           "12345",
			workspaceID:  "789",
			expected:     "https://host.test/editor/notebooks/12345?w=789",
		},
		{"registered model normalizes dots", "https://host.com", "registered_models", "catalog.schema.model", "", "https://host.com/explore/data/models/catalog/schema/model"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BuildResourceURL(tt.host, tt.resourceType, tt.id, tt.workspaceID)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestBuildResourceURLUnknownType(t *testing.T) {
	_, err := BuildResourceURL("https://host.com", "unknown", "123", "")
	assert.ErrorContains(t, err, "unknown resource type")
}

func TestResourceURL(t *testing.T) {
	tests := []struct {
		name         string
		resourceType string
		id           string
		expected     string
	}{
		{
			name:         "jobs",
			resourceType: "jobs",
			id:           "123",
			expected:     "https://host.test/jobs/123",
		},
		{
			name:         "experiments",
			resourceType: "experiments",
			id:           "exp-1",
			expected:     "https://host.test/ml/experiments/exp-1",
		},
		{
			name:         "dashboards",
			resourceType: "dashboards",
			id:           "d-1",
			expected:     "https://host.test/dashboardsv3/d-1/published",
		},
		{
			name:         "genie_spaces",
			resourceType: "genie_spaces",
			id:           "space-1",
			expected:     "https://host.test/genie/rooms/space-1",
		},
		{
			name:         "notebooks",
			resourceType: "notebooks",
			id:           "12345",
			expected:     "https://host.test/editor/notebooks/12345",
		},
		{
			name:         "notebook identifier is URL-escaped",
			resourceType: "notebooks",
			id:           "12?34#56",
			expected:     "https://host.test/editor/notebooks/12%3F34%2356",
		},
		{
			name:         "registered_models normalizes dots",
			resourceType: "registered_models",
			id:           "cat.sch.model",
			expected:     "https://host.test/explore/data/models/cat/sch/model",
		},
		{
			name:         "views normalizes dots",
			resourceType: "views",
			id:           "cat.sch.view",
			expected:     "https://host.test/explore/data/cat/sch/view",
		},
		{
			name:         "metric_views normalizes dots",
			resourceType: "metric_views",
			id:           "cat.sch.view",
			expected:     "https://host.test/explore/data/cat/sch/view",
		},
		{
			name:         "sql_warehouses alias resolves to warehouses",
			resourceType: "sql_warehouses",
			id:           "wh-1",
			expected:     "https://host.test/sql/warehouses/wh-1",
		},
		{
			name:         "warehouses canonical still works",
			resourceType: "warehouses",
			id:           "wh-1",
			expected:     "https://host.test/sql/warehouses/wh-1",
		},
		{
			name:         "unknown returns empty",
			resourceType: "nonexistent",
			id:           "123",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := url.URL{Scheme: "https", Host: "host.test"}
			got := ResourceURL(base, tt.resourceType, tt.id)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestDeploymentURL(t *testing.T) {
	tests := []struct {
		name         string
		deploymentID string
		version      int
		base         url.URL
		expected     string
	}{
		{
			name:         "id and version",
			deploymentID: "996980114684409",
			version:      2,
			base:         url.URL{Scheme: "https", Host: "host.com"},
			expected:     "https://host.com/deployments/996980114684409?version=2",
		},
		{
			// The version is only known once CreateVersion has run, so link to the
			// deployment itself rather than emitting version=0.
			name:         "zero version omits the query",
			deploymentID: "996980114684409",
			version:      0,
			base:         url.URL{Scheme: "https", Host: "host.com"},
			expected:     "https://host.com/deployments/996980114684409",
		},
		{
			// A base URL carrying ?w=<workspace id> keeps it, so a vanity or legacy
			// host still addresses the right workspace.
			name:         "preserves an existing query",
			deploymentID: "42",
			version:      7,
			base:         url.URL{Scheme: "https", Host: "host.com", RawQuery: "w=123"},
			expected:     "https://host.com/deployments/42?version=7&w=123",
		},
		{
			name:         "empty id returns empty",
			deploymentID: "",
			version:      1,
			base:         url.URL{Scheme: "https", Host: "host.com"},
			expected:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, DeploymentURL(tt.base, tt.deploymentID, tt.version))
		})
	}
}

func TestHasWorkspaceIDInHostname(t *testing.T) {
	tests := []struct {
		name        string
		hostname    string
		workspaceID string
		expected    bool
	}{
		{"matching adb prefix", "adb-123456.azuredatabricks.net", "123456", true},
		{"matching adb uppercase", "ADB-123456.azuredatabricks.net", "123456", true},
		{"different workspace ID", "adb-999.azuredatabricks.net", "123456", false},
		{"no adb prefix", "myworkspace.databricks.com", "123456", false},
		{"partial match in subdomain", "adb-123456789.azuredatabricks.net", "123456", false},
		{"adb prefix only hostname", "adb-123456", "123456", true},
		{"empty hostname", "", "123456", false},
		{"empty workspace ID", "adb-.azuredatabricks.net", "", true},
		{"vanity hostname with ID", "workspace-123456.example.com", "123456", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hasWorkspaceIDInHostname(tt.hostname, tt.workspaceID)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestModernizeJobRunPageURL(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		expected string
	}{
		{
			"legacy fragment form preserves workspace selector",
			"https://myworkspace.databricks.test/?o=900800700600#job/123/run/456",
			"https://myworkspace.databricks.test/jobs/123/runs/456?o=900800700600",
		},
		{
			"no workspace selector",
			"https://myworkspace.databricks.test/#job/123/run/456",
			"https://myworkspace.databricks.test/jobs/123/runs/456",
		},
		{
			"http host with port",
			"http://127.0.0.1:8080/?o=900800700600#job/1/run/2",
			"http://127.0.0.1:8080/jobs/1/runs/2?o=900800700600",
		},
		// The conversion is cosmetic, so any other format passes through unchanged.
		{
			"already modern path is left as-is",
			"https://myworkspace.databricks.test/jobs/123/runs/456?o=900800700600",
			"https://myworkspace.databricks.test/jobs/123/runs/456?o=900800700600",
		},
		{
			"incomplete fragment is left as-is",
			"https://myworkspace.databricks.test/?o=900800700600#job/123",
			"https://myworkspace.databricks.test/?o=900800700600#job/123",
		},
		{
			"empty job id is left as-is",
			"https://myworkspace.databricks.test/?o=900800700600#job//run/456",
			"https://myworkspace.databricks.test/?o=900800700600#job//run/456",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ModernizeJobRunPageURL(tt.raw))
		})
	}
}
