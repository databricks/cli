// Package main implements a standalone program that cleans up the bundles a CI
// run deployed and the apps they leave behind. It is invoked as a
// separate always()-triggered workflow job (see cli-isolated-tests.yml in
// databricks-eng/eng-dev-ecosystem) so it runs even when a test job times out or
// is canceled — unlike a t.Cleanup, which go test skips in those cases.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// ciRunID matches a valid GITHUB_RUN_ID (same cap as acceptance_test.go).
var ciRunID = regexp.MustCompile(`^[0-9]{1,11}$`)

func main() {
	var cliPath string
	flag.StringVar(&cliPath, "cli", "", "path to databricks CLI binary (required)")
	flag.Parse()

	if err := run(context.Background(), cliPath); err != nil {
		log.Errorf(context.Background(), "%s", err)
		// A non-zero exit shows a failed cleanup on the job instead of a green step.
		os.Exit(1)
	}
}

// run tries both cleanups, even when the first fails, and returns every failure.
func run(ctx context.Context, cliPath string) error {
	runID := env.Get(ctx, "GITHUB_RUN_ID")
	if !ciRunID.MatchString(runID) {
		// Without a run id the prefix would match other runs' resources.
		return fmt.Errorf("GITHUB_RUN_ID %q is not a valid run id (must be 1-11 digits)", runID)
	}
	prefix := "ci" + runID + "x"

	// The transport retries bundle clients have: RetryReads repeats a 500 on /Me after 1s and 2s,
	// before GetCurrentUser's own retries 15s apart.
	cfg := &config.Config{}
	httptransport.RetryReads(cfg)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	if err != nil {
		return fmt.Errorf("cannot create workspace client: %w", err)
	}

	var errs []error
	if cliPath == "" {
		// The app sweep below doesn't need the CLI binary, so it still runs.
		errs = append(errs, errors.New("-cli: path to databricks CLI binary is required"))
	} else if err := cleanBundles(ctx, w, cliPath, prefix); err != nil {
		errs = append(errs, fmt.Errorf("failed to clean bundles: %w", err))
	}
	if err := cleanApps(ctx, w, prefix, appSweepTimeout, appDeleteRetryInterval); err != nil {
		errs = append(errs, fmt.Errorf("failed to clean apps: %w", err))
	}
	return errors.Join(errs...)
}

// appSweepTimeout bounds the whole app sweep, including its requests. The Apps
// API refuses to delete an app that is still STARTING and was updated less than
// 20 minutes ago, and a run canceled mid-deploy leaves its apps starting.
const appSweepTimeout = 25 * time.Minute

const appDeleteRetryInterval = 30 * time.Second

// cleanApps deletes the apps this run created that cleanBundles left behind. A
// deploy saves its state remotely only after it applied every resource, so a
// test killed during an app create (a canceled or timed-out run) leaves apps the
// remote state doesn't list. They count toward the workspace's limit of 100 apps
// until the daily environment cleanup removes them.
func cleanApps(ctx context.Context, w *databricks.WorkspaceClient, prefix string, timeout, retryInterval time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	all, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) ([]apps.App, error) {
		return w.Apps.ListAll(ctx, apps.ListAppsRequest{})
	})
	if err != nil {
		return fmt.Errorf("cannot list apps: %w", err)
	}

	// The prefix is not at the start of the name: tests name their apps
	// app-$UNIQUE_NAME, bar-$UNIQUE_NAME and so on.
	var names []string
	for _, app := range all {
		if strings.Contains(app.Name, prefix) {
			names = append(names, app.Name)
		}
	}
	log.Infof(ctx, "app cleanup: found %d app(s) with prefix %q", len(names), prefix)

	// Capped like the destroys in cleanBundles, to stay under the workspace rate
	// limit. An app holds a slot only while its requests are sent, not while it
	// waits, so apps that can be deleted at once don't queue behind starting ones.
	const maxConcurrentRequests = 20
	slots := make(chan struct{}, maxConcurrentRequests)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed []string
	for _, name := range names {
		wg.Go(func() {
			if err := deleteApp(ctx, w, name, slots, retryInterval); err != nil {
				log.Warnf(ctx, "app delete failed: %s: %s", name, err)
				mu.Lock()
				failed = append(failed, name)
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	slices.Sort(failed)
	log.Infof(ctx, "app cleanup: deleted %d/%d app(s)", len(names)-len(failed), len(names))
	if len(failed) > 0 {
		return fmt.Errorf("failed to delete %d app(s): %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// deleteApp deletes the app. While the API refuses the delete because the app's
// compute is in a transitional state (most often STARTING), it waits and tries
// again until ctx is done. A gone app, or one being deleted, counts as deleted.
// It sends its requests while holding one of slots.
func deleteApp(ctx context.Context, w *databricks.WorkspaceClient, name string, slots chan struct{}, retryInterval time.Duration) error {
	waiting := false
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return fmt.Errorf("gave up before deleting: %w", ctx.Err())
		}
		retryAfter, err := tryDeleteApp(ctx, w, name)
		<-slots
		if err == nil || !retryAfter {
			return err
		}

		if !waiting {
			log.Warnf(ctx, "app %s compute is still settling: waiting until it can be deleted", name)
			waiting = true
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w (gave up waiting: %w)", err, ctx.Err())
		case <-time.After(retryInterval):
		}
	}
}

// tryDeleteApp sends a delete, repeated on transient errors. It reports
// whether a refused delete is worth trying again later: the API refuses it with
// a 400 while the compute is in a transitional state.
func tryDeleteApp(ctx context.Context, w *databricks.WorkspaceClient, name string) (bool, error) {
	for attempt := 0; ; attempt++ {
		err := retry.Delete(ctx, apierr.IsMissing, func(ctx context.Context) error {
			_, err := w.Apps.DeleteByName(ctx, name)
			return err
		})
		if err == nil || apierr.IsMissing(err) {
			return false, nil
		}
		if apiErr, ok := errors.AsType[*apierr.APIError](err); !ok || apiErr.StatusCode != http.StatusBadRequest {
			return false, err
		}

		app, getErr := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*apps.App, error) {
			return w.Apps.GetByName(ctx, name)
		})
		if apierr.IsMissing(getErr) {
			return false, nil
		}
		if getErr != nil {
			return false, fmt.Errorf("%w (reading the app failed: %w)", err, getErr)
		}
		var state apps.ComputeState
		if app.ComputeStatus != nil {
			state = app.ComputeStatus.State
		}
		switch state {
		case apps.ComputeStateDeleting:
			// A delete applied before its response was lost.
			return false, nil
		case apps.ComputeStateStarting, apps.ComputeStateUpdating, apps.ComputeStateStopping:
			// The API refuses deletes in each of these, and each ends by itself.
			return true, fmt.Errorf("%w (compute is %s)", err, state)
		default:
			// The compute left the state that refused the delete before the read
			// (ACTIVE, STOPPED, ERROR, or no compute status), so delete again at
			// once, as bundle destroy does after the compute settles. Refused
			// again outside a transitional state, it fails.
			if attempt == 0 {
				continue
			}
			return false, err
		}
	}
}

// cleanBundles finds every bundle this run deployed under the current user's
// ~/.bundle directory (identified by the run's prefix) and destroys each one.
func cleanBundles(ctx context.Context, w *databricks.WorkspaceClient, execPath, prefix string) error {
	start := time.Now()

	me, err := iamutil.GetCurrentUser(ctx, w)
	if err != nil {
		return fmt.Errorf("cannot resolve current user: %w", err)
	}

	// Tests deploy under the user's home .bundle by default, but some set
	// workspace.root_path under /Shared (e.g. resources/jobs/shared-root-path),
	// so sweep both. A "/Shared/..." root_path is normalized to "/Workspace/Shared/..."
	// by prependWorkspacePrefix, so the swept path uses that form.
	bundleRoots := []string{
		"/Workspace/Users/" + me.UserName + "/.bundle",
		"/Workspace/Shared/" + me.UserName + "/.bundle",
	}

	// The run's prefix always appears in the first path segment under .bundle
	// (the bundle name, or the leaf of a workspace.root_path override), so match
	// there and only descend into this run's subtrees. This avoids walking the
	// thousands of directories other runs may have leaked under .bundle.
	var roots []string
	var listErrs []error
	for _, bundleRoot := range bundleRoots {
		children, err := listChildDirs(ctx, w, bundleRoot)
		listErrs = append(listErrs, err)
		for _, child := range children {
			if strings.Contains(path.Base(child), prefix) {
				found, err := findDeploymentRoots(ctx, w, child)
				roots = append(roots, found...)
				listErrs = append(listErrs, err)
			}
		}
	}
	// A directory that could not be listed may hold deployments of this run, so
	// the sweep is incomplete; the deployments found are still destroyed.
	listErr := errors.Join(listErrs...)
	slices.Sort(roots)

	log.Infof(ctx, "bundle cleanup: found %d deployment(s) with prefix %q", len(roots), prefix)

	// Each destroy shells out to a separate `bundle destroy` (auth + state pull +
	// deletes), so run them concurrently. Each is network-bound (not CPU-bound),
	// so cap at a fixed 20 rather than by GOMAXPROCS: it parallelizes the API
	// waits while staying well under the workspace rate limit. This is
	// best-effort, not fail-fast: a failed destroy is recorded and the rest still
	// run, so a plain WaitGroup with a semaphore fits better than errgroup (whose
	// error short-circuit we would not use).
	const maxConcurrentDestroys = 20
	sem := make(chan struct{}, maxConcurrentDestroys)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed []string
	for _, root := range roots {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			log.Infof(ctx, "destroying %s", root)
			if out, err := destroyBundle(execPath, root); err != nil {
				log.Infof(ctx, "destroy failed: %s\n%s", root, out)
				mu.Lock()
				failed = append(failed, root)
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	slices.Sort(failed)
	log.Infof(ctx, "bundle cleanup: destroyed %d/%d deployment(s) in %s", len(roots)-len(failed), len(roots), time.Since(start))
	var destroyErr error
	if len(failed) > 0 {
		destroyErr = fmt.Errorf("failed to destroy %d deployment(s): %s", len(failed), strings.Join(failed, ", "))
	}
	return errors.Join(listErr, destroyErr)
}

// findDeploymentRoots walks the workspace tree under dir and returns the paths
// of bundle deployment roots. A directory is a deployment root when it contains
// a "state" or "files" child, which the bundle deploy writes beneath the
// resolved workspace.root_path. This works regardless of whether the root is
// the default ~/.bundle/<name>/<target> or a custom ~/.bundle/<...> override.
// It walks the whole tree even when a listing fails, and returns those errors.
func findDeploymentRoots(ctx context.Context, w *databricks.WorkspaceClient, dir string) ([]string, error) {
	children, err := listChildDirs(ctx, w, dir)
	var childDirs []string
	for _, child := range children {
		if base := path.Base(child); base == "state" || base == "files" {
			// dir is a deployment root; don't descend into its internals.
			return []string{dir}, nil
		}
		childDirs = append(childDirs, child)
	}

	var roots []string
	errs := []error{err}
	for _, child := range childDirs {
		found, err := findDeploymentRoots(ctx, w, child)
		roots = append(roots, found...)
		errs = append(errs, err)
	}
	return roots, errors.Join(errs...)
}

// listChildDirs returns the immediate subdirectory paths of dir. A missing dir
// (nothing was deployed under it) yields nil silently. The listing is repeated
// on transient errors; any other error is logged and returned.
func listChildDirs(ctx context.Context, w *databricks.WorkspaceClient, dir string) ([]string, error) {
	objects, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) ([]workspace.ObjectInfo, error) {
		return w.Workspace.ListAll(ctx, workspace.ListWorkspaceRequest{Path: dir})
	})
	if errors.Is(err, apierr.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		log.Warnf(ctx, "bundle cleanup incomplete, cannot list %s: %s", dir, err)
		return nil, fmt.Errorf("cannot list %s: %w", dir, err)
	}
	var dirs []string
	for _, o := range objects {
		if o.ObjectType == workspace.ObjectTypeDirectory {
			dirs = append(dirs, o.Path)
		}
	}
	return dirs, nil
}

// destroyBundle destroys the bundle deployed at rootPath using the CLI binary,
// returning the combined output and any error. It writes a throwaway
// databricks.yml pinning workspace.root_path to the deployment root; destroy
// pulls the remote state from there (auto-detecting the engine) and deletes the
// resources and files. The bundle name and target are placeholders because
// root_path fully determines the deployment location. --force-lock overrides a
// stale deployment lock left by a test that was killed mid-deploy; these are
// known-leaked bundles, so there is no concurrent deployment to conflict with.
func destroyBundle(execPath, rootPath string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "bundle-clean")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	databricksYML := "bundle:\n  name: cleanup\nworkspace:\n  root_path: " + rootPath + "\ntargets:\n  default: {}\n"
	if err := os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(databricksYML), 0o644); err != nil {
		return nil, err
	}

	cmd := exec.Command(execPath, "bundle", "destroy", "--target", "default", "--auto-approve", "--force-lock")
	cmd.Dir = dir
	cmd.Env = os.Environ()

	return cmd.CombinedOutput()
}
