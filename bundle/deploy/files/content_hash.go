package files

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/sync"
)

// ContentHash returns the hash the bundle's files node records: [sync.ContentHash] over the files
// the deploy syncs and over the local artifact files it uploads, the keys of libs, which
// phases.Build returns. The artifacts exist once the build ran. A file at the slash-separated path
// ignore, relative to the sync root, such as a plan file the command writes, is left out; pass ""
// for none.
//
//deadcode:allow the deploy registers the files node with this hash; until then only tests call it.
func ContentHash(ctx context.Context, b *bundle.Bundle, libs map[string][]libraries.LocationToUpdate, ignore string) (string, error) {
	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return "", err
	}
	files, err := sync.SyncedFiles(ctx, *opts)
	if err != nil {
		return "", err
	}
	if ignore != "" {
		files = slices.DeleteFunc(files, func(f fileset.File) bool { return f.Relative == ignore })
	}
	return sync.HashFiles(ctx, opts.LocalRoot, files, slices.Sorted(maps.Keys(libs)))
}
