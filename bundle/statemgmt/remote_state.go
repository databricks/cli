package statemgmt

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deploy"
)

// HasRemoteState reports whether the pull found a state file at state_path.
func (s *StateDesc) HasRemoteState() bool {
	for _, state := range s.AllStates {
		if !state.IsLocal {
			return true
		}
	}
	return false
}

func (s *StateDesc) remoteState(path string) *StateDesc {
	for _, state := range s.AllStates {
		if !state.IsLocal && state.SourcePath == path {
			return state
		}
	}
	return nil
}

func remoteStatePaths(ctx context.Context, b *bundle.Bundle) []string {
	direct, _ := b.StateFilenameDirect(ctx)
	terraform, _ := b.StateFilenameTerraform(ctx)
	return []string{direct, terraform}
}

// CheckRemoteStateUnchanged reads the state files at state_path again and fails when one of them
// differs from what the pull read. The pull runs before the deploy lock is taken, so a deploy can
// finish in between; called under the lock, this keeps a command from acting on the older state.
func CheckRemoteStateUnchanged(ctx context.Context, b *bundle.Bundle, pulled *StateDesc) error {
	f, err := deploy.StateFiler(ctx, b)
	if err != nil {
		return err
	}
	paths := remoteStatePaths(ctx, b)
	current := make([]*StateDesc, len(paths))
	errs := make([]error, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() {
			current[i], errs[i] = _filerRead(ctx, f, path)
		})
	}
	wg.Wait()
	for i, path := range paths {
		if errs[i] != nil {
			return fmt.Errorf("reading %s: %w", path, errs[i])
		}
		before, now := pulled.remoteState(path), current[i]
		if (before == nil) != (now == nil) || (now != nil && (now.Serial != before.Serial || now.Lineage != before.Lineage)) {
			return fmt.Errorf("the deployment state at %s changed after it was read, likely by a concurrent deploy; run the command again", b.Config.Workspace.StatePath)
		}
	}
	return nil
}

// DeleteRemoteState deletes the state files at state_path that the pull found, for a deployment
// whose state_path is not removed along with its root_path. CheckRemoteStateUnchanged has
// confirmed that set under the lock, and destroy writes no remote state after it. The files go in
// order of serial, the newest last: if a delete fails, the remote state left is the newest one
// destroy acted on, never an older state (such as a terraform state a migration superseded) that a
// later command would take for the deployment.
func DeleteRemoteState(ctx context.Context, b *bundle.Bundle, pulled *StateDesc) error {
	f, err := deploy.StateFiler(ctx, b)
	if err != nil {
		return err
	}
	// AllStates is sorted by serial, oldest first.
	for _, state := range pulled.AllStates {
		if state.IsLocal {
			continue
		}
		err := f.Delete(ctx, state.SourcePath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("deleting %s: %w", state.SourcePath, err)
		}
	}
	return nil
}
