package aircmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFixtureWrapStatsClient(t *testing.T) {
	stats, err := fixtureWrapStatsClient{}.GetWrapStats(t.Context(), wrapYear)
	require.NoError(t, err)
	require.NoError(t, stats.validate())
	assert.Equal(t, defaultWrapStatsFixture, *stats)

	// The client hands out a copy, so callers can't mutate the shared fixture.
	stats.TotalRuns = 0
	assert.NotZero(t, defaultWrapStatsFixture.TotalRuns)
}

func TestFileWrapStatsClientPersonaFixtures(t *testing.T) {
	for _, persona := range []string{"marathon-trainer", "ai-frontier-explorer", "rising-trailblazer"} {
		t.Run(persona, func(t *testing.T) {
			client := fileWrapStatsClient{path: filepath.Join("testdata", "wrapup", persona+".json")}
			stats, err := client.GetWrapStats(t.Context(), wrapYear)
			require.NoError(t, err)
			require.NoError(t, stats.validate())
			assert.NotEmpty(t, stats.UserDisplayName)
			assert.Equal(t, persona, classifyPersona(stats).ID)
		})
	}
}

func TestFileWrapStatsClientErrors(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	require.NoError(t, os.WriteFile(bad, []byte(`{"year": "twenty"}`), 0o600))

	_, err := fileWrapStatsClient{path: bad}.GetWrapStats(t.Context(), wrapYear)
	assert.ErrorContains(t, err, "failed to parse stats file")

	_, err = fileWrapStatsClient{path: filepath.Join(t.TempDir(), "missing.json")}.GetWrapStats(t.Context(), wrapYear)
	assert.ErrorContains(t, err, "failed to read stats file")
}

func TestWrapStatsValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(s *wrapStats)
		errMsg string
	}{
		{"wrong year", func(s *wrapStats) { s.Year = 2025 }, "year: expected 2026, got 2025"},
		{"month too low", func(s *wrapStats) { s.BusiestMonth.Month = 0 }, "busiest_month.month"},
		{"month too high", func(s *wrapStats) { s.BusiestMonth.Month = 13 }, "busiest_month.month"},
		{"share is a percent", func(s *wrapStats) { s.FavoriteGPU.GPUHoursShare = 62 }, "favorite_gpu.gpu_hours_share"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultWrapStatsFixture
			tc.mutate(&s)
			assert.ErrorContains(t, s.validate(), tc.errMsg)
		})
	}
}

func TestAiTrainingWrapStatsClient(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "wrapup", "marathon-trainer.json"))
	require.NoError(t, err)

	var gotYear string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == aiTrainingWrapStatsPath {
			gotYear = r.URL.Query().Get("year")
			_, _ = w.Write(body)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	client := aiTrainingWrapStatsClient{w: newTestWorkspaceClient(t, srv.URL)}
	stats, err := client.GetWrapStats(t.Context(), wrapYear)
	require.NoError(t, err)
	assert.Equal(t, "2026", gotYear)
	assert.Equal(t, "Grace Hopper", stats.UserDisplayName)
	assert.Equal(t, int64(260400), stats.LongestRun.DurationSeconds)
}
