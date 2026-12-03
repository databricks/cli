package sync

import (
	"context"
	"errors"
	"io/fs"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"golang.org/x/sync/errgroup"
)

// Maximum number of concurrent requests during sync.
const MaxRequestsInFlight = 20

// Delete the specified path.
func (s *Sync) applyDelete(ctx context.Context, remoteName string) error {
	s.notifyProgress(ctx, EventActionDelete, remoteName, 0.0)

	if !s.DryRun {
		err := s.filer.Delete(ctx, remoteName)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}

	s.notifyProgress(ctx, EventActionDelete, remoteName, 1.0)
	return nil
}

// Remove the directory at the specified path.
func (s *Sync) applyRmdir(ctx context.Context, remoteName string) error {
	if !s.DryRun {
		err := s.filer.Delete(ctx, remoteName)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			// Directory deletion is opportunistic, so we don't fail the sync,
			// but we must not report a directory that is still there as deleted.
			switch {
			case ctx.Err() != nil:
				// The sync is being cancelled. The snapshot does not track
				// directories; groupRunParallel fails the run if later work is skipped.
				log.Debugf(ctx, "error removing directory %s: %s", remoteName, err)
			case filer.IsDirectoryNotEmpty(err):
				// A directory that holds a protected path is expected to stay.
				if holdsProtectedPath(remoteName, s.ProtectedPaths) {
					log.Debugf(ctx, "error removing directory %s: %s", remoteName, err)
				} else {
					log.Warnf(ctx, "Remote directory %s was not deleted because it is not empty", remoteName)
				}
			default:
				log.Warnf(ctx, "Failed to delete remote directory %s: %s", remoteName, err)
			}
			return nil
		}
	}

	// Progress is reported only after the outcome is known, so that a directory
	// that stays has no unfinished delete in the event stream.
	s.notifyProgress(ctx, EventActionDelete, remoteName, 0.0)
	s.notifyProgress(ctx, EventActionDelete, remoteName, 1.0)
	return nil
}

// Create a directory at the specified path.
func (s *Sync) applyMkdir(ctx context.Context, localName string) error {
	s.notifyProgress(ctx, EventActionPut, localName, 0.0)

	if !s.DryRun {
		err := s.filer.Mkdir(ctx, localName)
		if err != nil {
			return err
		}
	}

	s.notifyProgress(ctx, EventActionPut, localName, 1.0)
	return nil
}

// Perform a PUT of the specified local path.
func (s *Sync) applyPut(ctx context.Context, localName string) error {
	s.notifyProgress(ctx, EventActionPut, localName, 0.0)

	if !s.DryRun {
		localFile, err := s.LocalRoot.Open(localName)
		if err != nil {
			return err
		}

		defer localFile.Close()

		opts := []filer.WriteMode{filer.CreateParentDirectories, filer.OverwriteIfExists}
		err = s.filer.Write(ctx, localName, localFile, opts...)
		if err != nil {
			return err
		}
	}

	s.notifyProgress(ctx, EventActionPut, localName, 1.0)
	return nil
}

// groupRunSingle schedules fn for path and reports false if it skipped path
// because ctx is already cancelled.
func groupRunSingle(ctx context.Context, group *errgroup.Group, fn func(context.Context, string) error, path string) bool {
	// Return early if the context has already been cancelled.
	select {
	case <-ctx.Done():
		return false
	default:
		// Proceed.
	}

	group.Go(func() error {
		return fn(ctx, path)
	})
	return true
}

func groupRunParallel(ctx context.Context, paths []string, fn func(context.Context, string) error) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(MaxRequestsInFlight)

	skipped := false
	for _, path := range paths {
		if !groupRunSingle(groupCtx, group, fn, path) {
			skipped = true
			break
		}
	}

	// Wait for goroutines to finish and return first non-nil error return if any.
	err := group.Wait()
	if err != nil || !skipped {
		return err
	}

	// Without an error from fn, a path is skipped only when ctx is cancelled.
	// Report it, so that RunOnce does not save a snapshot that records it.
	return ctx.Err()
}

func (s *Sync) applyDiff(ctx context.Context, d diff) error {
	var err error

	// Delete files in parallel.
	err = groupRunParallel(ctx, d.delete, s.applyDelete)
	if err != nil {
		return err
	}

	// Delete directories ordered by depth from leaf to root.
	for _, group := range d.groupedRmdir() {
		err = groupRunParallel(ctx, group, s.applyRmdir)
		if err != nil {
			return err
		}
	}

	// Create directories (leafs only because intermediates are created automatically).
	for _, group := range d.groupedMkdir() {
		err = groupRunParallel(ctx, group, s.applyMkdir)
		if err != nil {
			return err
		}
	}

	// Put files in parallel.
	err = groupRunParallel(ctx, d.put, s.applyPut)

	return err
}
