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
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// ciRunID matches a valid GITHUB_RUN_ID (same cap as acceptance_test.go).
var ciRunID = regexp.MustCompile(`^[0-9]{1,11}$`)

func main() {
	ctx := context.Background()
	var cliPath string
	flag.StringVar(&cliPath, "cli", "", "path to databricks CLI binary (required)")
	flag.Parse()

	if cliPath == "" {
		log.Errorf(ctx, "-cli: path to databricks CLI binary is required")
		return
	}

	runID := env.Get(ctx, "GITHUB_RUN_ID")
	if !ciRunID.MatchString(runID) {
		// Without a run id the prefix would match other runs' resources.
		log.Errorf(ctx, "GITHUB_RUN_ID %q is not a valid run id (must be 1-11 digits)", runID)
		return
	}
	prefix := "ci" + runID + "x"

	w, err := databricks.NewWorkspaceClient()
	if err != nil {
		log.Errorf(ctx, "cannot create workspace client: %s", err)
		return
	}

	if err := cleanBundles(ctx, w, cliPath, prefix); err != nil {
		log.Errorf(ctx, "failed to clean bundles: %s", err)
	}
	if err := cleanApps(ctx, w, prefix, appDeleteTimeout, appDeleteRetryInterval); err != nil {
		log.Errorf(ctx, "failed to clean apps: %s", err)
	}
}

// appDeleteTimeout bounds how long cleanApps keeps trying to delete one app. The
// Apps API refuses to delete an app that is still starting until it has been
// starting for 20 minutes, and a run canceled mid-deploy leaves its apps starting.
const appDeleteTimeout = 25 * time.Minute

const appDeleteRetryInterval = 30 * time.Second

// cleanApps deletes the apps this run created that the bundle destroys above
// left behind. A deploy saves its state remotely only after it applied every
// resource, so a test killed during an app create (a canceled or timed-out run)
// leaves apps the remote state doesn't list. They count toward the workspace's
// limit of 100 apps until the daily environment cleanup removes them.
func cleanApps(ctx context.Context, w *databricks.WorkspaceClient, prefix string, timeout, retryInterval time.Duration) error {
	all, err := w.Apps.ListAll(ctx, apps.ListAppsRequest{})
	if err != nil {
		return fmt.Errorf("cannot list apps: %w", err)
	}

	var names []string
	for _, app := range all {
		if strings.Contains(app.Name, prefix) {
			names = append(names, app.Name)
		}
	}
	log.Infof(ctx, "app cleanup: found %d app(s) with prefix %q", len(names), prefix)

	// Capped like the destroys above, to stay under the workspace rate limit.
	const maxConcurrentDeletes = 20
	sem := make(chan struct{}, maxConcurrentDeletes)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed []string
	for _, name := range names {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			if err := deleteApp(ctx, w, name, timeout, retryInterval); err != nil {
				log.Infof(ctx, "app delete failed: %s: %s", name, err)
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

// deleteApp deletes the app, repeating the request while the API refuses it
// with a 400 (an app that is still starting), until it succeeds, the app is
// gone or being deleted, or the timeout passes.
func deleteApp(ctx context.Context, w *databricks.WorkspaceClient, name string, timeout, retryInterval time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		_, err := w.Apps.DeleteByName(ctx, name)
		if err == nil || apierr.IsMissing(err) {
			return nil
		}
		if apiErr, ok := errors.AsType[*apierr.APIError](err); !ok || apiErr.StatusCode != http.StatusBadRequest {
			return err
		}
		// A delete applied before its response was lost leaves the app deleting,
		// and the API refuses to delete it again.
		app, getErr := w.Apps.GetByName(ctx, name)
		if apierr.IsMissing(getErr) || (getErr == nil && app.ComputeStatus != nil && app.ComputeStatus.State == apps.ComputeStateDeleting) {
			return nil
		}
		if time.Now().Add(retryInterval).After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryInterval):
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
	for _, bundleRoot := range bundleRoots {
		for _, child := range listChildDirs(ctx, w, bundleRoot) {
			if strings.Contains(path.Base(child), prefix) {
				roots = append(roots, findDeploymentRoots(ctx, w, child)...)
			}
		}
	}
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
	if len(failed) > 0 {
		return fmt.Errorf("failed to destroy %d deployment(s): %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// findDeploymentRoots walks the workspace tree under dir and returns the paths
// of bundle deployment roots. A directory is a deployment root when it contains
// a "state" or "files" child, which the bundle deploy writes beneath the
// resolved workspace.root_path. This works regardless of whether the root is
// the default ~/.bundle/<name>/<target> or a custom ~/.bundle/<...> override.
func findDeploymentRoots(ctx context.Context, w *databricks.WorkspaceClient, dir string) []string {
	var childDirs []string
	for _, child := range listChildDirs(ctx, w, dir) {
		if base := path.Base(child); base == "state" || base == "files" {
			// dir is a deployment root; don't descend into its internals.
			return []string{dir}
		}
		childDirs = append(childDirs, child)
	}

	var roots []string
	for _, child := range childDirs {
		roots = append(roots, findDeploymentRoots(ctx, w, child)...)
	}
	return roots
}

// listChildDirs returns the immediate subdirectory paths of dir. A missing dir
// (nothing was deployed under it) yields nil silently; any other listing error
// is logged loudly but does not stop the overall sweep.
func listChildDirs(ctx context.Context, w *databricks.WorkspaceClient, dir string) []string {
	objects, err := w.Workspace.ListAll(ctx, workspace.ListWorkspaceRequest{Path: dir})
	if err != nil {
		if !errors.Is(err, apierr.ErrNotFound) {
			log.Infof(ctx, "WARNING: bundle cleanup incomplete, cannot list %s: %s", dir, err)
		}
		return nil
	}
	var dirs []string
	for _, o := range objects {
		if o.ObjectType == workspace.ObjectTypeDirectory {
			dirs = append(dirs, o.Path)
		}
	}
	return dirs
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
