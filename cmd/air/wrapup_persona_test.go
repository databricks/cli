package aircmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// quietStats matches no persona rule, so each case below sets exactly the
// field that should trigger its persona.
func quietStats() *wrapStats {
	return &wrapStats{
		Year:             wrapYear,
		TotalRuns:        10,
		TotalGPUHours:    100,
		DistinctGPUTypes: 1,
		FavoriteGPU:      favoriteGPU{GPUType: "A10", GPUHoursShare: 1},
		LongestRun:       longestRun{DurationSeconds: 3600},
		BusiestMonth:     busiestMonth{Month: 1},
	}
}

func TestClassifyPersona(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(s *wrapStats)
		want   string
	}{
		{"sorcerer", func(s *wrapStats) { s.TotalGPUHours = sorcererMinGPUHours }, "big-data-sorcerer"},
		{"marathon", func(s *wrapStats) { s.LongestRun.DurationSeconds = marathonMinRunSeconds }, "marathon-trainer"},
		{"tensor titan", func(s *wrapStats) { s.FavoriteGPU = favoriteGPU{GPUType: "B300", GPUHoursShare: titanMinShare} }, "tensor-titan"},
		{"tensor titan needs a top-tier GPU", func(s *wrapStats) { s.FavoriteGPU = favoriteGPU{GPUType: "A10", GPUHoursShare: 1} }, "rising-trailblazer"},
		{"tensor titan needs a majority share", func(s *wrapStats) { s.FavoriteGPU = favoriteGPU{GPUType: "H100", GPUHoursShare: 0.5} }, "rising-trailblazer"},
		{"explorer", func(s *wrapStats) { s.DistinctGPUTypes = explorerMinDistinctGPUs }, "ai-frontier-explorer"},
		{"experiment enthusiast", func(s *wrapStats) { s.TotalRuns = enthusiastMinRuns }, "experiment-enthusiast"},
		{"fallback", func(s *wrapStats) {}, "rising-trailblazer"},
		{"sorcerer outranks marathon", func(s *wrapStats) {
			s.TotalGPUHours = sorcererMinGPUHours
			s.LongestRun.DurationSeconds = marathonMinRunSeconds
		}, "big-data-sorcerer"},
		{"explorer outranks experiment enthusiast", func(s *wrapStats) {
			s.DistinctGPUTypes = explorerMinDistinctGPUs
			s.TotalRuns = enthusiastMinRuns
		}, "ai-frontier-explorer"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := quietStats()
			tc.mutate(s)
			assert.Equal(t, tc.want, classifyPersona(s).ID)
		})
	}
}

func TestPersonasAreComplete(t *testing.T) {
	personas := []wrapPersona{fallbackPersona}
	for _, r := range personaRules {
		personas = append(personas, r.persona)
	}
	ids := map[string]bool{}
	for _, p := range personas {
		assert.NotEmpty(t, p.Article, p.ID)
		assert.NotEmpty(t, p.Title, p.ID)
		assert.NotEmpty(t, p.Tagline, p.ID)
		assert.False(t, ids[p.ID], "duplicate persona id %q", p.ID)
		ids[p.ID] = true
	}
}

func TestDefaultFixtureIsBigDataSorcerer(t *testing.T) {
	s := defaultWrapStatsFixture
	assert.Equal(t, "big-data-sorcerer", classifyPersona(&s).ID)
}
