package recap2026

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"go.yaml.in/yaml/v4"
	"golang.org/x/sync/errgroup"
)

const (
	mlflowSearchExperimentsPath = "/api/2.0/mlflow/experiments/search"
	mlflowSearchRunsPath        = "/api/2.0/mlflow/runs/search"

	// recapDataSourceMLflow is recapCoverage.DataSource for the default source.
	recapDataSourceMLflow = "mlflow"

	// recapConfigMatchWindow is how long before a run's first attempt its saved
	// run config may have been written and still count as that run's config.
	// Nearby submissions can overlap this window; see inferRecapHardware.
	// A long Jobs queue before the MLflow run is created can leave no match.
	recapConfigMatchWindow = 60 * time.Second

	// recapExperimentsPerRunSearch is how many experiment ids one runs/search
	// request names.
	recapExperimentsPerRunSearch = 50
	recapSearchPageSize          = 1000
	// recapConfigConcurrency bounds the parallel workspace reads of saved run
	// configs.
	recapConfigConcurrency = 8

	// Tags the AI Runtime service stamps: airShowLogsTag on every experiment an
	// AI Runtime run uses, the job and task run ids on every AI Runtime MLflow
	// run. mlflowUserTag and mlflowOwnerIDTag are set by MLflow itself.
	airShowLogsTag       = "air-show-logs"
	mlflowJobRunIDTag    = "mlflow.databricks.jobRunID"
	mlflowTaskRunIDTag   = "mlflow.databricks.taskRunID"
	mlflowParentRunIDTag = "mlflow.parentRunId"
	mlflowUserTag        = "mlflow.user"
	mlflowOwnerIDTag     = "mlflow.ownerId"

	// recapRunConfigName is the run config the CLI saves next to each launch;
	// see airio.TrainingConfigName and cliLaunchDir.
	recapRunConfigName = airio.TrainingConfigName
)

// mlflowRecapStatsClient builds the recap from the signed-in user's MLflow runs.
// Every AI Runtime attempt has its own MLflow run, kept for as long as the
// experiment is, so the recap covers the whole year rather than the Jobs run
// history. MLflow records no hardware, so each run's GPU type and count come
// from the run config the CLI saved when submitting it (inferRecapHardware).
//
// Both searches are paged with a raw client rather than the SDK iterators,
// which follow page tokens without checking that they advance: a repeated
// token must fail the recap, not loop or end it early.
type mlflowRecapStatsClient struct {
	w        *databricks.WorkspaceClient
	progress recapProgress
}

func (c mlflowRecapStatsClient) GetRecapStats(ctx context.Context, year int) (*recapStats, error) {
	c.progress.stage("Finding your AI Runtime experiments in MLflow")
	me, err := c.w.CurrentUser.Me(ctx, iam.MeRequest{})
	if err != nil {
		return nil, fmt.Errorf("failed to resolve current user: %w", err)
	}
	apiClient, err := client.New(c.w.Config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}
	headers := auth.WorkspaceIDHeaders(c.w.Config)

	experiments, err := searchOwnedAirExperiments(ctx, apiClient, headers, me.Id)
	if err != nil {
		return nil, fmt.Errorf("failed to list your MLflow experiments: %w", err)
	}
	yearStart := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	nextYearStart := time.Date(year+1, time.January, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	if len(experiments) > 0 {
		c.progress.stage(fmt.Sprintf("Reading your %d runs", year))
	}
	runs, err := searchRunsStartedBetween(ctx, apiClient, headers, slices.Sorted(maps.Keys(experiments)), yearStart, nextYearStart)
	if err != nil {
		return nil, fmt.Errorf("failed to list your %d MLflow runs: %w", year, err)
	}

	cov := recapCoverage{DataSource: recapDataSourceMLflow, ConfigMatchWindowSeconds: int(recapConfigMatchWindow / time.Second)}
	attempts, runExperiment := recapAttemptsFromRuns(runs, me.UserName, yearStart, nextYearStart, &cov)

	if len(attempts) > 0 {
		c.progress.stage(recapConfigStage)
	}
	home, err := airio.UserWorkspaceDir(ctx, c.w)
	if err != nil {
		return nil, err
	}
	matcher := &recapConfigMatcher{w: c.w, root: path.Join(home, ".air", "cli_launch"), userName: me.UserName, progress: c.progress}
	hardware, err := matcher.inferRecapHardware(ctx, attempts, runExperiment, experiments, &cov)
	if err != nil {
		return nil, fmt.Errorf("failed to read your saved run configs: %w", err)
	}

	displayName := me.DisplayName
	if displayName == "" {
		displayName = me.UserName
	}
	return summarizeRecapAttempts(year, displayName, attempts, hardware, cov)
}

// searchOwnedAirExperiments returns the AI Runtime experiments the user owns,
// keyed by id. Ownership is the server-managed mlflow.ownerId tag, matched in
// the search filter and checked again on each result. Deleted experiments are
// included while MLflow keeps them, since their runs still happened.
func searchOwnedAirExperiments(ctx context.Context, apiClient *client.DatabricksClient, headers map[string]string, userID string) (map[string]ml.Experiment, error) {
	if userID == "" || strings.ContainsAny(userID, `'\`) {
		return nil, fmt.Errorf("unexpected user id %q", userID)
	}
	body := map[string]any{
		"filter":      fmt.Sprintf("tags.`%s` = '%s'", mlflowOwnerIDTag, userID),
		"max_results": recapSearchPageSize,
		"view_type":   string(ml.ViewTypeAll),
	}
	experiments := map[string]ml.Experiment{}
	err := pageMLflowSearch(ctx, apiClient, headers, mlflowSearchExperimentsPath, body, func(resp *ml.SearchExperimentsResponse) string {
		for _, e := range resp.Experiments {
			if experimentTag(e, mlflowOwnerIDTag) == userID && experimentTag(e, airShowLogsTag) == "true" {
				experiments[e.ExperimentId] = e
			}
		}
		return resp.NextPageToken
	})
	return experiments, err
}

// searchRunsStartedBetween returns every MLflow run in the experiments that
// started in [from, to), deleted runs included while MLflow keeps them.
func searchRunsStartedBetween(ctx context.Context, apiClient *client.DatabricksClient, headers map[string]string, experimentIDs []string, from, to int64) ([]ml.Run, error) {
	var runs []ml.Run
	for batch := range slices.Chunk(experimentIDs, recapExperimentsPerRunSearch) {
		body := map[string]any{
			"experiment_ids": batch,
			"filter":         fmt.Sprintf("attributes.start_time >= %d AND attributes.start_time < %d", from, to),
			"max_results":    recapSearchPageSize,
			"run_view_type":  string(ml.ViewTypeAll),
		}
		err := pageMLflowSearch(ctx, apiClient, headers, mlflowSearchRunsPath, body, func(resp *ml.SearchRunsResponse) string {
			runs = append(runs, resp.Runs...)
			return resp.NextPageToken
		})
		if err != nil {
			return nil, err
		}
	}
	return runs, nil
}

// pageMLflowSearch posts body to an MLflow search endpoint until a page has
// no next token. collect consumes a page and returns its next page token.
func pageMLflowSearch[R any](ctx context.Context, apiClient *client.DatabricksClient, headers map[string]string, apiPath string, body map[string]any, collect func(*R) string) error {
	seenTokens := map[string]bool{}
	for {
		var resp R
		if err := apiClient.Do(ctx, http.MethodPost, apiPath, headers, nil, body, &resp); err != nil {
			return err
		}
		token := collect(&resp)
		if token == "" {
			return nil
		}
		if seenTokens[token] {
			return fmt.Errorf("%s returned a page token it already returned, so the search can't be completed", apiPath)
		}
		seenTokens[token] = true
		body["page_token"] = token
	}
}

func experimentTag(e ml.Experiment, key string) string {
	for _, t := range e.Tags {
		if t.Key == key {
			return t.Value
		}
	}
	return ""
}

func runTag(r ml.Run, key string) string {
	if r.Data == nil {
		return ""
	}
	for _, t := range r.Data.Tags {
		if t.Key == key {
			return t.Value
		}
	}
	return ""
}

// recapAttemptsFromRuns keeps the user's AI Runtime MLflow runs that started in
// [from, to), one per task attempt, and returns them with each job run's
// experiment id.
//
// A run counts when the user started it (MLflow's mlflow.user tag, or the
// run's user_id when set), it carries the job and task run ids the AI Runtime
// service stamps, and it isn't nested under another run. The service can
// record one attempt in more than one MLflow run, such as an orphan left
// RUNNING after a redelivered start; the record kept is the one that finished
// with an end time, then the latest end, then the latest start, then the
// highest run id, so the choice is deterministic.
func recapAttemptsFromRuns(runs []ml.Run, userName string, from, to int64, cov *recapCoverage) ([]recapAttempt, map[string]string) {
	byTask := map[string][]ml.Run{}
	for _, r := range runs {
		info := r.Info
		if info == nil || info.StartTime < from || info.StartTime >= to {
			continue
		}
		if !strings.EqualFold(runTag(r, mlflowUserTag), userName) && !strings.EqualFold(info.UserId, userName) {
			continue
		}
		task, job := runTag(r, mlflowTaskRunIDTag), runTag(r, mlflowJobRunIDTag)
		if task == "" || job == "" || runTag(r, mlflowParentRunIDTag) != "" {
			cov.RecordsWithoutRunIDs++
			continue
		}
		byTask[task] = append(byTask[task], r)
	}

	attempts := make([]recapAttempt, 0, len(byTask))
	runExperiment := map[string]string{}
	for _, task := range slices.Sorted(maps.Keys(byTask)) {
		records := byTask[task]
		cov.DuplicateRecords += int64(len(records) - 1)
		r := slices.MaxFunc(records, compareAttemptRecords)
		job := runTag(r, mlflowJobRunIDTag)
		attempts = append(attempts, recapAttempt{
			jobRunID:    job,
			runName:     r.Info.RunName,
			startMillis: r.Info.StartTime,
			endMillis:   r.Info.EndTime,
			finished:    runFinished(r.Info.Status),
			succeeded:   r.Info.Status == ml.RunInfoStatusFinished,
		})
		if _, ok := runExperiment[job]; !ok {
			runExperiment[job] = r.Info.ExperimentId
		}
	}
	return attempts, runExperiment
}

func runFinished(s ml.RunInfoStatus) bool {
	return s == ml.RunInfoStatusFinished || s == ml.RunInfoStatusFailed || s == ml.RunInfoStatusKilled
}

// compareAttemptRecords orders two MLflow records of one task attempt; the
// greater one is kept.
func compareAttemptRecords(a, b ml.Run) int {
	return cmp.Or(
		cmpBool(recordComplete(a), recordComplete(b)),
		cmp.Compare(a.Info.EndTime, b.Info.EndTime),
		cmp.Compare(a.Info.StartTime, b.Info.StartTime),
		cmp.Compare(a.Info.RunId, b.Info.RunId),
	)
}

// recordComplete reports whether an MLflow record finished with an end time.
func recordComplete(r ml.Run) bool {
	return runFinished(r.Info.Status) && r.Info.EndTime > 0
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}

// recapRunConfig is the part of a saved run config the recap reads. The CLI
// saves the config after applying --override flags, so it is what ran.
type recapRunConfig struct {
	ExperimentName            string `yaml:"experiment_name"`
	MLflowExperimentDirectory string `yaml:"mlflow_experiment_directory"`
	Compute                   struct {
		AcceleratorType string `yaml:"accelerator_type"`
		NumAccelerators int64  `yaml:"num_accelerators"`
	} `yaml:"compute"`
}

// savedRunConfig is one saved run config: its workspace path and when it was
// created.
type savedRunConfig struct {
	path      string
	createdAt int64
}

const recapConfigStage = "Estimating GPU hours from saved workspace configs"

// recapConfigMatcher finds each run's saved run config under root, the user's
// cli_launch directory, laid out as <root>/<experiment>/<run>_<id>/.
type recapConfigMatcher struct {
	progress recapProgress
	w        *databricks.WorkspaceClient
	root     string
	userName string

	mu      sync.Mutex
	configs map[string]*recapRunConfig // by path; nil when unreadable
}

// inferRecapHardware returns the GPU type and count of each job run whose
// saved run config it can match, keyed by job run id, and counts the rest in
// cov.
//
// MLflow does not link a run to its config, so the match is by time: the
// candidates belong to the same experiment and were created at most
// recapConfigMatchWindow before the run's first attempt started. All candidates
// must agree on hardware because nearby submissions can start out of order.
func (m *recapConfigMatcher) inferRecapHardware(ctx context.Context, attempts []recapAttempt, runExperiment map[string]string, experiments map[string]ml.Experiment, cov *recapCoverage) (map[string]recapHardware, error) {
	firstStart := map[string]int64{}
	for _, a := range attempts {
		if start, ok := firstStart[a.jobRunID]; !ok || a.startMillis < start {
			firstStart[a.jobRunID] = a.startMillis
		}
	}

	experimentNames := make([]string, 0, len(runExperiment))
	for _, id := range runExperiment {
		if name := experimentBaseName(experiments[id].Name); name != "" {
			experimentNames = append(experimentNames, name)
		}
	}
	slices.Sort(experimentNames)
	byExperiment, err := m.listSavedConfigs(ctx, slices.Compact(experimentNames))
	if err != nil {
		return nil, err
	}

	// Each run's candidates: configs created in the window before its start.
	window := recapConfigMatchWindow.Milliseconds()
	candidates := map[string][]savedRunConfig{}
	for job, start := range firstStart {
		for _, c := range byExperiment[experimentBaseName(experiments[runExperiment[job]].Name)] {
			if c.createdAt <= start && start-c.createdAt <= window {
				candidates[job] = append(candidates[job], c)
			}
		}
	}

	paths := map[string]bool{}
	for _, cs := range candidates {
		for _, c := range cs {
			paths[c.path] = true
		}
	}
	m.configs = map[string]*recapRunConfig{}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(recapConfigConcurrency)
	completed := 0
	var mu sync.Mutex
	m.progress.count(recapConfigStage+": configs read", completed, len(paths))
	for _, configPath := range slices.Sorted(maps.Keys(paths)) {
		g.Go(func() error {
			if err := m.readConfig(gctx, configPath); err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			completed++
			m.progress.count(recapConfigStage+": configs read", completed, len(paths))
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	hardware := map[string]recapHardware{}
	for _, job := range slices.Sorted(maps.Keys(firstStart)) {
		experimentPath := normalizeWorkspacePath(experiments[runExperiment[job]].Name)
		var matching []*recapRunConfig
		for _, c := range candidates[job] {
			cfg := m.configs[c.path]
			if cfg != nil && m.configExperimentPath(cfg) != experimentPath {
				continue
			}
			matching = append(matching, cfg)
		}
		if len(matching) == 0 {
			cov.RunsWithoutHardware++
			continue
		}
		hw, status := matchingHardware(matching)
		switch status {
		case hardwareInferred:
			hardware[job] = hw
			cov.RunsWithInferredHardware++
		case hardwareAmbiguous:
			cov.RunsWithAmbiguousHardware++
		case hardwareInvalid:
			cov.RunsWithInvalidHardware++
		}
	}
	return hardware, nil
}

type hardwareStatus int

const (
	hardwareInferred hardwareStatus = iota
	hardwareAmbiguous
	hardwareInvalid
)

// matchingHardware requires candidates to agree on GPU model and count.
// Multi-node credit requires every candidate to establish multiple nodes.
func matchingHardware(configs []*recapRunConfig) (recapHardware, hardwareStatus) {
	var result recapHardware
	ambiguous := false
	for i, cfg := range configs {
		if cfg == nil {
			return recapHardware{}, hardwareInvalid
		}
		hw, ok := parseRecapHardware(cfg.Compute.AcceleratorType, cfg.Compute.NumAccelerators)
		if !ok {
			return recapHardware{}, hardwareInvalid
		}
		if i == 0 {
			result = hw
		} else {
			ambiguous = ambiguous || result.model != hw.model || result.count != hw.count
			result.multiNode = result.multiNode && hw.multiNode
		}
	}
	if ambiguous {
		return recapHardware{}, hardwareAmbiguous
	}
	return result, hardwareInferred
}

// configExperimentPath is the MLflow experiment a saved config ran in, built
// the way the AI Runtime service names it: <mlflow_experiment_directory>/<name>,
// or the user's /Users home when no directory is set.
func (m *recapConfigMatcher) configExperimentPath(cfg *recapRunConfig) string {
	dir := cfg.MLflowExperimentDirectory
	if dir == "" {
		dir = path.Join("/Users", m.userName)
	}
	return normalizeWorkspacePath(path.Join(dir, cfg.ExperimentName))
}

// normalizeWorkspacePath drops the /Workspace prefix MLflow strips from
// experiment names, so paths compare equal however they were written.
func normalizeWorkspacePath(p string) string {
	p = path.Clean(p)
	if rest, ok := strings.CutPrefix(p, "/Workspace/"); ok {
		return "/" + rest
	}
	return p
}

// experimentBaseName is the experiment directory name the CLI saves configs
// under, or "" when the name can't safely be one.
func experimentBaseName(experimentName string) string {
	name := path.Base(path.Clean(experimentName))
	if name == "." || name == ".." || name == "/" || strings.Contains(name, `\`) {
		return ""
	}
	return name
}

// listSavedConfigs lists experiment folders first, then their launch folders.
// Separate phases keep workspace calls bounded even for a single large experiment.
func (m *recapConfigMatcher) listSavedConfigs(ctx context.Context, experiments []string) (map[string][]savedRunConfig, error) {
	runDirs := map[string]string{}
	var mu sync.Mutex
	listed := 0
	m.progress.count(recapConfigStage+": experiments checked", listed, len(experiments))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(recapConfigConcurrency)
	for _, experiment := range experiments {
		g.Go(func() error {
			objects, err := m.listChildren(gctx, path.Join(m.root, experiment))
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			for _, d := range objects {
				if d.ObjectType == workspace.ObjectTypeDirectory {
					runDirs[d.Path] = experiment
				}
			}
			listed++
			m.progress.count(recapConfigStage+": experiments checked", listed, len(experiments))
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	configs := map[string][]savedRunConfig{}
	g, gctx = errgroup.WithContext(ctx)
	g.SetLimit(recapConfigConcurrency)
	checked := 0
	m.progress.count(recapConfigStage+": launch directories checked", checked, len(runDirs))
	for _, dir := range slices.Sorted(maps.Keys(runDirs)) {
		g.Go(func() error {
			files, err := m.listChildren(gctx, dir)
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			experiment := runDirs[dir]
			for _, f := range files {
				if f.ObjectType == workspace.ObjectTypeFile && path.Base(f.Path) == recapRunConfigName && f.CreatedAt > 0 {
					configs[experiment] = append(configs[experiment], savedRunConfig{path: f.Path, createdAt: f.CreatedAt})
				}
			}
			checked++
			m.progress.count(recapConfigStage+": launch directories checked", checked, len(runDirs))
			return nil
		})
	}
	return configs, g.Wait()
}

// listChildren lists dir's direct children, or nothing when dir is missing.
func (m *recapConfigMatcher) listChildren(ctx context.Context, dir string) ([]workspace.ObjectInfo, error) {
	objects, err := m.w.Workspace.ListAll(ctx, workspace.ListWorkspaceRequest{Path: dir})
	if errors.Is(err, apierr.ErrNotFound) || errors.Is(err, apierr.ErrResourceDoesNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parent := normalizeWorkspacePath(dir)
	return slices.DeleteFunc(objects, func(o workspace.ObjectInfo) bool {
		return path.Dir(normalizeWorkspacePath(o.Path)) != parent
	}), nil
}

// readConfig reads and caches one saved run config. A config that can't be
// parsed is cached as nil so its run counts as having invalid hardware; a
// failed read fails the recap.
func (m *recapConfigMatcher) readConfig(ctx context.Context, configPath string) error {
	m.mu.Lock()
	_, done := m.configs[configPath]
	m.mu.Unlock()
	if done {
		return nil
	}
	f, err := filer.NewWorkspaceFilesClient(m.w, path.Dir(configPath))
	if err != nil {
		return err
	}
	r, err := f.Read(ctx, path.Base(configPath))
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", textutil.EscapeControlOneLine(configPath), err)
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, airio.MaxConfigYAMLBytes+1))
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", textutil.EscapeControlOneLine(configPath), err)
	}
	var cfg *recapRunConfig
	if len(data) <= airio.MaxConfigYAMLBytes {
		var parsed recapRunConfig
		if yaml.Unmarshal(data, &parsed) == nil {
			cfg = &parsed
		}
	}
	m.mu.Lock()
	m.configs[configPath] = cfg
	m.mu.Unlock()
	return nil
}
