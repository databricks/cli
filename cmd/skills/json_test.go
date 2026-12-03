package skills

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/flags"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fetch time is printed in UTC, whatever zone the catalog carries, in the
// JSON and in the provenance line on stderr.
func TestRunListJSONStaleCatalogSaysStale(t *testing.T) {
	catalog := &libskills.Catalog{
		Label:     "cached",
		Version:   "1.2.3",
		FetchedAt: time.Date(2026, 11, 1, 1, 0, 0, 0, time.FixedZone("UTC+1", 3600)),
		Stale:     true,
		Skills:    []libskills.Skill{{Name: "alpha"}},
	}

	cmd, stdout, stderr := listTestCmd(t, flags.OutputJSON)
	require.NoError(t, runList(cmd, listFakeSource{catalog}, false))
	assert.Contains(t, stdout.String(), `"stale": true`)
	assert.Contains(t, stdout.String(), `"fetched_at": "2026-11-01T00:00:00Z"`)
	assert.Contains(t, stderr.String(), "Skills come from cached (release 1.2.3, fetched ")
}

// The JSON says "stale": true and leaves out fetched_at, because a bundled copy
// has no fetch time. The provenance line still goes to stderr in JSON mode.
func TestRunSearchJSONStaleCatalogSaysStale(t *testing.T) {
	catalog := &libskills.Catalog{Label: "bundled", Version: "1.2.3", Stale: true, Skills: searchCatalog}

	cmd, stdout, stderr := listTestCmd(t, flags.OutputJSON)
	require.NoError(t, runSearch(cmd, listFakeSource{catalog}, []string{"jobs"}, false))
	assert.Contains(t, stdout.String(), `"stale": true`)
	assert.NotContains(t, stdout.String(), "fetched_at")
	assert.Contains(t, stderr.String(), "Skills come from bundled (release 1.2.3).")
}
