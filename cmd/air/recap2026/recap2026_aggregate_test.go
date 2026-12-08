package recap2026

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// finishedAttempt is a finished attempt of job run job that ran for millis.
func finishedAttempt(job string, start, millis int64) recapAttempt {
	return recapAttempt{jobRunID: job, runName: "run-" + job, startMillis: start, endMillis: start + millis, finished: true, succeeded: true}
}

func summarize(t *testing.T, attempts []recapAttempt, hardware map[string]recapHardware) *recapStats {
	t.Helper()
	s, err := summarizeRecapAttempts(recapYear, "Grace", attempts, hardware, recapCoverage{})
	require.NoError(t, err)
	return s
}

func TestParseRecapHardwareCountIsTheTotal(t *testing.T) {
	tests := []struct {
		accelType string
		count     int64
		want      recapHardware
		ok        bool
	}{
		{
			accelType: "GPU_8xH100",
			count:     8,
			want:      recapHardware{model: "H100", count: 8},
			ok:        true,
		},
		{
			accelType: "GPU_8xH100",
			count:     16,
			want:      recapHardware{model: "H100", count: 16, multiNode: true},
			ok:        true,
		},
		{
			accelType: "GPU_1xA10",
			count:     1,
			want:      recapHardware{model: "A10", count: 1},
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
		got, ok := parseRecapHardware(tc.accelType, tc.count)
		assert.Equal(t, tc.ok, ok, "%s x %d", tc.accelType, tc.count)
		assert.Equal(t, tc.want, got, "%s x %d", tc.accelType, tc.count)
	}
}

func TestRecapGPUHoursAreDurationTimesTheTotalCount(t *testing.T) {
	s := summarize(t,
		[]recapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("2", march2, hourMillis), finishedAttempt("3", march2, hourMillis)},
		map[string]recapHardware{"1": {model: "H100", count: 8}, "2": {model: "H100", count: 16}, "3": {model: "A10", count: 1}})
	assert.InDelta(t, 25.0, *s.TotalGPUHours, 1e-9)
	assert.Equal(t, 2, s.DistinctGPUTypes)
	assert.Equal(t, "H100", s.FavoriteGPU.GPUType)
	assert.InDelta(t, 24.0/25.0, s.FavoriteGPU.GPUHoursShare, 1e-9)
	assert.Equal(t, int64(3), s.Coverage.MeasuredAttempts)
}

func TestRecapRetriesAreOneRun(t *testing.T) {
	s := summarize(t,
		[]recapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("1", march2+2*hourMillis, hourMillis)},
		map[string]recapHardware{"1": {model: "H100", count: 8}})
	assert.Equal(t, int64(1), s.TotalRuns)
	assert.Equal(t, int64(2), s.Coverage.TaskAttempts)
	assert.InDelta(t, 16.0, *s.TotalGPUHours, 1e-9)
	assert.Equal(t, &longestRun{Name: "run-1", DurationSeconds: 2 * 3600, GPUType: "H100", GPUCount: 8}, s.LongestRun)
}

func TestRecapInProgressAndBrokenAttemptsHaveNoDuration(t *testing.T) {
	running := recapAttempt{jobRunID: "1", startMillis: march2}
	noEnd := recapAttempt{jobRunID: "2", startMillis: march2, finished: true}
	backwards := recapAttempt{jobRunID: "3", startMillis: march2, endMillis: march2 - 1, finished: true}
	s := summarize(t, []recapAttempt{running, noEnd, backwards}, map[string]recapHardware{"1": {model: "A10", count: 1}, "2": {model: "A10", count: 1}, "3": {model: "A10", count: 1}})
	assert.Equal(t, int64(3), s.TotalRuns)
	assert.Equal(t, int64(1), s.Coverage.InProgressAttempts)
	assert.Equal(t, int64(2), s.Coverage.AttemptsWithoutDuration)
	assert.Zero(t, s.Coverage.MeasuredAttempts)
	assert.Nil(t, s.TotalGPUHours, "no attempt could be measured, which is not zero GPU hours")
	assert.Nil(t, s.LongestRun)
	assert.Nil(t, s.PeakConcurrent)
}

func TestRecapUnknownHardwareKeepsTheRunButNotItsGPUHours(t *testing.T) {
	s := summarize(t,
		[]recapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("2", march2, 3*hourMillis)},
		map[string]recapHardware{"1": {model: "A10", count: 1}})
	assert.Equal(t, int64(2), s.TotalRuns)
	assert.InDelta(t, 1.0, *s.TotalGPUHours, 1e-9)
	assert.Equal(t, &longestRun{Name: "run-2", DurationSeconds: 3 * 3600}, s.LongestRun, "no hardware is shown for the longest run")
}

func TestRecapMeasuredZeroIsZeroGPUHours(t *testing.T) {
	s := summarize(t, []recapAttempt{finishedAttempt("1", march2, 0)}, map[string]recapHardware{"1": {model: "A10", count: 1}})
	require.NotNil(t, s.TotalGPUHours)
	assert.Zero(t, *s.TotalGPUHours)
	assert.Nil(t, s.FavoriteGPU)
	assert.Nil(t, s.LongestRun)
}

func TestRecapPeakConcurrentGPUs(t *testing.T) {
	tests := []struct {
		name     string
		attempts []recapAttempt
		want     int64
	}{
		{
			name:     "overlapping attempts add up",
			attempts: []recapAttempt{finishedAttempt("1", march2, 2*hourMillis), finishedAttempt("2", march2+hourMillis, 2*hourMillis)},
			want:     24,
		},
		{
			name:     "back-to-back attempts don't overlap",
			attempts: []recapAttempt{finishedAttempt("1", march2, hourMillis), finishedAttempt("2", march2+hourMillis, hourMillis)},
			want:     16,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := summarize(t, tc.attempts, map[string]recapHardware{"1": {model: "H100", count: 8}, "2": {model: "H100", count: 16}})
			require.NotNil(t, s.PeakConcurrent)
			assert.Equal(t, tc.want, *s.PeakConcurrent)
		})
	}
}

func TestRecapBusiestMonthCountsRunsByTheirFirstStart(t *testing.T) {
	s := summarize(t, []recapAttempt{
		finishedAttempt("1", march2, hourMillis),
		finishedAttempt("2", july1, hourMillis),
		finishedAttempt("2", july1+hourMillis, hourMillis),
		{jobRunID: "3", startMillis: july1},
	}, nil)
	assert.Equal(t, &busiestMonth{Month: 7, Runs: 2}, s.BusiestMonth)
}

func TestRecapBusiestMonthTieGoesToTheEarlierMonth(t *testing.T) {
	s := summarize(t, []recapAttempt{finishedAttempt("1", july1, hourMillis), finishedAttempt("2", march2, hourMillis)}, nil)
	assert.Equal(t, &busiestMonth{Month: 3, Runs: 1}, s.BusiestMonth)
}

func TestRecapNoAttempts(t *testing.T) {
	s := summarize(t, nil, nil)
	assert.Equal(t, &recapStats{Year: recapYear, UserDisplayName: "Grace"}, s)
}

func TestRecapTotalOverflowFails(t *testing.T) {
	huge := int64(math.MaxInt64 / 10)
	_, err := summarizeRecapAttempts(recapYear, "Grace",
		[]recapAttempt{finishedAttempt("1", 1, huge), finishedAttempt("2", 1, huge)},
		map[string]recapHardware{"1": {model: "H100", count: 8}, "2": {model: "H100", count: 8}}, recapCoverage{})
	assert.ErrorIs(t, err, errRecapOverflow)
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

func TestRecapActiveWeeksUsesFirstStartAndISOYear(t *testing.T) {
	at := func(s string) int64 {
		tm, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return tm.UnixMilli()
	}
	s := summarize(t, []recapAttempt{
		finishedAttempt("a", at("2026-01-01T00:00:00Z"), 1),
		finishedAttempt("a", at("2026-01-12T00:00:00Z"), 1),
		finishedAttempt("b", at("2026-01-04T23:59:59Z"), 1),
		finishedAttempt("c", at("2026-01-05T00:00:00Z"), 1),
		finishedAttempt("d", at("2026-12-31T23:00:00Z"), 1),
		{jobRunID: "unknown"},
	}, nil)
	assert.Equal(t, 3, s.ActiveWeeks)
}

func TestRecapShortCompletedRuns(t *testing.T) {
	failed := finishedAttempt("retry", march2, 10*60_000)
	failed.succeeded = false
	failedOnly := finishedAttempt("failed", march2, 1)
	failedOnly.succeeded = false
	laterFailed := finishedAttempt("later-failed", march2+1000, 1)
	laterFailed.succeeded = false
	s := summarize(t, []recapAttempt{
		finishedAttempt("short", march2, 30*60_000-1),
		finishedAttempt("boundary", march2, 30*60_000),
		finishedAttempt("zero", march2, 0),
		failed, finishedAttempt("retry", march2+20*60_000, 19*60_000),
		finishedAttempt("long-retry", march2, 15*60_000), finishedAttempt("long-retry", march2+20*60_000, 15*60_000),
		failedOnly,
		finishedAttempt("later-failed", march2, 1), laterFailed,
		finishedAttempt("active", march2, 1),
		{jobRunID: "active", startMillis: march2 + 1000},
		{jobRunID: "missing", startMillis: march2, finished: true},
		finishedAttempt("missing", march2+1000, 1),
	}, nil)
	assert.Equal(t, int64(2), s.ShortCompletedRuns)
}
