package skills

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/flags"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunListJSONStaleCatalogSaysStale(t *testing.T) {
	catalog := &libskills.Catalog{
		Label:     "cached",
		Version:   "1.2.3",
		FetchedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		Stale:     true,
		Skills:    []libskills.Skill{{Name: "alpha"}},
	}

	cmd, stdout, _ := listTestCmd(t, flags.OutputJSON)
	require.NoError(t, runList(cmd, listFakeSource{catalog}, false))
	assert.Contains(t, stdout.String(), `"stale": true`)
	assert.Contains(t, stdout.String(), `"fetched_at": "2026-11-01T00:00:00Z"`)
}

// A stale catalog gets the provenance line in both output modes, as skills list
// prints it. The JSON says "stale": true and leaves out fetched_at, because a
// bundled copy has no fetch time.
func TestRunSearchStaleCatalogSaysStale(t *testing.T) {
	catalog := &libskills.Catalog{Label: "bundled", Version: "1.2.3", Stale: true, Skills: searchCatalog}

	cmd, stdout, stderr := listTestCmd(t, flags.OutputJSON)
	require.NoError(t, runSearch(cmd, listFakeSource{catalog}, []string{"jobs"}, false))
	assert.Contains(t, stdout.String(), `"stale": true`)
	assert.NotContains(t, stdout.String(), "fetched_at")
	assert.Contains(t, stderr.String(), "could not be refreshed")

	cmd, _, stderr = listTestCmd(t, flags.OutputText)
	require.NoError(t, runSearch(cmd, listFakeSource{catalog}, []string{"jobs"}, false))
	assert.Contains(t, stderr.String(), "could not be refreshed")
}
