package files

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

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

func (m *planSync) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// An immutable folder deployment uploads the files in its snapshot, and a source-linked one
	// doesn't copy them.
	if b.IsImmutableFolder() || b.IsSourceLinkedDeployment() {
		return nil
	}
	// The deployment metadata service has no type for the node yet (see dms.FilesStateKey), so
	// where it holds the state, the node would be planned as a create on every deploy.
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

	if b.Config.Resources.Files == nil {
		b.Config.Resources.Files = make(map[string]*resources.Files)
	}
	b.Config.Resources.Files[resources.FilesResourceKey] = &resources.Files{
		RemotePath:  b.Config.Workspace.FilePath,
		ContentHash: hash,
	}
	return nil
}

// PlanSync returns a mutator that registers resources.internal_files.bundle, the node that
// records the hash of the files the deploy uploads, so plan shows when they changed. The node
// uploads nothing: files.Upload does, as before the node existed.
//
// The content hash leaves out saved plans in the bundle's directory, as written by
// "bundle plan -o json > plan.json": every plan rewrites them, so they would make every plan
// differ from the deployed one. It leaves out each file that holds a plan, and planFile, the file
// "bundle plan -o json" writes its own output to, which is still empty while it hashes and holds
// a plan once it is done, so the deploy leaves it out too. They are still uploaded like any
// other file.
func PlanSync(planFile os.FileInfo) bundle.Mutator {
	return &planSync{planFile: planFile}
}

func withoutPlanFile(b *bundle.Bundle, files []fileset.File, planFile os.FileInfo) []fileset.File {
	return slices.DeleteFunc(slices.Clone(files), func(f fileset.File) bool {
		return isFile(b, f, planFile) || holdsPlan(b, f)
	})
}

// isFile reports whether f is the file planFile describes.
func isFile(b *bundle.Bundle, f fileset.File, planFile os.FileInfo) bool {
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

// planPrefix starts every plan "bundle plan -o json" writes (see deployplan.Plan), once its
// whitespace is removed.
const planPrefix = `{"plan_version":`

// holdsPlan reports whether f starts like a plan, reading only its start. The hash reads every
// file whole anyway.
func holdsPlan(b *bundle.Bundle, f fileset.File) bool {
	r, err := os.Open(filepath.Join(b.SyncRootPath, filepath.FromSlash(f.Relative)))
	if err != nil {
		return false
	}
	defer r.Close()
	head := make([]byte, 64)
	n, _ := io.ReadFull(r, head)
	compact := strings.Join(strings.Fields(string(head[:n])), "")
	return strings.HasPrefix(compact, planPrefix)
}
