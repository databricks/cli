package phases

import (
	"cmp"
	"context"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/bitmap"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

func getExecutionTimes(b *bundle.Bundle) []protos.IntMapEntry {
	executionTimes := b.Metrics.ExecutionTimes

	// Sort the execution times in descending order.
	slices.SortFunc(executionTimes, func(a, b protos.IntMapEntry) int {
		return cmp.Compare(b.Value, a.Value)
	})

	// Keep only the top 250 execution times. This keeps the telemetry event
	// reasonable in size. This should be unnecessary in most cases but is
	// done out of caution since the number of mutators depends upon user input.
	// Eg: every pattern in `includes:` triggers a new mutator.
	if len(executionTimes) > 250 {
		executionTimes = executionTimes[:250]
	}

	return executionTimes
}

// Exclusive upper bounds in bytes for the upload file-size histogram: entry i
// counts files in [bounds[i-1], bounds[i]). The final bound is math.MaxInt64 so
// every file maps to a bucket and the last entry is the >= 64 MiB tail.
//
// A power-of-2 ladder (each bound is 2x the previous) is used because file sizes
// span many orders of magnitude; constant-ratio buckets keep useful resolution
// across the whole range.
//
// The histogram is positional on the wire, so changing this list changes the
// meaning of every entry. Treat the bounds as frozen once the metric has
// adoption, and keep them in sync with the doc on
// BundleDeployExperimental.UploadFileSizes.
var uploadFileSizeBucketBounds = []int64{
	256,           // 256 B
	512,           // 512 B
	1 << 10,       // 1 KiB
	2 << 10,       // 2 KiB
	4 << 10,       // 4 KiB
	8 << 10,       // 8 KiB
	16 << 10,      // 16 KiB
	32 << 10,      // 32 KiB
	64 << 10,      // 64 KiB
	128 << 10,     // 128 KiB
	256 << 10,     // 256 KiB
	512 << 10,     // 512 KiB
	1 << 20,       // 1 MiB
	2 << 20,       // 2 MiB
	4 << 20,       // 4 MiB
	8 << 20,       // 8 MiB
	16 << 20,      // 16 MiB
	32 << 20,      // 32 MiB
	64 << 20,      // 64 MiB
	math.MaxInt64, // catch-all upper bound
}

// uploadFileSizeBucket returns the histogram bucket index for a file of the
// given size in bytes. Bounds are exclusive upper bounds, so a size that equals
// a bound belongs in the next bucket.
func uploadFileSizeBucket(size int64) int {
	i, found := slices.BinarySearch(uploadFileSizeBucketBounds, size)
	if found {
		i++
	}
	return i
}

// sizer is the subset of fileset.File that uploadFileSizeHistogram needs. Taking
// an interface keeps the histogram unit-testable without constructing real files.
type sizer interface {
	Size() (int64, bool)
}

// uploadFileSizeHistogram counts the uploaded files into uploadFileSizeBucketBounds.
// If any file's size cannot be determined the whole histogram is omitted (returns
// nil) rather than emitting a partial, misleading distribution; upload_file_count
// is reported independently. Also returns nil when no files were uploaded (e.g.
// source-linked deployments).
func uploadFileSizeHistogram(files []sizer) []int64 {
	if len(files) == 0 {
		return nil
	}
	hist := make([]int64, len(uploadFileSizeBucketBounds))
	for _, f := range files {
		size, ok := f.Size()
		if !ok {
			return nil
		}
		hist[uploadFileSizeBucket(size)]++
	}
	return hist
}

// addTaskTypeKeys records a "has_<task_type>" key in out for each task-type field
// set on the task. A Jobs task carries its type as one of several optional pointer
// fields (notebook_task, spark_python_task, ai_runtime_task, ...); we reflect over
// the fields whose JSON name ends in "_task" so every task type is captured,
// including ones added later, without changing this code.
func addTaskTypeKeys(task jobs.Task, out map[string]bool) {
	v := reflect.ValueOf(task)
	t := v.Type()
	for i := range t.NumField() {
		field := v.Field(i)
		if field.Kind() != reflect.Pointer || field.IsNil() {
			continue
		}
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if strings.HasSuffix(name, "_task") {
			out["has_"+name] = true
		}
	}
}

// collectTaskTypes returns the sorted "has_<task_type>" telemetry keys for every
// task type used across the bundle's jobs. A for_each_task is unwrapped so the
// wrapped task's type is recorded too. Sorted for deterministic telemetry output.
func collectTaskTypes(jobs map[string]*resources.Job) []string {
	seen := map[string]bool{}
	for _, job := range jobs {
		if job == nil {
			continue
		}
		for _, task := range job.Tasks {
			addTaskTypeKeys(task, seen)
			if task.ForEachTask != nil {
				addTaskTypeKeys(task.ForEachTask.Task, seen)
			}
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// aiRuntimeTaskMetrics records the ai_runtime_task-specific deploy dimensions: whether
// each job that declares an ai_runtime_task (including one nested in a for_each_task)
// is scheduled and has more than one task. Task-type presence itself
// (has_ai_runtime_task and the other has_*_task keys) is recorded generically by
// collectTaskTypes.
//
// code_source_path is deliberately not inspected: it is rewritten to its uploaded
// remote path before this runs, so it would always read as remote. GPU type and
// count are likewise not recorded here.
func aiRuntimeTaskMetrics(jobs map[string]*resources.Job, t *bundle.Telemetry) {
	for _, job := range jobs {
		if job == nil {
			continue
		}
		jobHasAiRuntimeTask := false
		for _, task := range job.Tasks {
			rt := task.AiRuntimeTask
			if rt == nil && task.ForEachTask != nil {
				rt = task.ForEachTask.Task.AiRuntimeTask
			}
			if rt != nil {
				jobHasAiRuntimeTask = true
				break
			}
		}
		if !jobHasAiRuntimeTask {
			continue
		}
		t.AiRuntimeTaskScheduled.SetBool(job.Schedule != nil || job.Trigger != nil || job.Continuous != nil)
		t.AiRuntimeTaskMultitask.SetBool(len(job.Tasks) > 1)
	}
}

// pydabsMetrics reports usage of Python support. Loaders and mutators are read from
// 'experimental/python' only: the Python mutator copies 'python' there.
func pydabsMetrics(b *bundle.Bundle) *protos.BundleDeployPydabs {
	experimentalConfig := b.Config.Experimental
	if experimentalConfig == nil {
		experimentalConfig = &config.Experimental{}
	}

	out := &protos.BundleDeployPydabs{
		ResourceLoadersCount:  int64(len(experimentalConfig.Python.Resources)),
		ResourceMutatorsCount: int64(len(experimentalConfig.Python.Mutators)),
		ConfigSection:         b.Metrics.PythonConfigSection,
	}

	byType := make(map[string]*protos.PydabsResourceTypeCount)
	for t, n := range b.Metrics.PythonAddedResources {
		byType[t] = &protos.PydabsResourceTypeCount{ResourceType: t, AddedCount: n}
		out.AddedResourcesCount += n
	}
	for t, n := range b.Metrics.PythonUpdatedResources {
		if byType[t] == nil {
			byType[t] = &protos.PydabsResourceTypeCount{ResourceType: t}
		}
		byType[t].UpdatedCount = n
		out.UpdatedResourcesCount += n
	}

	for _, t := range slices.Sorted(maps.Keys(byType)) {
		out.Resources = append(out.Resources, *byType[t])
	}
	return out
}

// bundleGitInfo builds the git metadata for the deploy event, or nil when the
// bundle root is not inside a git repository. OriginURL already has credentials
// stripped by the load_git_details mutator.
func bundleGitInfo(b *bundle.Bundle) *protos.BundleGitInfo {
	git := b.Config.Bundle.Git
	if git.Branch == "" && git.Commit == "" && git.OriginURL == "" {
		return nil
	}
	return &protos.BundleGitInfo{
		OriginURL: git.OriginURL,
		Branch:    git.Branch,
		Commit:    git.Commit,
	}
}

// Exclusive upper bounds for the tracked file count buckets. Counts at or above
// the last bound fall in the final bucket. Kept in sync with
// GitTrackedFileCountBucket in the universe proto.
var trackedFileCountBuckets = []struct {
	below  int64
	bucket protos.GitTrackedFileCountBucket
}{
	{1_000, protos.GitTrackedFileCountUnder1K},
	{5_000, protos.GitTrackedFileCount1KTo5K},
	{10_000, protos.GitTrackedFileCount5KTo10K},
	{20_000, protos.GitTrackedFileCount10KTo20K},
	{50_000, protos.GitTrackedFileCount20KTo50K},
	{100_000, protos.GitTrackedFileCount50KTo100K},
	{500_000, protos.GitTrackedFileCount100KTo500K},
	{1_000_000, protos.GitTrackedFileCount500KTo1M},
}

func trackedFileCountBucket(count int64) protos.GitTrackedFileCountBucket {
	for _, b := range trackedFileCountBuckets {
		if count < b.below {
			return b.bucket
		}
	}
	return protos.GitTrackedFileCountOver1M
}

// Exclusive upper bounds in bytes for the pack size buckets. Sizes at or above
// the last bound fall in the final bucket. Kept in sync with GitPackSizeBucket
// in the universe proto.
var packSizeBuckets = []struct {
	below  int64
	bucket protos.GitPackSizeBucket
}{
	{10 << 20, protos.GitPackSizeUnder10MB},
	{100 << 20, protos.GitPackSize10MBTo100MB},
	{500 << 20, protos.GitPackSize100MBTo500MB},
	{1 << 30, protos.GitPackSize500MBTo1GB},
	{2 << 30, protos.GitPackSize1GBTo2GB},
	{5 << 30, protos.GitPackSize2GBTo5GB},
	{20 << 30, protos.GitPackSize5GBTo20GB},
}

func packSizeBucket(size int64) protos.GitPackSizeBucket {
	for _, b := range packSizeBuckets {
		if size < b.below {
			return b.bucket
		}
	}
	return protos.GitPackSizeOver20GB
}

// Time budget for reading the git repository size. The read takes about a
// millisecond on a local disk, and stops with what it has when the budget runs
// out.
const gitRepoSizeTimeout = 200 * time.Millisecond

// Extra time to wait after the budget for the reader to return what it has.
// A reader that is still not back is blocked in a file call. The deploy waits
// at most the budget plus this grace.
const gitRepoSizeGrace = 50 * time.Millisecond

// gitRepoSizeReader matches git.FetchRepositorySize. Tests pass a fake.
type gitRepoSizeReader func(ctx context.Context, root vfs.Path) (git.RepositorySize, error)

// readGitRepoSize returns the repository size, or false when the read did not
// return within the grace after ctx was done. A context cannot interrupt a
// blocked file call, so on a hung filesystem the read would never return. It
// runs on its own goroutine, which is abandoned in that case. That goroutine
// only uses its arguments and ends with the process, which does not wait for
// it.
func readGitRepoSize(ctx context.Context, root vfs.Path, read gitRepoSizeReader) (git.RepositorySize, bool) {
	type result struct {
		size     git.RepositorySize
		err      error
		panicked any
	}
	// Capacity one, so a late send does not block.
	resc := make(chan result, 1)
	go func() {
		var res result
		defer func() {
			res.panicked = recover()
			resc <- res
		}()
		res.size, res.err = read(ctx, root)
	}()

	var res result
	select {
	case res = <-resc:
	case <-ctx.Done():
		select {
		case res = <-resc:
		case <-time.After(gitRepoSizeGrace):
			log.Debugf(ctx, "git repository size read did not return in time")
			return git.RepositorySize{}, false
		}
	}
	// Raised again here so the CLI reports it like any other panic.
	if res.panicked != nil {
		panic(res.panicked)
	}
	// On error the values that could be read are still reported.
	if res.err != nil {
		log.Debugf(ctx, "failed to read git repository size: %s", res.err)
	}
	return res.size, true
}

// bundleGitRepoSize reports the coarse size of the local git repository the
// bundle is in. Only buckets are sent, exact values never leave the machine.
// Nil for Databricks Git folders, whose size the workspace already knows, and
// when neither value could be read in time.
func bundleGitRepoSize(ctx context.Context, b *bundle.Bundle) *protos.BundleGitRepoSize {
	if b.InGitRepo == nil || !*b.InGitRepo || fromWorkspaceFolder(ctx, b) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, gitRepoSizeTimeout)
	defer cancel()
	size, ok := readGitRepoSize(ctx, b.WorktreeRoot, git.FetchRepositorySize)
	if !ok || (size.TrackedFileCount == nil && size.PackSizeBytes == nil) {
		return nil
	}

	out := &protos.BundleGitRepoSize{}
	if size.TrackedFileCount != nil {
		out.TrackedFileCount = trackedFileCountBucket(*size.TrackedFileCount)
	}
	if size.PackSizeBytes != nil {
		out.PackSize = packSizeBucket(*size.PackSizeBytes)
	}
	return out
}

// fromWorkspaceFolder reports whether the bundle was deployed from a workspace
// folder: the CLI running on a Databricks cluster with the bundle source under
// /Workspace/, as opposed to a local checkout. Same signal as the source-linked
// deployment preset uses to detect a Databricks workspace.
func fromWorkspaceFolder(ctx context.Context, b *bundle.Bundle) bool {
	return dbr.RunsOnRuntime(ctx) && strings.HasPrefix(b.SyncRootPath, "/Workspace/")
}

// Key under which the snapshot upload duration is reported in
// bundle_mutator_execution_time_ms, next to files.(upload) so the two can be
// compared. Covers creating the snapshot resource (the upload plus recording it in
// state), not building the zip, which is snapshot.(snapshotUpload). Absent when no
// snapshot was uploaded. It lacks the parentheses of a mutator name because it is
// not a mutator.
const snapshotUploadDurationKey = "snapshot.upload"

// LogDeployTelemetry logs a telemetry event for a bundle deploy command.
func LogDeployTelemetry(ctx context.Context, b *bundle.Bundle, errMsg string) {
	errMsg = telemetry.ScrubErrorMessage(errMsg)
	b.Telemetry.DeploymentHistoryEnabled = new(b.DeploymentBundle.StateDB.RecordsHistory())
	b.Telemetry.ImmutableSnapshotUsed = new(len(b.Config.Resources.Snapshots) > 0)
	if d, ok := b.DeploymentBundle.DeployDurations.Load(resources.SnapshotKey); ok {
		b.Metrics.ExecutionTimes = append(b.Metrics.ExecutionTimes, protos.IntMapEntry{
			Key:   snapshotUploadDurationKey,
			Value: d.(time.Duration).Milliseconds(),
		})
	}

	resourcesCount := int64(0)
	_, err := dyn.MapByPattern(b.Config.Value(), dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey()), func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		resourcesCount++
		return v, nil
	})
	if err != nil {
		log.Debugf(ctx, "failed to count resources: %s", err)
	}

	var jobsIds []string
	for _, job := range b.Config.Resources.Jobs {
		if len(jobsIds) >= ResourceIdLimit {
			break
		}

		// Do not include missing IDs in telemetry. We can still detect them
		// by comparing against the resource count.
		if job == nil || job.ID == "" {
			continue
		}
		jobsIds = append(jobsIds, job.ID)
	}
	var pipelineIds []string
	for _, pipeline := range b.Config.Resources.Pipelines {
		if len(pipelineIds) >= ResourceIdLimit {
			break
		}

		// Do not include missing IDs in telemetry. We can still detect them
		// by comparing against the resource count.
		if pipeline == nil || pipeline.ID == "" {
			continue
		}
		pipelineIds = append(pipelineIds, pipeline.ID)
	}
	var clusterIds []string
	for _, cluster := range b.Config.Resources.Clusters {
		if len(clusterIds) >= ResourceIdLimit {
			break
		}

		// Do not include missing IDs in telemetry. We can still detect them
		// by comparing against the resource count.
		if cluster == nil || cluster.ID == "" {
			continue
		}
		clusterIds = append(clusterIds, cluster.ID)
	}
	var dashboardIds []string
	for _, dashboard := range b.Config.Resources.Dashboards {
		if len(dashboardIds) >= ResourceIdLimit {
			break
		}

		// Do not include missing IDs in telemetry. We can still detect them
		// by comparing against the resource count.
		if dashboard == nil || dashboard.ID == "" {
			continue
		}
		dashboardIds = append(dashboardIds, dashboard.ID)
	}

	// sort the IDs to make the record generated deterministic
	// this is important for testing purposes
	slices.Sort(jobsIds)
	slices.Sort(pipelineIds)
	slices.Sort(clusterIds)
	slices.Sort(dashboardIds)

	for _, app := range b.Config.Resources.Apps {
		if app != nil && app.Lifecycle != nil && app.Lifecycle.Started != nil {
			b.Telemetry.AppLifecycleStarted.SetBool(*app.Lifecycle.Started)
		}
	}

	for _, cluster := range b.Config.Resources.Clusters {
		if cluster != nil && cluster.Lifecycle != nil && cluster.Lifecycle.Started != nil {
			b.Telemetry.ClusterLifecycleStarted.SetBool(*cluster.Lifecycle.Started)
		}
	}

	for _, warehouse := range b.Config.Resources.SqlWarehouses {
		if warehouse != nil && warehouse.Lifecycle != nil && warehouse.Lifecycle.Started != nil {
			b.Telemetry.SqlWarehouseLifecycleStarted.SetBool(*warehouse.Lifecycle.Started)
		}
	}

	// Record which task types the bundle uses (has_<task_type> per type present),
	// plus the ai_runtime_task-specific scheduling / multi-task dimensions.
	// The has_<task_type> keys are dynamic, so they bypass b.Telemetry; the bitmap
	// records each task type as a config field (resources.jobs.*.tasks[*].<type>_task).
	for _, key := range collectTaskTypes(b.Config.Resources.Jobs) {
		b.Metrics.SetBoolValue(key, true)
	}
	aiRuntimeTaskMetrics(b.Config.Resources.Jobs, &b.Telemetry)

	// Record whether the removed terraform engine was still requested (the command
	// then fails with the removal error), separately per source. Only emitted when
	// true; absence means "not requested via this source". An invalid env value has
	// already failed the command upstream via ValidateEngineSetting, so treating the
	// FromEnv error as "not terraform" here cannot mask a real terraform request.
	if b.Config.Bundle.Engine == engine.EngineTerraform {
		b.Telemetry.EngineTerraformConfig = true
	}
	if envEngine, _ := engine.FromEnv(ctx); envEngine == engine.EngineTerraform {
		b.Telemetry.EngineTerraformEnv = true
	}

	// If the bundle UUID is not set, we use a default 0 value.
	bundleUuid := "00000000-0000-0000-0000-000000000000"
	if b.Config.Bundle.Uuid != "" {
		bundleUuid = b.Config.Bundle.Uuid
	}

	variableCount := len(b.Config.Variables)
	complexVariableCount := int64(0)
	lookupVariableCount := int64(0)
	for _, v := range b.Config.Variables {
		// If the resolved value of the variable is a complex type, we count it as a complex variable.
		// We can't rely on the "type: complex" annotation because the annotation is optional in some contexts
		// like bundle YAML files.
		if v.IsComplexValued() {
			complexVariableCount++
		}

		if v.Lookup != nil {
			lookupVariableCount++
		}
	}

	artifactPathType := protos.BundleDeployArtifactPathTypeUnspecified
	if libraries.IsVolumesPath(b.Config.Workspace.ArtifactPath) {
		artifactPathType = protos.BundleDeployArtifactPathTypeVolume
	} else if libraries.IsWorkspacePath(b.Config.Workspace.ArtifactPath) {
		artifactPathType = protos.BundleDeployArtifactPathTypeWorkspace
	}

	mode := protos.BundleModeUnspecified
	switch b.Config.Bundle.Mode {
	case config.Development:
		mode = protos.BundleModeDevelopment
	case config.Production:
		mode = protos.BundleModeProduction
	}

	pydabs := pydabsMetrics(b)

	// Omit the pydabs section for bundles that don't use Python support.
	var pydabsSection *protos.BundleDeployPydabs
	if pydabs.ResourceLoadersCount > 0 || pydabs.ResourceMutatorsCount > 0 {
		pydabsSection = pydabs
	}

	uploadFileSizers := make([]sizer, len(b.Files))
	for i, f := range b.Files {
		uploadFileSizers[i] = f
	}

	var deploymentHistory *protos.BundleDeploymentHistory
	if stats := b.DeploymentBundle.StateDB.OperationBufferStats(); stats != nil {
		deploymentHistory = &protos.BundleDeploymentHistory{
			StagedOperationCount:           int64(stats.StagedOperationCount),
			PeakPendingUpdateCount:         int64(stats.PeakPendingUpdateCount),
			QueuedUpdateCountAtTimeout:     int64(stats.QueuedUpdateCountAtTimeout),
			RecordingAttemptFailureCount:   int64(stats.RecordingAttemptFailureCount),
			RecordingAttemptSuccessCount:   int64(stats.RecordingAttemptSuccessCount),
			OperationRecordingSuccessCount: int64(stats.OperationRecordingSuccessCount),
			OperationRecordingFailureCount: int64(stats.OperationRecordingFailureCount),
			OperationRecordingPendingCount: int64(stats.OperationRecordingPendingCount),
		}
	}

	telemetry.Log(ctx, protos.DatabricksCliLog{
		BundleDeployEvent: &protos.BundleDeployEvent{
			BundleUuid:   bundleUuid,
			DeploymentId: b.Metrics.DeploymentId.String(),
			ErrorMessage: errMsg,

			ResourceCount:                     resourcesCount, //nolint:staticcheck // SA1019: populated alongside ResourcesMetadata during the transition
			ResourceJobCount:                  int64(len(b.Config.Resources.Jobs)),
			ResourcePipelineCount:             int64(len(b.Config.Resources.Pipelines)),
			ResourceModelCount:                int64(len(b.Config.Resources.Models)),
			ResourceExperimentCount:           int64(len(b.Config.Resources.Experiments)),
			ResourceModelServingEndpointCount: int64(len(b.Config.Resources.ModelServingEndpoints)),
			ResourceRegisteredModelCount:      int64(len(b.Config.Resources.RegisteredModels)),
			ResourceQualityMonitorCount:       int64(len(b.Config.Resources.QualityMonitors)),
			ResourceSchemaCount:               int64(len(b.Config.Resources.Schemas)),
			ResourceVolumeCount:               int64(len(b.Config.Resources.Volumes)),
			ResourceClusterCount:              int64(len(b.Config.Resources.Clusters)),
			ResourceDashboardCount:            int64(len(b.Config.Resources.Dashboards)),
			ResourceAppCount:                  int64(len(b.Config.Resources.Apps)),

			ResourceJobIDs:       jobsIds,
			ResourcePipelineIDs:  pipelineIds,
			ResourceClusterIDs:   clusterIds,
			ResourceDashboardIDs: dashboardIds,

			ResourcesMetadata: collectResourcesMetadata(ctx, b),
			DeploymentHistory: deploymentHistory,

			Pydabs: pydabsSection,

			Git:                 bundleGitInfo(b),
			FromWorkspaceFolder: fromWorkspaceFolder(ctx, b),
			InGitRepo:           b.InGitRepo,
			GitRepoSize:         bundleGitRepoSize(ctx, b),
			BundleBitmap:        bundleBitmap(ctx, b),

			Experimental: &protos.BundleDeployExperimental{
				BundleMode:                   mode,
				ConfigurationFileCount:       b.Metrics.ConfigurationFileCount,
				UploadFileCount:              int64(len(b.Files)),
				UploadFileSizes:              uploadFileSizeHistogram(uploadFileSizers),
				TargetCount:                  b.Metrics.TargetCount,
				WorkspaceArtifactPathType:    artifactPathType,
				BoolValues:                   append(b.Telemetry.BoolValues(), b.Metrics.BoolValues...),
				LocalCacheMeasurementsMs:     b.Metrics.LocalCacheMeasurementsMs,
				VariableCount:                int64(variableCount),
				ComplexVariableCount:         complexVariableCount,
				LookupVariableCount:          lookupVariableCount,
				BundleMutatorExecutionTimeMs: getExecutionTimes(b),
			},
		},
	})
}

// bundleBitmap encodes the bundle bitmap with the telemetry flags measured so
// far. Loading starts the bitmap once the target is selected, so it is nil when
// loading failed before that; deploy telemetry is logged on that path too.
func bundleBitmap(ctx context.Context, b *bundle.Bundle) string {
	if b.Bitmap == nil {
		return ""
	}
	bits, err := b.Bitmap.Bits(b.Telemetry)
	if err != nil {
		log.Debugf(ctx, "failed to compute the bundle bitmap: %s", err)
		return ""
	}
	encoded, err := bitmap.Encode(bits, bitmap.ContextFullBundle)
	if err != nil {
		log.Debugf(ctx, "failed to encode the bundle bitmap: %s", err)
		return ""
	}
	return encoded
}

// trackUsedCompute records which kinds of compute the jobs use.
type trackUsedCompute struct{}

func (c *trackUsedCompute) Name() string {
	return "trackUsedCompute"
}

func (c *trackUsedCompute) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Track different types of compute used
	hasServerlessCompute := false
	hasClassicJobCompute := false
	hasClassicInteractiveCompute := false
	continuousJobClassicCompute := false

	// Iterate over all tasks in bundle
	for _, job := range b.Config.Resources.Jobs {
		continuous := isContinuousJob(job)
		for _, task := range job.Tasks {
			if continuous && (usesClassicCompute(task) || task.ForEachTask != nil && usesClassicCompute(task.ForEachTask.Task)) {
				continuousJobClassicCompute = true
			}

			// If the environment_key is set - then serverless compute is used
			if task.EnvironmentKey != "" {
				hasServerlessCompute = true
				continue
			}

			// If the new_cluster or job_cluster_key is set - then classic job compute is used
			if task.NewCluster != nil || task.JobClusterKey != "" {
				hasClassicJobCompute = true
				continue
			}

			// If existing_cluster_id is set - then classic interactive compute is used
			if task.ExistingClusterId != "" {
				hasClassicInteractiveCompute = true
				continue
			}

			// For notebook tasks if nothing is set it means serverless compute is used
			if task.NotebookTask != nil {
				hasServerlessCompute = true
			}
		}
	}

	b.Telemetry.HasServerlessCompute = new(hasServerlessCompute)
	b.Telemetry.HasClassicJobCompute = new(hasClassicJobCompute)
	b.Telemetry.HasClassicInteractiveCompute = new(hasClassicInteractiveCompute)
	b.Telemetry.ContinuousJobClassicCompute = new(continuousJobClassicCompute)

	return nil
}

// isContinuousJob reports whether the job runs continuously, through either the
// top-level continuous field or a continuous entry in triggers.
func isContinuousJob(job *resources.Job) bool {
	if job.Continuous != nil {
		return true
	}
	for _, trigger := range job.Triggers {
		if trigger.Continuous != nil {
			return true
		}
	}
	return false
}

func usesClassicCompute(task jobs.Task) bool {
	return task.NewCluster != nil || task.JobClusterKey != "" || task.ExistingClusterId != ""
}

func trackUsedComputeMutator() bundle.Mutator {
	return &trackUsedCompute{}
}
