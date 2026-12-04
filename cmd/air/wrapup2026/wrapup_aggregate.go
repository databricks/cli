package wrapup2026

import (
	"cmp"
	"errors"
	"maps"
	"math"
	"math/bits"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
)

// errWrapOverflow reports totals too large for an int64, which only malformed
// run data can produce; the wrap fails rather than show a wrapped figure.
var errWrapOverflow = errors.New("the runs' GPU usage is too large to summarize; MLflow may have reported invalid run times")

// acceleratorTypePattern splits an accelerator type such as GPU_8xH100 into its
// per-node count and GPU model; the SDK documents that the enum name encodes
// the per-node count.
var acceleratorTypePattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^GPU_(\d+)x([A-Za-z0-9]+)$`)
})

const (
	millisPerHour       = 3600 * 1000
	shortRunLimitMillis = 30 * 60 * 1000
)

// wrapAttempt is one task attempt of an AI Runtime run, from its MLflow run.
type wrapAttempt struct {
	// jobRunID groups a run's attempts; retries share it.
	jobRunID string
	runName  string
	// startMillis and endMillis are the MLflow run's start and end times. An
	// attempt that has not finished has no end time.
	startMillis int64
	endMillis   int64
	finished    bool
	succeeded   bool
}

// wrapHardware is a run's GPU model and total GPU count across all nodes.
type wrapHardware struct {
	model     string
	count     int64
	multiNode bool
}

// parseWrapHardware reads a run config's accelerator type and count. The count
// is the total across nodes (a GPU_8xH100 count of 16 is two nodes) and must
// be a whole number of nodes.
func parseWrapHardware(acceleratorType string, count int64) (wrapHardware, bool) {
	m := acceleratorTypePattern().FindStringSubmatch(acceleratorType)
	if m == nil {
		return wrapHardware{}, false
	}
	perNode, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || perNode <= 0 || count <= 0 || count%perNode != 0 {
		return wrapHardware{}, false
	}
	allowedShape := acceleratorType == "GPU_1xA10" || acceleratorType == "GPU_1xH100" ||
		acceleratorType == "GPU_8xH100" || acceleratorType == "GPU_8xB300"
	return wrapHardware{model: m[2], count: count, multiNode: allowedShape && count > perNode}, true
}

// attemptMillis is a finished attempt's duration, or false when it has none:
// it is still running, or its times are missing or out of order.
func attemptMillis(a wrapAttempt) (int64, bool) {
	if !a.finished || a.startMillis <= 0 || a.endMillis < a.startMillis {
		return 0, false
	}
	return a.endMillis - a.startMillis, true
}

// summarizeWrapAttempts builds the recap from the caller's attempts of AI
// Runtime runs started in year and the hardware known for some of those runs,
// keyed by job run id. Every run counts toward TotalRuns; only attempts with
// both a duration and known hardware count toward the GPU figures. cov carries
// the counts the source already knows, such as duplicates and hardware
// matches; the attempt counts are filled in here.
func summarizeWrapAttempts(year int, displayName string, attempts []wrapAttempt, hardware map[string]wrapHardware, cov wrapCoverage) (*wrapStats, error) {
	s := &wrapStats{Year: year, UserDisplayName: displayName, Coverage: cov}
	s.Coverage.TaskAttempts = int64(len(attempts))

	runMillis := map[string]int64{}
	runStart := map[string]int64{}
	runName := map[string]string{}
	incompleteDurations := map[string]bool{}
	latestAttempt := map[string]wrapAttempt{}
	gpuMillisByModel := map[string]int64{}
	type interval struct{ start, end, gpus int64 }
	var intervals []interval
	for _, a := range attempts {
		if latest, exists := latestAttempt[a.jobRunID]; !exists || a.startMillis > latest.startMillis || (a.startMillis == latest.startMillis && !a.succeeded) {
			latestAttempt[a.jobRunID] = a
		}
		if start, ok := runStart[a.jobRunID]; !ok || a.startMillis < start {
			runStart[a.jobRunID] = a.startMillis
			runName[a.jobRunID] = a.runName
		}
		millis, ok := attemptMillis(a)
		switch {
		case !a.finished:
			s.Coverage.InProgressAttempts++
		case !ok:
			s.Coverage.AttemptsWithoutDuration++
		}
		if !ok {
			incompleteDurations[a.jobRunID] = true
			continue
		}
		total, ok := addInt64(runMillis[a.jobRunID], millis)
		if !ok {
			return nil, errWrapOverflow
		}
		runMillis[a.jobRunID] = total

		hw, ok := hardware[a.jobRunID]
		if !ok {
			continue
		}
		gpuMillis, ok := mulInt64(millis, hw.count)
		if !ok {
			return nil, errWrapOverflow
		}
		if gpuMillisByModel[hw.model], ok = addInt64(gpuMillisByModel[hw.model], gpuMillis); !ok {
			return nil, errWrapOverflow
		}
		s.Coverage.MeasuredAttempts++
		intervals = append(intervals, interval{a.startMillis, a.endMillis, hw.count})
	}
	s.TotalRuns = int64(len(runStart))
	weeks := map[[2]int]bool{}
	for job, start := range runStart {
		if start > 0 {
			year, week := time.UnixMilli(start).UTC().ISOWeek()
			weeks[[2]int{year, week}] = true
		}
		if !incompleteDurations[job] && latestAttempt[job].succeeded && runMillis[job] > 0 && runMillis[job] < shortRunLimitMillis {
			s.ShortCompletedRuns++
		}
		if hw, ok := hardware[job]; ok && hw.multiNode {
			s.HasMultiNodeRun = true
		}
	}
	s.ActiveWeeks = len(weeks)

	if s.Coverage.MeasuredAttempts > 0 {
		var totalGPUMillis int64
		for _, millis := range gpuMillisByModel {
			var ok bool
			if totalGPUMillis, ok = addInt64(totalGPUMillis, millis); !ok {
				return nil, errWrapOverflow
			}
		}
		hours := float64(totalGPUMillis) / millisPerHour
		s.TotalGPUHours = &hours
		s.DistinctGPUTypes = len(gpuMillisByModel)
		if totalGPUMillis > 0 {
			favorite := slices.MinFunc(slices.Sorted(maps.Keys(gpuMillisByModel)), func(a, b string) int {
				return cmp.Or(cmp.Compare(gpuMillisByModel[b], gpuMillisByModel[a]), cmp.Compare(a, b))
			})
			s.FavoriteGPU = &favoriteGPU{
				GPUType:       favorite,
				GPUHoursShare: float64(gpuMillisByModel[favorite]) / float64(totalGPUMillis),
			}
		}
	}

	if len(runMillis) > 0 {
		longest := slices.MinFunc(slices.Sorted(maps.Keys(runMillis)), func(a, b string) int {
			return cmp.Or(cmp.Compare(runMillis[b], runMillis[a]), cmp.Compare(a, b))
		})
		if runMillis[longest] > 0 {
			s.LongestRun = &longestRun{Name: runName[longest], DurationSeconds: runMillis[longest] / 1000}
			if hw, ok := hardware[longest]; ok {
				s.LongestRun.GPUType, s.LongestRun.GPUCount = hw.model, hw.count
			}
		}
	}

	// Peak: the most GPUs held at once by the measured attempts' half-open
	// [start, end) intervals, so back-to-back attempts don't overlap.
	type event struct{ at, delta int64 }
	var events []event
	for _, iv := range intervals {
		if iv.end > iv.start {
			events = append(events, event{iv.start, iv.gpus}, event{iv.end, -iv.gpus})
		}
	}
	if len(events) > 0 {
		// At equal times the release (negative delta) sorts first.
		slices.SortFunc(events, func(x, y event) int { return cmp.Or(cmp.Compare(x.at, y.at), cmp.Compare(x.delta, y.delta)) })
		var held, peak int64
		for _, e := range events {
			var ok bool
			if held, ok = addInt64(held, e.delta); !ok {
				return nil, errWrapOverflow
			}
			peak = max(peak, held)
		}
		s.PeakConcurrent = &peak
	}

	s.BusiestMonth = busiestStartMonth(slices.Collect(maps.Values(runStart)))
	return s, nil
}

// busiestStartMonth is the UTC month in which the most runs started, the
// earlier month on a tie, or nil when no run has a start time.
func busiestStartMonth(startsMillis []int64) *busiestMonth {
	counts := map[int]int64{}
	for _, start := range startsMillis {
		if start > 0 {
			counts[int(time.UnixMilli(start).UTC().Month())]++
		}
	}
	if len(counts) == 0 {
		return nil
	}
	month := slices.MinFunc(slices.Sorted(maps.Keys(counts)), func(a, b int) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})
	return &busiestMonth{Month: month, Runs: counts[month]}
}

// addInt64 adds two int64s, reporting false on overflow.
func addInt64(a, b int64) (int64, bool) {
	sum := a + b
	if (b > 0 && sum < a) || (b < 0 && sum > a) {
		return 0, false
	}
	return sum, true
}

// mulInt64 multiplies two non-negative int64s, reporting false on overflow.
func mulInt64(a, b int64) (int64, bool) {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if a < 0 || b < 0 || hi != 0 || lo > math.MaxInt64 {
		return 0, false
	}
	return int64(lo), true
}
