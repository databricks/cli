package recap2026

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// quietStats matches no persona rule, so each case below sets exactly the
// field that should trigger its persona.
func quietStats() *recapStats {
	return &recapStats{
		Year:             recapYear,
		TotalRuns:        10,
		TotalGPUHours:    new(100.0),
		DistinctGPUTypes: 1,
		FavoriteGPU:      &favoriteGPU{GPUType: "A10", GPUHoursShare: 1},
		LongestRun:       &longestRun{DurationSeconds: 3600},
		BusiestMonth:     &busiestMonth{Month: 1},
	}
}

func TestClassifyPersona(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(s *recapStats)
		want   string
	}{
		{
			name:   "sorcerer",
			mutate: func(s *recapStats) { s.TotalGPUHours = new(float64(sorcererMinGPUHours)) },
			want:   "data-ai-sorcerer",
		},
		{
			name:   "marathon",
			mutate: func(s *recapStats) { s.LongestRun.DurationSeconds = marathonMinRunSeconds },
			want:   "marathon-trainer",
		},
		{
			name:   "tensor titan",
			mutate: func(s *recapStats) { s.FavoriteGPU = &favoriteGPU{GPUType: "B300", GPUHoursShare: titanMinShare} },
			want:   "tensor-titan",
		},
		{
			name: "tensor titan at the minimum GPU hours",
			mutate: func(s *recapStats) {
				s.TotalGPUHours = new(6.0)
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: titanMinShare}
			},
			want: "tensor-titan",
		},
		{
			name: "just under the tensor titan minimum GPU hours",
			mutate: func(s *recapStats) {
				s.TotalGPUHours = new(5.999)
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: 1}
			},
			want: "rising-trailblazer",
		},
		{
			name: "tensor titan needs known GPU hours",
			mutate: func(s *recapStats) {
				s.TotalGPUHours = nil
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: 1}
			},
			want: "rising-trailblazer",
		},
		{
			name: "low GPU hours allow the next matching persona",
			mutate: func(s *recapStats) {
				s.TotalGPUHours = new(5.0)
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: 1}
				s.ActiveWeeks = 3
			},
			want: "steady-builder",
		},
		{
			name:   "tensor titan needs a top-tier GPU",
			mutate: func(s *recapStats) { s.FavoriteGPU = &favoriteGPU{GPUType: "A10", GPUHoursShare: 1} },
			want:   "rising-trailblazer",
		},
		{
			name:   "tensor titan needs a majority share",
			mutate: func(s *recapStats) { s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: 0.5} },
			want:   "rising-trailblazer",
		},
		{
			name:   "explorer",
			mutate: func(s *recapStats) { s.DistinctGPUTypes = explorerMinDistinctGPUs },
			want:   "ai-frontier-explorer",
		},
		{
			name:   "experiment enthusiast",
			mutate: func(s *recapStats) { s.TotalRuns = enthusiastMinRuns },
			want:   "experiment-enthusiast",
		},
		{
			name:   "just under the sorcerer threshold",
			mutate: func(s *recapStats) { s.TotalGPUHours = new(sorcererMinGPUHours - 0.5) },
			want:   "rising-trailblazer",
		},
		{
			name:   "just under the marathon threshold",
			mutate: func(s *recapStats) { s.LongestRun.DurationSeconds = marathonMinRunSeconds - 1 },
			want:   "rising-trailblazer",
		},
		{
			name: "just under the tensor titan share",
			mutate: func(s *recapStats) {
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: titanMinShare - 0.01}
			},
			want: "rising-trailblazer",
		},
		{
			name:   "just under the explorer threshold",
			mutate: func(s *recapStats) { s.DistinctGPUTypes = explorerMinDistinctGPUs - 1 },
			want:   "rising-trailblazer",
		},
		{
			name:   "just under the experiment enthusiast threshold",
			mutate: func(s *recapStats) { s.TotalRuns = enthusiastMinRuns - 1 },
			want:   "rising-trailblazer",
		},
		{
			name: "just under the weekly and short run thresholds",
			mutate: func(s *recapStats) {
				s.ActiveWeeks = 2
				s.ShortCompletedRuns = 4
			},
			want: "rising-trailblazer",
		},
		{
			name: "titan outranks the new personas",
			mutate: func(s *recapStats) {
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: 1}
				s.ActiveWeeks = 3
				s.ShortCompletedRuns = 5
				s.HasMultiNodeRun = true
			},
			want: "tensor-titan",
		},
		{
			name:   "fallback",
			mutate: func(s *recapStats) {},
			want:   "rising-trailblazer",
		},
		{
			name: "no runs falls back without optional stats",
			mutate: func(s *recapStats) {
				*s = recapStats{Year: recapYear}
			},
			want: "rising-trailblazer",
		},
		{
			name: "sorcerer outranks marathon",
			mutate: func(s *recapStats) {
				s.TotalGPUHours = new(float64(sorcererMinGPUHours))
				s.LongestRun.DurationSeconds = marathonMinRunSeconds
			},
			want: "data-ai-sorcerer",
		},
		{
			name: "experiment enthusiast outranks explorer",
			mutate: func(s *recapStats) {
				s.DistinctGPUTypes = explorerMinDistinctGPUs
				s.TotalRuns = enthusiastMinRuns
			},
			want: "experiment-enthusiast",
		},
		{
			name: "explorer below the experiment enthusiast threshold",
			mutate: func(s *recapStats) {
				s.DistinctGPUTypes = explorerMinDistinctGPUs
				s.TotalRuns = enthusiastMinRuns - 1
			},
			want: "ai-frontier-explorer",
		},
		{
			name: "explorer outranks tensor titan",
			mutate: func(s *recapStats) {
				s.DistinctGPUTypes = explorerMinDistinctGPUs
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: titanMinShare}
			},
			want: "ai-frontier-explorer",
		},
		{
			name: "experiment enthusiast outranks tensor titan",
			mutate: func(s *recapStats) {
				s.TotalRuns = enthusiastMinRuns
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: titanMinShare}
			},
			want: "experiment-enthusiast",
		},
		{
			name: "experiment enthusiast outranks both explorer and tensor titan",
			mutate: func(s *recapStats) {
				s.DistinctGPUTypes = explorerMinDistinctGPUs
				s.TotalRuns = enthusiastMinRuns
				s.FavoriteGPU = &favoriteGPU{GPUType: "H100", GPUHoursShare: titanMinShare}
			},
			want: "experiment-enthusiast",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := quietStats()
			tc.mutate(s)
			assert.Equal(t, tc.want, classifyPersona(s).ID)
		})
	}
}

func TestConductorTagline(t *testing.T) {
	s := quietStats()
	s.HasMultiNodeRun = true
	s.PeakConcurrent = new(int64(1024))
	assert.Equal(t, "At your peak, you had 1,024 GPUs working at once.", classifyPersona(s).Tagline)

	for _, peak := range []*int64{nil, new(int64(1))} {
		s.PeakConcurrent = peak
		assert.Equal(t, "You had many GPUs working at once!", classifyPersona(s).Tagline)
	}
}

func TestPersonaThresholds(t *testing.T) {
	assert.InDelta(t, 1_200.0, sorcererMinGPUHours, 1e-9)
	assert.Equal(t, int64(10*3600), int64(marathonMinRunSeconds))
	assert.Equal(t, 6, titanMinGPUHours)
	assert.InDelta(t, 0.75, titanMinShare, 1e-9)
	assert.Equal(t, 3, explorerMinDistinctGPUs)
	assert.Equal(t, int64(200), int64(enthusiastMinRuns))
}

func TestPersonasAreComplete(t *testing.T) {
	personas := []recapPersona{fallbackPersona}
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
	s := defaultRecapStatsFixture()
	assert.Equal(t, "data-ai-sorcerer", classifyPersona(&s).ID)
}
