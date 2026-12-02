// Package main implements a standalone bundle cleanup program. It is invoked as a
// separate always()-triggered workflow job (see cli-isolated-tests.yml in
// databricks-eng/eng-dev-ecosystem) so it runs even when a test job times out or
// is cancelled — unlike a t.Cleanup, which go test skips in those cases.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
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
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// ciRunID matches a valid GITHUB_RUN_ID (same cap as acceptance_test.go).
var ciRunID = regexp.MustCompile(`^[0-9]{1,11}$`)

func main() {
	ctx := context.Background()
	var cliPath string
	flag.StringVar(&cliPath, "cli", "", "path to databricks CLI binary (required)")
	flag.Parse()

	// A non-zero exit lets the caller tell an incomplete sweep from a clean one.
	if err := run(ctx, cliPath); err != nil {
		log.Errorf(ctx, "bundle cleanup failed: %s", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cliPath string) error {
	if cliPath == "" {
		return errors.New("-cli: path to databricks CLI binary is required")
	}
	runID := env.Get(ctx, "GITHUB_RUN_ID")
	if !ciRunID.MatchString(runID) {
		return fmt.Errorf("GITHUB_RUN_ID %q is not a valid run id (must be 1-11 digits)", runID)
	}
	return cleanBundles(ctx, cliPath, "ci"+runID+"x")
}

// cleanBundles finds every bundle this run deployed under the current user's
// ~/.bundle directory (identified by the run's prefix) and destroys each one.
func cleanBundles(ctx context.Context, execPath, prefix string) error {
	start := time.Now()

	w, err := databricks.NewWorkspaceClient()
	if err != nil {
		return fmt.Errorf("cannot create workspace client: %w", err)
	}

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
	// A listing failure still lets the rest of the sweep run, but fails the result.
	var roots []string
	var errs []error
	for _, bundleRoot := range bundleRoots {
		children, err := listChildDirs(ctx, w, bundleRoot)
		if err != nil {
			errs = append(errs, err)
		}
		for _, child := range children {
			if strings.Contains(path.Base(child), prefix) {
				found, err := findDeploymentRoots(ctx, w, child)
				roots = append(roots, found...)
				if err != nil {
					errs = append(errs, err)
				}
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
		errs = append(errs, fmt.Errorf("failed to destroy %d deployment(s): %s", len(failed), strings.Join(failed, ", ")))
	}
	return errors.Join(errs...)
}

// findDeploymentRoots walks the workspace tree under dir and returns the paths
// of bundle deployment roots. A directory is a deployment root when it contains
// a "state" or "files" child, which the bundle deploy writes beneath the
// resolved workspace.root_path. This works regardless of whether the root is
// the default ~/.bundle/<name>/<target> or a custom ~/.bundle/<...> override.
// Listing errors are joined into the returned error; the rest of the tree is
// still walked.
func findDeploymentRoots(ctx context.Context, w *databricks.WorkspaceClient, dir string) ([]string, error) {
	children, err := listChildDirs(ctx, w, dir)
	if err != nil {
		return nil, err
	}
	var childDirs []string
	for _, child := range children {
		if base := path.Base(child); base == "state" || base == "files" {
			// dir is a deployment root; don't descend into its internals.
			return []string{dir}, nil
		}
		childDirs = append(childDirs, child)
	}

	var roots []string
	var errs []error
	for _, child := range childDirs {
		found, err := findDeploymentRoots(ctx, w, child)
		roots = append(roots, found...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return roots, errors.Join(errs...)
}

// listChildDirs returns the immediate subdirectory paths of dir. A missing dir
// (nothing was deployed under it) yields no error.
func listChildDirs(ctx context.Context, w *databricks.WorkspaceClient, dir string) ([]string, error) {
	objects, err := w.Workspace.ListAll(ctx, workspace.ListWorkspaceRequest{Path: dir})
	if errors.Is(err, apierr.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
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
