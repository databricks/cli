package acceptance_test

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/databricks/cli/internal/testarchive"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/require"
)

// workspaceTmpDir creates a temporary directory for a test under -workspace-tmp-root.
// It is not deleted here: TestDbrAcceptance deletes the whole root after the job, since
// deleting from the job while FUSE still uploads files fails it with AsyncFlushFailedException.
func workspaceTmpDir(t *testing.T) string {
	// Named like t.TempDir(); tools such as uv derive project names from it.
	path := fmt.Sprintf("%s/%s/001", WorkspaceTmpRoot, uuid.New().String())

	// Create the directory using FUSE directly via os.MkdirAll.
	// This ensures the directory is immediately visible through the FUSE mount.
	// Using the SDK's MkdirsByPath can cause eventual consistency issues where
	// FUSE doesn't see the directory immediately after creation.
	err := os.MkdirAll(path, 0o755)
	require.NoError(t, err, "Failed to create directory %s via FUSE", path)

	// Return the FUSE path for local file operations.
	return path
}

// dbrTestConfig holds the configuration for a DBR test run.
type dbrTestConfig struct {
	// cloudTestFilter is a regex filter for cloud acceptance tests (Cloud=true).
	// These tests run with CLOUD_ENV set and workspace access.
	// If empty, all cloud tests are run.
	cloudTestFilter string

	// localTestFilter is a regex filter for local acceptance tests, whose CLI talks to
	// the fake server (no CLOUD_ENV), in a parallel task. If empty, no local tests run.
	localTestFilter string

	// timeout is the maximum duration to wait for the job to complete.
	timeout time.Duration

	// verbose enables detailed output during test setup.
	// If false, only essential information is printed.
	verbose bool
}

// setupDbrTestDir creates the test directory and returns the workspace client and filer.
// It returns the API path (without /Workspace prefix) for use with workspace APIs.
func setupDbrTestDir(ctx context.Context, t *testing.T, uniqueID string) (*databricks.WorkspaceClient, filer.Filer, string) {
	w, err := databricks.NewWorkspaceClient()
	require.NoError(t, err)

	currentUser, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
	require.NoError(t, err)

	// API path (without /Workspace prefix) for workspace API calls.
	apiPath := path.Join("/Users", currentUser.UserName, "dbr-acceptance-test", uniqueID)

	err = w.Workspace.MkdirsByPath(ctx, apiPath)
	require.NoError(t, err)

	// Note: We do not cleanup test directories created here. They are kept around
	// to enable debugging of failures or analyzing the logs.
	// They will automatically be cleaned by the nightly cleanup scripts.

	f, err := filer.NewWorkspaceFilesClient(w, apiPath)
	require.NoError(t, err)

	return w, f, apiPath
}

// buildAndUploadArchive builds the test archive and uploads it to the workspace.
func buildAndUploadArchive(ctx context.Context, t *testing.T, f filer.Filer, verbose bool) string {
	// Control testarchive verbosity
	testarchive.Verbose = verbose

	// Create temporary directories for the archive
	archiveDir := t.TempDir()
	binDir := t.TempDir()

	// Get the repo root (parent of acceptance directory)
	cwd, err := os.Getwd()
	require.NoError(t, err)
	repoRoot := filepath.Join(cwd, "..")

	if verbose {
		t.Log("Building test archive...")
	}
	err = testarchive.CreateArchive(archiveDir, binDir, repoRoot)
	require.NoError(t, err)

	archivePath := filepath.Join(archiveDir, "archive.tar.gz")
	archiveReader, err := os.Open(archivePath)
	require.NoError(t, err)
	defer archiveReader.Close()

	if verbose {
		t.Log("Uploading archive to workspace...")
	}
	err = f.Write(ctx, "archive.tar.gz", archiveReader)
	require.NoError(t, err)

	return "archive.tar.gz"
}

// uploadRunner uploads the DBR runner notebook to the workspace using workspace.Import.
func uploadRunner(ctx context.Context, t *testing.T, w *databricks.WorkspaceClient, testDir string, verbose bool) string {
	cwd, err := os.Getwd()
	require.NoError(t, err)

	runnerPath := filepath.Join(cwd, "dbr_runner.py")
	runnerContent, err := os.ReadFile(runnerPath)
	require.NoError(t, err)

	notebookPath := path.Join(testDir, "dbr_runner")

	if verbose {
		t.Log("Uploading DBR runner notebook...")
	}
	err = w.Workspace.Import(ctx, workspace.Import{
		Path:      notebookPath,
		Overwrite: true,
		Language:  workspace.LanguagePython,
		Format:    workspace.ImportFormatSource,
		Content:   base64.StdEncoding.EncodeToString(runnerContent),
	})
	require.NoError(t, err)

	return "dbr_runner"
}

// buildBaseParams builds the common parameters for test tasks.
func buildBaseParams(testDir, archiveName, debugLogPath, testOutputPath string) map[string]string {
	return map[string]string{
		"archive_path":              path.Join(testDir, archiveName),
		"cloud_env":                 os.Getenv("CLOUD_ENV"),
		"test_default_warehouse_id": os.Getenv("TEST_DEFAULT_WAREHOUSE_ID"),
		"test_default_cluster_id":   os.Getenv("TEST_DEFAULT_CLUSTER_ID"),
		"test_instance_pool_id":     os.Getenv("TEST_INSTANCE_POOL_ID"),
		"test_metastore_id":         os.Getenv("TEST_METASTORE_ID"),
		"test_user_email":           os.Getenv("TEST_USER_EMAIL"),
		"test_sp_application_id":    os.Getenv("TEST_SP_APPLICATION_ID"),
		"debug_log_path":            debugLogPath,
		"test_output_path":          testOutputPath,
	}
}

// createDebugLog creates an empty debug log file so we can print its URL before the job runs.
// The runner uploads the full log there when the tests finish.
func createDebugLog(ctx context.Context, t *testing.T, w *databricks.WorkspaceClient, debugLogsDir, testType string) (string, int64) {
	timestamp := time.Now().Format("2006-01-02_15-04-05")
	debugLogFileName := fmt.Sprintf("debug-%s-%s-%s.log", testType, timestamp, uuid.New().String()[:8])
	debugLogPath := path.Join(debugLogsDir, debugLogFileName)

	// Create empty file via workspace API
	err := w.Workspace.Import(ctx, workspace.Import{
		Path:      debugLogPath,
		Overwrite: true,
		Format:    workspace.ImportFormatAuto,
		Content:   base64.StdEncoding.EncodeToString([]byte("")),
	})
	require.NoError(t, err)

	// Get the file's object ID for the URL
	debugLogStatus, err := w.Workspace.GetStatusByPath(ctx, debugLogPath)
	require.NoError(t, err)

	return debugLogPath, debugLogStatus.ObjectId
}

// dbrPollInterval is how often waitForRun asks for the state of the run.
const dbrPollInterval = 10 * time.Second

// dbrMaxPollErrors is the number of transient poll errors in a row on which waitForRun gives up.
// A single jobs/runs/get call sometimes fails (unexpected EOF, a request with no response for a
// minute) while the run goes on; the SDK's waiter gives up on the first one.
const dbrMaxPollErrors = 10

// waitForRun polls getRun until the run reaches TERMINATED or SKIPPED, as the SDK's waiter does,
// but retries polls that fail with a transient error (retry.IsTransientRead), up to
// dbrMaxPollErrors in a row. It returns the last run it got.
func waitForRun(ctx context.Context, getRun func(context.Context) (*jobs.Run, error), timeout, interval time.Duration, logf func(string, ...any)) (*jobs.Run, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var run *jobs.Run
	failedPolls := 0
	for {
		got, err := getRun(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return run, waitError(ctx, timeout)
			}
			if !retry.IsTransientRead(ctx, err) {
				return run, err
			}
			failedPolls++
			if failedPolls >= dbrMaxPollErrors {
				return run, fmt.Errorf("%d polls of the run failed in a row, the last one: %w", failedPolls, err)
			}
			logf("Polling the run failed (%d in a row), retrying: %v", failedPolls, err)
		} else {
			run = got
			failedPolls = 0
			switch run.State.LifeCycleState {
			case jobs.RunLifeCycleStateTerminated, jobs.RunLifeCycleStateSkipped:
				return run, nil
			case jobs.RunLifeCycleStateInternalError:
				return run, fmt.Errorf("failed to reach %s or %s, got %s: %s",
					jobs.RunLifeCycleStateTerminated, jobs.RunLifeCycleStateSkipped, run.State.LifeCycleState, run.State.StateMessage)
			default:
				// Not finished yet.
			}
		}
		select {
		case <-ctx.Done():
			return run, waitError(ctx, timeout)
		case <-time.After(interval):
		}
	}
}

// waitError says why waitForRun stopped waiting once its context is done.
func waitError(ctx context.Context, timeout time.Duration) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("timed out after %v waiting for the run", timeout)
	}
	return ctx.Err()
}

// appendTestOutput appends the gzipped `go test -json` output that a task of the job uploaded to
// workspacePath to the file at localPath, so CI gets the results of the tests that ran on the cluster.
func appendTestOutput(ctx context.Context, w *databricks.WorkspaceClient, workspacePath, localPath string) error {
	body, err := retry.With(ctx, retry.IsTransientRead, func() (io.ReadCloser, error) {
		return w.Workspace.Download(ctx, workspacePath)
	})
	if err != nil {
		return err
	}
	defer body.Close()
	gz, err := gzip.NewReader(body)
	if err != nil {
		return err
	}
	// Read it all first: a truncated stream must not leave half an event for the next file to join.
	data, err := io.ReadAll(gz)
	if err != nil {
		return err
	}
	// go test killed mid-line leaves its last event unfinished; end it so the next file starts on a line of its own.
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	out, err := os.OpenFile(localPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return errors.Join(err, out.Close())
}

// runDbrTests creates a job and runs it to execute cloud and local acceptance tests on DBR.
func runDbrTests(ctx context.Context, t *testing.T, w *databricks.WorkspaceClient, testDir, archiveName, runnerName string, config dbrTestConfig) {
	cloudEnv := os.Getenv("CLOUD_ENV")
	if cloudEnv == "" {
		t.Fatal("CLOUD_ENV is not set. Please run DBR tests from a CI environment with deco env run.")
	}

	currentUser, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
	require.NoError(t, err)

	// Create debug logs directory
	debugLogsDir := path.Join("/Users", currentUser.UserName, "dbr_acceptance_tests")
	err = w.Workspace.MkdirsByPath(ctx, debugLogsDir)
	require.NoError(t, err)

	cloudLogPath, cloudLogID := createDebugLog(ctx, t, w, debugLogsDir, "cloud")

	// Each task uploads its gzipped `go test -json` output here; they are appended to the local file
	// DBR_TEST_OUTPUT names, if set.
	testOutputPaths := []string{path.Join(testDir, "test-output-cloud.json.gz")}
	testOutputFile := os.Getenv("DBR_TEST_OUTPUT")

	// Parent of the test directories both tasks create. Deleted here once the job is done:
	// deleting them from the job while FUSE still uploads files fails it with AsyncFlushFailedException.
	tmpRoot := path.Join("/Users", currentUser.UserName, "acceptance", time.Now().Format("2006-01-02T15-04-05")+"-"+uuid.New().String()[:8])
	runMayBeWriting := false
	t.Cleanup(func() {
		if runMayBeWriting {
			t.Logf("Not deleting %s: the job may still be writing to it; the nightly cleanup removes it", tmpRoot)
			return
		}
		err := w.Workspace.Delete(context.WithoutCancel(ctx), workspace.Delete{Path: tmpRoot, Recursive: true})
		if err != nil && !errors.Is(err, apierr.ErrResourceDoesNotExist) {
			t.Logf("Failed to delete %s: %v", tmpRoot, err)
		}
	})

	// Build cloud test parameters (Cloud=true tests, run with CLOUD_ENV set)
	cloudParams := buildBaseParams(testDir, archiveName, cloudLogPath, testOutputPaths[0])
	cloudParams["test_type"] = "cloud"
	cloudParams["test_filter"] = config.cloudTestFilter
	cloudParams["workspace_tmp_root"] = "/Workspace" + tmpRoot

	jobName := "DBR Tests"
	if config.cloudTestFilter != "" {
		jobName = fmt.Sprintf("DBR Tests (%s)", config.cloudTestFilter)
	}

	// Print summary of what will run
	t.Log("")
	t.Log("=== DBR Test Run ===")
	if config.cloudTestFilter != "" {
		t.Logf("  Cloud tests: %s", config.cloudTestFilter)
	} else {
		t.Log("  Cloud tests: (all)")
	}
	if config.localTestFilter != "" {
		t.Logf("  Local tests: %s", config.localTestFilter)
	} else {
		t.Log("  Local tests: (none, set DBR_LOCAL_TEST_FILTER to run them)")
	}

	notebookPath := path.Join(testDir, runnerName)

	tasks := []jobs.Task{
		{
			TaskKey:        "cloud_tests",
			EnvironmentKey: "default",
			MaxRetries:     0,
			// Serverless auto-optimization retries failed tasks regardless of MaxRetries.
			DisableAutoOptimization: true,
			NotebookTask: &jobs.NotebookTask{
				NotebookPath:   notebookPath,
				BaseParameters: cloudParams,
				Source:         jobs.SourceWorkspace,
			},
		},
	}

	var localLogID int64
	if config.localTestFilter != "" {
		var localLogPath string
		localLogPath, localLogID = createDebugLog(ctx, t, w, debugLogsDir, "local")
		localOutputPath := path.Join(testDir, "test-output-local.json.gz")
		testOutputPaths = append(testOutputPaths, localOutputPath)

		// The CLI under test talks to the fake server, so local tests get no CLOUD_ENV or workspace
		// resource IDs; the harness still uses the notebook's credentials for the workspace temp dir.
		tasks = append(tasks, jobs.Task{
			TaskKey:                 "local_tests",
			EnvironmentKey:          "default",
			MaxRetries:              0,
			DisableAutoOptimization: true,
			NotebookTask: &jobs.NotebookTask{
				NotebookPath: notebookPath,
				BaseParameters: map[string]string{
					"archive_path":       path.Join(testDir, archiveName),
					"debug_log_path":     localLogPath,
					"test_type":          "local",
					"test_filter":        config.localTestFilter,
					"workspace_tmp_root": "/Workspace" + tmpRoot,
					"test_output_path":   localOutputPath,
				},
				Source: jobs.SourceWorkspace,
			},
		})
	}

	// Create a job (not a one-time run) so we can use MaxRetries on tasks.
	// Always use serverless compute.
	t.Log("  Cluster: serverless")
	createJob := jobs.CreateJob{
		Name: jobName,
		Environments: []jobs.JobEnvironment{
			{
				EnvironmentKey: "default",
				Spec: &compute.Environment{
					EnvironmentVersion: "4",
				},
			},
		},
		Tasks: tasks,
	}

	// Create the job
	job, err := w.Jobs.Create(ctx, createJob)
	require.NoError(t, err)

	// The job is not deleted after the test completes.
	// This is to enable debugging of failures or analyzing the logs.
	// It will automatically be cleaned by the nightly cleanup scripts.

	// Trigger a run of the job
	wait, err := w.Jobs.RunNow(ctx, jobs.RunNow{JobId: job.JobId})
	require.NoError(t, err)
	runMayBeWriting = true

	// A cleanup, so it also runs when the test fails below. A task that has not finished has uploaded nothing.
	if testOutputFile != "" {
		t.Cleanup(func() {
			for _, p := range testOutputPaths {
				err := appendTestOutput(context.WithoutCancel(ctx), w, p, testOutputFile)
				if err != nil {
					t.Logf("No test output from %s: %v", p, err)
				}
			}
		})
	}

	getRun := func(ctx context.Context) (*jobs.Run, error) {
		return retry.With(ctx, retry.IsTransientRead, func() (*jobs.Run, error) {
			return w.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: wait.RunId})
		})
	}

	// Fetch run details immediately to get the URL so users can follow along
	runDetails, err := getRun(ctx)
	require.NoError(t, err)

	t.Log("")
	t.Log("=== Job Started ===")
	t.Logf("  Run URL: %s", runDetails.RunPageUrl)
	t.Logf("  Cloud debug logs (uploaded when the tests finish): %s/editor/files/%d", w.Config.Host, cloudLogID)
	if localLogID != 0 {
		t.Logf("  Local debug logs (uploaded when the tests finish): %s/editor/files/%d", w.Config.Host, localLogID)
	}
	t.Log("")
	t.Logf("Waiting for completion (timeout: %v)...", config.timeout)

	run, err := waitForRun(ctx, getRun, config.timeout, dbrPollInterval, t.Logf)
	if err != nil {
		// Try to fetch the run details for the URL and task output, unless the run we got last has finished.
		runDetails, fetchErr := run, error(nil)
		if run == nil || run.State.LifeCycleState != jobs.RunLifeCycleStateInternalError {
			runDetails, fetchErr = getRun(ctx)
		}
		if fetchErr == nil {
			// The waiter also errors on a finished run (e.g. INTERNAL_ERROR); only a live one may still write.
			runMayBeWriting = !slices.Contains([]jobs.RunLifeCycleState{
				jobs.RunLifeCycleStateTerminated, jobs.RunLifeCycleStateSkipped, jobs.RunLifeCycleStateInternalError,
			}, runDetails.State.LifeCycleState)

			// Try to get the task output for debugging
			for _, task := range runDetails.Tasks {
				output, outputErr := w.Jobs.GetRunOutput(ctx, jobs.GetRunOutputRequest{
					RunId: task.RunId,
				})
				if outputErr == nil {
					if output.Error != "" {
						t.Logf("Task %s error: %s", task.TaskKey, output.Error)
					}
					if output.ErrorTrace != "" {
						t.Logf("Task %s error trace:\n%s", task.TaskKey, output.ErrorTrace)
					}
				}
			}
		}
		require.NoError(t, err)
	}
	runMayBeWriting = false

	t.Logf("Job completed. Status: %s", run.State.ResultState)

	// Check if the job succeeded
	if run.State.ResultState != jobs.RunResultStateSuccess {
		// Try to get the task output for debugging
		for _, task := range run.Tasks {
			output, outputErr := w.Jobs.GetRunOutput(ctx, jobs.GetRunOutputRequest{
				RunId: task.RunId,
			})
			if outputErr == nil && output.Error != "" {
				t.Logf("Task %s error: %s", task.TaskKey, output.Error)
			}
			if outputErr == nil && output.ErrorTrace != "" {
				t.Logf("Task %s error trace:\n%s", task.TaskKey, output.ErrorTrace)
			}
		}
		t.Fatalf("Job failed with state: %s. Check the run URL for details: %s", run.State.ResultState, run.RunPageUrl)
	}

	t.Log("All tests passed!")
}

// runDbrAcceptanceTests is the main entry point for running DBR acceptance tests.
func runDbrAcceptanceTests(t *testing.T, config dbrTestConfig) {
	ctx := t.Context()
	uniqueID := uuid.New().String()

	w, f, testDir := setupDbrTestDir(ctx, t, uniqueID)
	if config.verbose {
		t.Logf("Test directory: %s", testDir)
	}

	archiveName := buildAndUploadArchive(ctx, t, f, config.verbose)
	runnerName := uploadRunner(ctx, t, w, testDir, config.verbose)

	runDbrTests(ctx, t, w, testDir, archiveName, runnerName, config)
}

// TestDbrAcceptance runs acceptance tests on DBR using serverless compute.
// Cloud tests run if they set RunsOnDbr = true. Local tests matching DBR_LOCAL_TEST_FILTER
// (a regex under TestAccept/, "." for all) run in a parallel task unless they set RunsOnDbr = false.
//
// Run with:
//
//	deco env run -i -n aws-prod-ucws -- go test -v -timeout 4h -run TestDbrAcceptance$ ./acceptance
//	OR
//	make dbr-test
func TestDbrAcceptance(t *testing.T) {
	if os.Getenv("DBR_ENABLED") != "true" {
		t.Skip("Skipping DBR test: DBR_ENABLED not set")
	}

	if os.Getenv("CLOUD_ENV") == "" {
		t.Skip("Skipping DBR test: CLOUD_ENV not set")
	}

	runDbrAcceptanceTests(t, dbrTestConfig{
		localTestFilter: os.Getenv("DBR_LOCAL_TEST_FILTER"),
		timeout:         3 * time.Hour,
		verbose:         os.Getenv("DBR_TEST_VERBOSE") != "",
	})
}
