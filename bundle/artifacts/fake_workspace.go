package artifacts

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/fakeworkspace"
)

// checkFakeWorkspaceOutputs rejects, in fake workspace mode, an artifact that is built in or writes
// to the local state of a real deployment. Outside that mode the state directory is the deployment's
// own, inside it a build there would change the real state.
func checkFakeWorkspaceOutputs(ctx context.Context, b *bundle.Bundle) error {
	if !fakeworkspace.GetMode(ctx).Enabled {
		return nil
	}
	roots := b.RealLocalStateRoots(ctx)
	for _, name := range slices.Sorted(maps.Keys(b.Config.Artifacts)) {
		a := b.Config.Artifacts[name]
		paths := []string{a.Path}
		for _, f := range a.Files {
			paths = append(paths, f.Source)
		}
		for _, p := range paths {
			if p == "" {
				continue
			}
			for _, root := range roots {
				if isWithin(root, p) {
					return fmt.Errorf("fake workspace mode: artifact %q uses %s, inside %s, which holds the local state of real deployments; move the artifact's path out of it", name, p, root)
				}
			}
		}
	}
	return nil
}

// isWithin reports whether path is root or below it. Both are made absolute; symbolic links are not
// resolved.
func isWithin(root, path string) bool {
	root, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
