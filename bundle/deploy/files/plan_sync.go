package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/sync"
)

type planSync struct {
	planFile os.FileInfo
}

func (m *planSync) Name() string {
	return "files.PlanSync"
}

// Apply registers the node and sets b.Files to the files it syncs, which deploy.StateUpdate
// records once the apply synced them.
func (m *planSync) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// An immutable folder deployment uploads the files in its snapshot, and a source-linked one
	// doesn't copy them.
	if b.IsImmutableFolder() || b.IsSourceLinkedDeployment() {
		return nil
	}

	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return diag.FromErr(err)
	}
	files, err := sync.SyncedFiles(ctx, *opts)
	if err != nil {
		return diag.FromErr(err)
	}
	hash, err := sync.HashFiles(ctx, opts.LocalRoot, withoutPlanFile(b, files, m.planFile))
	if err != nil {
		return diag.FromErr(err)
	}

	b.Files = files
	if b.Config.Resources.Files == nil {
		b.Config.Resources.Files = make(map[string]*resources.Files)
	}
	b.Config.Resources.Files[resources.FilesResourceKey] = &resources.Files{
		RemotePath:  b.Config.Workspace.FilePath,
		ContentHash: hash,
	}
	return nil
}

// withoutPlanFile leaves the plan file out of the files to hash. "bundle plan -o json > plan.json"
// in the bundle's directory writes the plan into the files it hashes, empty while it hashes them
// and filled once it is done, so "bundle deploy --plan plan.json" would otherwise always find the
// files changed. The sync still uploads the plan file, as it uploads any other file.
func withoutPlanFile(b *bundle.Bundle, files []fileset.File, planFile os.FileInfo) []fileset.File {
	if planFile == nil || !planFile.Mode().IsRegular() {
		return files
	}
	return slices.DeleteFunc(slices.Clone(files), func(f fileset.File) bool {
		// Compare sizes first, so that only the few files the plan file could be are read.
		if size, ok := f.Size(); !ok || size != planFile.Size() {
			return false
		}
		info, err := os.Stat(filepath.Join(b.SyncRootPath, filepath.FromSlash(f.Relative)))
		return err == nil && os.SameFile(info, planFile)
	})
}

// PlanSync returns a mutator that registers resources.internal_files.bundle, the node whose
// create or update syncs the bundle's files to workspace.file_path, so plan and deploy show
// and apply the sync like any resource. planFile is the plan the command writes or deploys, if
// it is a file; its content is left out of the node's content hash.
func PlanSync(planFile os.FileInfo) bundle.Mutator {
	return &planSync{planFile: planFile}
}
