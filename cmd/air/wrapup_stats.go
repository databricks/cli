package aircmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
)

// wrapYear is the year that `air wrap-up-2026` recaps.
const wrapYear = 2026

// aiTrainingWrapStatsPath is the hypothetical AiTrainingService endpoint that
// will serve a caller's yearly usage recap, e.g. GET ...?year=2026. Like
// aiTrainingWorkflowsPath it is called with a raw client.Do because the SDK does
// not model the AiTrainingService.
const aiTrainingWrapStatsPath = "/api/2.0/ai-training/wrap-stats"

// wrapStats is the yearly usage recap for the calling user. Its JSON shape is the
// proposed response of aiTrainingWrapStatsPath, so the --stats-file fixtures and
// the endpoint decode through the same type.
type wrapStats struct {
	Year            int    `json:"year"`
	UserDisplayName string `json:"user_display_name"`
	// TotalRuns counts the workloads the user submitted during the year.
	TotalRuns int64 `json:"total_runs"`
	// TotalGPUHours is the sum of GPU count x wall-clock hours across all runs.
	TotalGPUHours float64 `json:"total_gpu_hours"`
	// DistinctGPUTypes is how many accelerator types the user ran on.
	DistinctGPUTypes int          `json:"distinct_gpu_types"`
	FavoriteGPU      favoriteGPU  `json:"favorite_gpu"`
	LongestRun       longestRun   `json:"longest_run"`
	PeakConcurrent   int          `json:"peak_concurrent_gpus"`
	BusiestMonth     busiestMonth `json:"busiest_month"`
}

// favoriteGPU is the accelerator type with the most GPU hours.
type favoriteGPU struct {
	GPUType string `json:"gpu_type"`
	// GPUHoursShare is this type's fraction of TotalGPUHours, in [0, 1].
	GPUHoursShare float64 `json:"gpu_hours_share"`
}

// longestRun is the single workload with the longest wall-clock duration.
type longestRun struct {
	Name            string `json:"name"`
	DurationSeconds int64  `json:"duration_seconds"`
	GPUType         string `json:"gpu_type"`
	GPUCount        int    `json:"gpu_count"`
}

// busiestMonth is the calendar month (1-12) with the most submitted runs.
type busiestMonth struct {
	Month int   `json:"month"`
	Runs  int64 `json:"runs"`
}

// validate rejects stats the cards can't be drawn from, so a typo in a
// --stats-file fails with a pointer to the bad field instead of a garbled card.
func (s *wrapStats) validate() error {
	if s.Year != wrapYear {
		return fmt.Errorf("year: expected %d, got %d", wrapYear, s.Year)
	}
	if s.BusiestMonth.Month < 1 || s.BusiestMonth.Month > 12 {
		return fmt.Errorf("busiest_month.month: expected 1-12, got %d", s.BusiestMonth.Month)
	}
	if s.FavoriteGPU.GPUHoursShare < 0 || s.FavoriteGPU.GPUHoursShare > 1 {
		return fmt.Errorf("favorite_gpu.gpu_hours_share: expected a fraction in [0, 1], got %v", s.FavoriteGPU.GPUHoursShare)
	}
	return nil
}

// wrapStatsClient fetches a user's yearly recap.
type wrapStatsClient interface {
	GetWrapStats(ctx context.Context, year int) (*wrapStats, error)
}

// fixtureWrapStatsClient serves a hardcoded recap.
//
// TODO: replace with aiTrainingWrapStatsClient as the default once the
// AiTrainingService ships aiTrainingWrapStatsPath, in wrapStatsClientFor. Wrap-up
// mode already authenticates, so the client only needs the workspace client.
type fixtureWrapStatsClient struct{}

func (fixtureWrapStatsClient) GetWrapStats(_ context.Context, year int) (*wrapStats, error) {
	stats := defaultWrapStatsFixture
	stats.Year = year
	return &stats, nil
}

// defaultWrapStatsFixture is the recap fixtureWrapStatsClient serves, shaped
// like a real response for a heavy user.
var defaultWrapStatsFixture = wrapStats{
	Year:             wrapYear,
	UserDisplayName:  "Ada Lovelace",
	TotalRuns:        1284,
	TotalGPUHours:    18432.5,
	DistinctGPUTypes: 3,
	FavoriteGPU:      favoriteGPU{GPUType: "H100", GPUHoursShare: 0.62},
	LongestRun: longestRun{
		Name:            "llama-70b-sft-final",
		DurationSeconds: 37*3600 + 12*60,
		GPUType:         "H100",
		GPUCount:        64,
	},
	PeakConcurrent: 256,
	BusiestMonth:   busiestMonth{Month: 3, Runs: 212},
}

// fileWrapStatsClient loads a recap from a JSON file shaped like the endpoint
// response. It backs the hidden --stats-file dev flag, which lets demos switch
// personas without code changes.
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

// aiTrainingWrapStatsClient calls aiTrainingWrapStatsPath. It is not wired in
// yet: the endpoint does not exist, so the request and response contract here
// is a proposal.
type aiTrainingWrapStatsClient struct {
	w *databricks.WorkspaceClient
}

func (c aiTrainingWrapStatsClient) GetWrapStats(ctx context.Context, year int) (*wrapStats, error) {
	apiClient, err := client.New(c.w.Config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}
	query := map[string]any{"year": strconv.Itoa(year)}
	var stats wrapStats
	err = apiClient.Do(ctx, http.MethodGet, aiTrainingWrapStatsPath, auth.WorkspaceIDHeaders(c.w.Config), nil, query, &stats)
	if err != nil {
		return nil, fmt.Errorf("failed to get %d wrap stats: %w", year, err)
	}
	return &stats, nil
}
