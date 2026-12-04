package wrapup2026

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// wrapYear is the year that `air run --wrap-up-2026` recaps.
const wrapYear = 2026

// wrapStats is the yearly usage recap the cards are drawn from. The optional
// stats are nil when the recap has no data for them, and their cards are left
// out rather than drawn from a made-up value. The --wrap-stats-file fixtures
// decode straight into this type.
type wrapStats struct {
	Year            int    `json:"year"`
	UserDisplayName string `json:"user_display_name"`
	// TotalRuns counts the AI Runtime runs started during the year, in any state.
	TotalRuns int64 `json:"total_runs"`
	// ActiveWeeks counts UTC calendar weeks containing at least one run's first attempt.
	ActiveWeeks int `json:"active_weeks,omitempty"`
	// ShortCompletedRuns counts successful runs with under 30 minutes across all attempts.
	ShortCompletedRuns int64 `json:"short_completed_runs,omitempty"`
	HasMultiNodeRun    bool  `json:"has_multi_node_run,omitempty"`
	// TotalGPUHours estimates GPU time from run duration and the GPU count, for
	// the runs both are known for; it is not a billing figure. It is nil when no
	// run could be measured, which is not the same as zero GPU hours.
	TotalGPUHours    *float64      `json:"total_gpu_hours,omitempty"`
	DistinctGPUTypes int           `json:"distinct_gpu_types"`
	FavoriteGPU      *favoriteGPU  `json:"favorite_gpu,omitempty"`
	LongestRun       *longestRun   `json:"longest_run,omitempty"`
	PeakConcurrent   *int64        `json:"peak_concurrent_gpus,omitempty"`
	BusiestMonth     *busiestMonth `json:"busiest_month,omitempty"`
	Coverage         wrapCoverage  `json:"coverage"`
}

// favoriteGPU is the GPU type with the most GPU hours.
type favoriteGPU struct {
	GPUType string `json:"gpu_type"`
	// GPUHoursShare is this type's fraction of TotalGPUHours, in [0, 1].
	GPUHoursShare float64 `json:"gpu_hours_share"`
}

// longestRun is the run with the longest total duration. Its GPU type and count
// are empty when its hardware is unknown.
type longestRun struct {
	Name            string `json:"name"`
	DurationSeconds int64  `json:"duration_seconds"`
	GPUType         string `json:"gpu_type,omitempty"`
	GPUCount        int64  `json:"gpu_count,omitempty"`
}

// busiestMonth is the calendar month (1-12) with the most runs started.
type busiestMonth struct {
	Month int   `json:"month"`
	Runs  int64 `json:"runs"`
}

// wrapCoverage says which data the figures rest on. Runs are job runs; a run
// has one task attempt per try, retries included.
type wrapCoverage struct {
	// DataSource names where the stats came from, "mlflow" for the default
	// source; it is empty for a --wrap-stats-file fixture.
	DataSource string `json:"data_source,omitempty"`
	// TaskAttempts counts the task attempts of TotalRuns, one per MLflow run
	// after duplicates are dropped.
	TaskAttempts int64 `json:"task_attempts"`
	// MeasuredAttempts counts the attempts in the GPU figures: both their
	// duration and their run's hardware are known.
	MeasuredAttempts int64 `json:"measured_attempts"`
	// InProgressAttempts have not finished, so they have no duration yet.
	InProgressAttempts int64 `json:"in_progress_attempts"`
	// AttemptsWithoutDuration finished but have no usable end time.
	AttemptsWithoutDuration int64 `json:"attempts_without_duration"`
	// DuplicateRecords counts MLflow runs dropped because another MLflow run
	// records the same task attempt.
	DuplicateRecords int64 `json:"duplicate_records"`
	// RecordsWithoutRunIDs counts the user's MLflow runs in AI Runtime
	// experiments that carry no job and task run ids, such as runs the
	// training code started itself. They are not AI Runtime runs here.
	RecordsWithoutRunIDs int64 `json:"records_without_run_ids"`
	// RunsWithInferredHardware got their GPU type and count from the run
	// config saved just before they started; see ConfigMatchWindowSeconds.
	RunsWithInferredHardware int64 `json:"runs_with_inferred_hardware"`
	// RunsWithoutHardware have no saved run config in the match window.
	RunsWithoutHardware int64 `json:"runs_without_hardware"`
	// RunsWithAmbiguousHardware have more than one latest matching config,
	// with different hardware.
	RunsWithAmbiguousHardware int64 `json:"runs_with_ambiguous_hardware"`
	// RunsWithInvalidHardware have a matching config whose GPU type or count
	// is missing or unrecognized.
	RunsWithInvalidHardware int64 `json:"runs_with_invalid_hardware"`
	// ConfigMatchWindowSeconds is how long before a run's first attempt its
	// config may have been saved and still count as that run's config.
	ConfigMatchWindowSeconds int `json:"config_match_window_seconds,omitempty"`
}

// validate rejects stats the cards can't be drawn from, so a typo in a
// --wrap-stats-file or a malformed response fails with a pointer to the bad
// field instead of a garbled card.
func (s *wrapStats) validate() error {
	if s.Year != wrapYear {
		return fmt.Errorf("year: expected %d, got %d", wrapYear, s.Year)
	}
	if s.TotalRuns < 0 || (s.TotalGPUHours != nil && *s.TotalGPUHours < 0) || s.DistinctGPUTypes < 0 {
		return errors.New("total_runs, total_gpu_hours and distinct_gpu_types must not be negative")
	}
	if s.ActiveWeeks < 0 || s.ShortCompletedRuns < 0 {
		return errors.New("active_weeks and short_completed_runs must not be negative")
	}
	if m := s.BusiestMonth; m != nil && (m.Month < 1 || m.Month > 12) {
		return fmt.Errorf("busiest_month.month: expected 1-12, got %d", m.Month)
	}
	if g := s.FavoriteGPU; g != nil && (g.GPUHoursShare < 0 || g.GPUHoursShare > 1) {
		return fmt.Errorf("favorite_gpu.gpu_hours_share: expected a fraction in [0, 1], got %v", g.GPUHoursShare)
	}
	return nil
}

// wrapStatsClient fetches a user's yearly recap.
type wrapStatsClient interface {
	GetWrapStats(ctx context.Context, year int) (*wrapStats, error)
}

// fileWrapStatsClient loads a recap from a JSON file shaped like wrapStats. It
// backs the hidden --wrap-stats-file dev flag, which lets demos switch personas
// without a workspace full of runs.
type fileWrapStatsClient struct {
	path string
}

func (c fileWrapStatsClient) GetWrapStats(context.Context, int) (*wrapStats, error) {
	data, err := os.ReadFile(c.path)
	if err != nil {
		return nil, fmt.Errorf("failed to read stats file: %w", err)
	}
	var stats wrapStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return nil, fmt.Errorf("failed to parse stats file %s: %w", c.path, err)
	}
	return &stats, nil
}
