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
	// The deployment metadata service has no type for the node yet (see dms.FilesStateKey), so
	// where it holds the state, the node would be planned as a create on every deploy. The deploy
	// uploads the files with files.Upload instead.
	if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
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

// PlanSync returns a mutator that registers resources.internal_files.bundle, the node whose
// create or update syncs the bundle's files to workspace.file_path, so plan and deploy show
// and apply the sync like any resource.
//
// planFile is the plan "bundle plan" writes, if it is a file, which the content hash leaves out:
// "bundle plan -o json > plan.json" in the bundle's directory writes the plan into the files it
// plans, empty while it hashes them. The deploy passes nil, so the hash it records covers every
// file it syncs.
func PlanSync(planFile os.FileInfo) bundle.Mutator {
	return &planSync{planFile: planFile}
}

// ContentHashWithoutPlan is the content hash of the files PlanSync registered, leaving out
// planFile, as "bundle plan" did when it wrote it. A deploy of that plan compares it with the
// plan's hash.
func ContentHashWithoutPlan(ctx context.Context, b *bundle.Bundle, planFile os.FileInfo) (string, error) {
	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return "", err
	}
	return sync.HashFiles(ctx, opts.LocalRoot, withoutPlanFile(b, b.Files, planFile))
}

// GetSyncOptionsWithoutPlan is GetSyncOptions with planFile excluded, when it is one of the
// synced files, for "bundle plan" to tell whether files other than its own output still need a sync.
func GetSyncOptionsWithoutPlan(ctx context.Context, b *bundle.Bundle, planFile os.FileInfo) (*sync.SyncOptions, error) {
	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return nil, err
	}
	for _, f := range b.Files {
		if isPlanFile(b, f, planFile) {
			// A leading slash anchors the gitignore-style pattern at the sync root.
			opts.Exclude = append(slices.Clone(opts.Exclude), "/"+f.Relative)
			break
		}
	}
	return opts, nil
}

func withoutPlanFile(b *bundle.Bundle, files []fileset.File, planFile os.FileInfo) []fileset.File {
	return slices.DeleteFunc(slices.Clone(files), func(f fileset.File) bool {
		return isPlanFile(b, f, planFile)
	})
}

func isPlanFile(b *bundle.Bundle, f fileset.File, planFile os.FileInfo) bool {
	if planFile == nil || !planFile.Mode().IsRegular() {
		return false
	}
	// Compare sizes first, so that only the few files the plan file could be are opened.
	if size, ok := f.Size(); !ok || size != planFile.Size() {
		return false
	}
	info, err := os.Stat(filepath.Join(b.SyncRootPath, filepath.FromSlash(f.Relative)))
	return err == nil && os.SameFile(info, planFile)
}
