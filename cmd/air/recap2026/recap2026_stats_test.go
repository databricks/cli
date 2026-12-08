package recap2026

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// defaultRecapStatsFixture returns a fresh recap for a heavy user with every
// optional stat set. It is a function because the optional stats are pointers
// that tests mutate.
func defaultRecapStatsFixture() recapStats {
	peak := int64(256)
	return recapStats{
		Year:             recapYear,
		UserDisplayName:  "Ada Lovelace",
		TotalRuns:        1284,
		TotalGPUHours:    new(18432.5),
		DistinctGPUTypes: 3,
		FavoriteGPU:      &favoriteGPU{GPUType: "H100", GPUHoursShare: 0.62},
		LongestRun: &longestRun{
			Name:            "llama-70b-sft-final",
			DurationSeconds: 37*3600 + 12*60,
			GPUType:         "H100",
			GPUCount:        64,
		},
		PeakConcurrent: &peak,
		BusiestMonth:   &busiestMonth{Month: 3, Runs: 212},
		Coverage:       recapCoverage{TaskAttempts: 1290, MeasuredAttempts: 1280, InProgressAttempts: 3, RunsWithoutHardware: 1},
	}
}

func TestRecapStatsClientForDefaultsToMLflow(t *testing.T) {
	w := newTestWorkspaceClient(t, "https://ws.test")
	assert.Equal(t, mlflowRecapStatsClient{w: w}, recapStatsClientFor(w, "", recapProgress{}))
	assert.Equal(t, fileRecapStatsClient{path: "stats.json"}, recapStatsClientFor(w, "stats.json", recapProgress{}))
}

func TestFileRecapStatsClientPersonaFixtures(t *testing.T) {
	for _, persona := range []string{"marathon-trainer", "ai-frontier-explorer", "rising-trailblazer"} {
		t.Run(persona, func(t *testing.T) {
			client := fileRecapStatsClient{path: filepath.Join("testdata", "recap2026", persona+".json")}
			stats, err := client.GetRecapStats(t.Context(), recapYear)
			require.NoError(t, err)
			require.NoError(t, stats.validate())
			assert.NotEmpty(t, stats.UserDisplayName)
			assert.Equal(t, persona, classifyPersona(stats).ID)
		})
	}
}

func TestFileRecapStatsClientErrors(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	require.NoError(t, os.WriteFile(bad, []byte(`{"year": "twenty"}`), 0o600))

	_, err := fileRecapStatsClient{path: bad}.GetRecapStats(t.Context(), recapYear)
	assert.ErrorContains(t, err, "failed to parse stats file")

	_, err = fileRecapStatsClient{path: filepath.Join(t.TempDir(), "missing.json")}.GetRecapStats(t.Context(), recapYear)
	assert.ErrorContains(t, err, "failed to read stats file")
}

func TestRecapStatsValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(s *recapStats)
		errMsg string
	}{
		{
			name:   "wrong year",
			mutate: func(s *recapStats) { s.Year = 2025 },
			errMsg: "year: expected 2026, got 2025",
		},
		{
			name:   "negative runs",
			mutate: func(s *recapStats) { s.TotalRuns = -1 },
			errMsg: "must not be negative",
		},
		{
			name:   "negative GPU hours",
			mutate: func(s *recapStats) { s.TotalGPUHours = new(-1.0) },
			errMsg: "must not be negative",
		},
		{
			name:   "month too low",
			mutate: func(s *recapStats) { s.BusiestMonth.Month = 0 },
			errMsg: "busiest_month.month",
		},
		{
			name:   "month too high",
			mutate: func(s *recapStats) { s.BusiestMonth.Month = 13 },
			errMsg: "busiest_month.month",
		},
		{
			name:   "share is a percent",
			mutate: func(s *recapStats) { s.FavoriteGPU.GPUHoursShare = 62 },
			errMsg: "favorite_gpu.gpu_hours_share",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultRecapStatsFixture()
			tc.mutate(&s)
			assert.ErrorContains(t, s.validate(), tc.errMsg)
		})
	}
}

func TestRecapStatsValidateAllowsMissingOptionalStats(t *testing.T) {
	s := recapStats{Year: recapYear}
	assert.NoError(t, s.validate())
}

func TestRecapStatsPersonaFieldsJSON(t *testing.T) {
	data, err := json.Marshal(recapStats{Year: recapYear, ActiveWeeks: 3, ShortCompletedRuns: 5, HasMultiNodeRun: true})
	require.NoError(t, err)
	assert.Contains(t, string(data), `"active_weeks":3`)
	assert.Contains(t, string(data), `"short_completed_runs":5`)
	assert.Contains(t, string(data), `"has_multi_node_run":true`)
	data, err = json.Marshal(recapStats{Year: recapYear})
	require.NoError(t, err)
	assert.NotContains(t, string(data), `"active_weeks"`)
	assert.NotContains(t, string(data), `"short_completed_runs"`)
	assert.NotContains(t, string(data), `"has_multi_node_run"`)
}
