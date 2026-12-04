package wrapup2026

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// finishedAttempt is a finished attempt of job run job that ran for millis.
func finishedAttempt(job string, start, millis int64) wrapAttempt {
	return wrapAttempt{jobRunID: job, runName: "run-" + job, startMillis: start, endMillis: start + millis, finished: true}
}

func summarize(t *testing.T, attempts []wrapAttempt, hardware map[string]wrapHardware) *wrapStats {
	t.Helper()
	s, err := summarizeWrapAttempts(wrapYear, "Grace", attempts, hardware, wrapCoverage{})
	require.NoError(t, err)
	return s
}

func TestParseWrapHardwareCountIsTheTotal(t *testing.T) {
	tests := []struct {
		accelType string
		count     int64
		want      wrapHardware
		ok        bool
	}{
		{
			accelType: "GPU_8xH100",
			count:     8,
			want:      wrapHardware{model: "H100", count: 8},
			ok:        true,
		},
		{
			accelType: "GPU_8xH100",
			count:     16,
			want:      wrapHardware{model: "H100", count: 16},
			ok:        true,
		},
		{
			accelType: "GPU_1xA10",
			count:     1,
			want:      wrapHardware{model: "A10", count: 1},
			ok:        true,
		},
		{
			accelType: "GPU_8xH100",
			count:     12,
		},
		{
			accelType: "GPU_8xH100",
			count:     0,
		},
		{
			accelType: "TPU_V5",
			count:     8,
		},
		{
			accelType: "",
			count:     1,
		},
	}
	for _, tc := range tests {
		got, ok := parseWrapHardware(tc.accelType, tc.count)
		assert.Equal(t, tc.ok, ok, "%s x %d", tc.accelType, tc.count)
		assert.Equal(t, tc.want, got, "%s x %d", tc.accelType, tc.count)
	}
}

func TestWrapGPUHoursAreDurationTimesTheTotalCount(t *testing.T) {
	s := summarize(t,
		[]wrapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("2", march2, hourMillis), finishedAttempt("3", march2, hourMillis)},
		map[string]wrapHardware{"1": {"H100", 8}, "2": {"H100", 16}, "3": {"A10", 1}})
	assert.InDelta(t, 25.0, *s.TotalGPUHours, 1e-9)
	assert.Equal(t, 2, s.DistinctGPUTypes)
	assert.Equal(t, "H100", s.FavoriteGPU.GPUType)
	assert.InDelta(t, 24.0/25.0, s.FavoriteGPU.GPUHoursShare, 1e-9)
	assert.Equal(t, int64(3), s.Coverage.MeasuredAttempts)
}

func TestWrapRetriesAreOneRun(t *testing.T) {
	s := summarize(t,
		[]wrapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("1", march2+2*hourMillis, hourMillis)},
		map[string]wrapHardware{"1": {"H100", 8}})
	assert.Equal(t, int64(1), s.TotalRuns)
	assert.Equal(t, int64(2), s.Coverage.TaskAttempts)
	assert.InDelta(t, 16.0, *s.TotalGPUHours, 1e-9)
	assert.Equal(t, &longestRun{Name: "run-1", DurationSeconds: 2 * 3600, GPUType: "H100", GPUCount: 8}, s.LongestRun)
}

func TestWrapInProgressAndBrokenAttemptsHaveNoDuration(t *testing.T) {
	running := wrapAttempt{jobRunID: "1", startMillis: march2}
	noEnd := wrapAttempt{jobRunID: "2", startMillis: march2, finished: true}
	backwards := wrapAttempt{jobRunID: "3", startMillis: march2, endMillis: march2 - 1, finished: true}
	s := summarize(t, []wrapAttempt{running, noEnd, backwards}, map[string]wrapHardware{"1": {"A10", 1}, "2": {"A10", 1}, "3": {"A10", 1}})
	assert.Equal(t, int64(3), s.TotalRuns)
	assert.Equal(t, int64(1), s.Coverage.InProgressAttempts)
	assert.Equal(t, int64(2), s.Coverage.AttemptsWithoutDuration)
	assert.Zero(t, s.Coverage.MeasuredAttempts)
	assert.Nil(t, s.TotalGPUHours, "no attempt could be measured, which is not zero GPU hours")
	assert.Nil(t, s.LongestRun)
	assert.Nil(t, s.PeakConcurrent)
}

func TestWrapUnknownHardwareKeepsTheRunButNotItsGPUHours(t *testing.T) {
	s := summarize(t,
		[]wrapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("2", march2, 3*hourMillis)},
		map[string]wrapHardware{"1": {"A10", 1}})
	assert.Equal(t, int64(2), s.TotalRuns)
	assert.InDelta(t, 1.0, *s.TotalGPUHours, 1e-9)
	assert.Equal(t, &longestRun{Name: "run-2", DurationSeconds: 3 * 3600}, s.LongestRun, "no hardware is shown for the longest run")
}

func TestWrapMeasuredZeroIsZeroGPUHours(t *testing.T) {
	s := summarize(t, []wrapAttempt{finishedAttempt("1", march2, 0)}, map[string]wrapHardware{"1": {"A10", 1}})
	require.NotNil(t, s.TotalGPUHours)
	assert.Zero(t, *s.TotalGPUHours)
	assert.Nil(t, s.FavoriteGPU)
	assert.Nil(t, s.LongestRun)
}

func TestWrapPeakConcurrentGPUs(t *testing.T) {
	tests := []struct {
		name     string
		attempts []wrapAttempt
		want     int64
	}{
		{
			name:     "overlapping attempts add up",
			attempts: []wrapAttempt{finishedAttempt("1", march2, 2*hourMillis), finishedAttempt("2", march2+hourMillis, 2*hourMillis)},
			want:     24,
		},
		{
			name:     "back-to-back attempts don't overlap",
			attempts: []wrapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("2", march2+hourMillis, hourMillis)},
			want:     16,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := summarize(t, tc.attempts, map[string]wrapHardware{"1": {"H100", 8}, "2": {"H100", 16}})
			require.NotNil(t, s.PeakConcurrent)
			assert.Equal(t, tc.want, *s.PeakConcurrent)
		})
	}
}

func TestWrapBusiestMonthCountsRunsByTheirFirstStart(t *testing.T) {
	s := summarize(t, []wrapAttempt{
		finishedAttempt("1", march2, hourMillis),
		finishedAttempt("2", july1, hourMillis),
		finishedAttempt("2", july1+hourMillis, hourMillis),
		{jobRunID: "3", startMillis: july1},
	}, nil)
	assert.Equal(t, &busiestMonth{Month: 7, Runs: 2}, s.BusiestMonth)
}

func TestWrapBusiestMonthTieGoesToTheEarlierMonth(t *testing.T) {
	s := summarize(t, []wrapAttempt{finishedAttempt("1", july1, hourMillis), finishedAttempt("2", march2, hourMillis)}, nil)
	assert.Equal(t, &busiestMonth{Month: 3, Runs: 1}, s.BusiestMonth)
}

func TestWrapNoAttempts(t *testing.T) {
	s := summarize(t, nil, nil)
	assert.Equal(t, &wrapStats{Year: wrapYear, UserDisplayName: "Grace"}, s)
}

func TestWrapTotalOverflowFails(t *testing.T) {
	huge := int64(math.MaxInt64 / 10)
	_, err := summarizeWrapAttempts(wrapYear, "Grace",
		[]wrapAttempt{finishedAttempt("1", 1, huge), finishedAttempt("2", 1, huge)},
		map[string]wrapHardware{"1": {"H100", 8}, "2": {"H100", 8}}, wrapCoverage{})
	assert.ErrorIs(t, err, errWrapOverflow)
}

func TestAcceleratorTypePattern(t *testing.T) {
	assert.Equal(t, []string{"GPU_8xH100", "8", "H100"}, acceleratorTypePattern().FindStringSubmatch("GPU_8xH100"))
	assert.Nil(t, acceleratorTypePattern().FindStringSubmatch("GPU_H100"))
}

func TestCheckedArithmetic(t *testing.T) {
	_, ok := addInt64(math.MaxInt64, 1)
	assert.False(t, ok)
	_, ok = addInt64(math.MinInt64, -1)
	assert.False(t, ok)
	_, ok = mulInt64(math.MaxInt64/2+1, 2)
	assert.False(t, ok)
	got, ok := mulInt64(3, 4)
	assert.True(t, ok)
	assert.Equal(t, int64(12), got)
}
