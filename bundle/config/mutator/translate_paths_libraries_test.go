package mutator_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newLibraryFallbackBundle returns a bundle in <dir>/bundle with the sync root at <dir>,
// with one cluster whl library and one code_source_path.
func newLibraryFallbackBundle(dir, whl, codeSourcePath string) *bundle.Bundle {
	root := filepath.Join(dir, "bundle")
	return &bundle.Bundle{
		SyncRootPath:   dir,
		BundleRootPath: root,
		SyncRoot:       vfs.MustNew(dir),
		Config: config.Root{
			Workspace: config.Workspace{FilePath: "/bundle"},
			Resources: config.Resources{
				Clusters: map[string]*resources.Cluster{
					"cluster": {Libraries: []compute.Library{{Whl: whl}}},
				},
				Jobs: map[string]*resources.Job{
					"job": {JobSettings: jobs.JobSettings{
						Tasks: []jobs.Task{{
							TaskKey:       "train",
							AiRuntimeTask: &jobs.AiRuntimeTask{CodeSourcePath: codeSourcePath},
						}},
					}},
				},
			},
		},
	}
}

func applyLibraryFallback(t *testing.T, b *bundle.Bundle, mutators ...bundle.Mutator) diag.Diagnostics {
	diags := bundle.ApplySeq(t.Context(), b, mutators...)
	require.NoError(t, diags.Error())
	return diags
}

func TestLibraryFallbackUsesTheRawValueFromPython(t *testing.T) {
	dir := t.TempDir()
	testutil.Touch(t, dir, "dist", "pkg.whl")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "bundle", "resources"), 0o755))

	b := newLibraryFallbackBundle(dir, "dist/pkg.whl", "dist/pkg.whl")
	// Python code sets the value relative to the bundle root, after NormalizePaths.
	bundletest.SetLocation(b, "resources", []diag.Location{{File: filepath.Join(dir, "bundle", "resources", "resources.py")}})

	diags := applyLibraryFallback(t, b, mutator.TranslatePaths())
	require.Len(t, diags, 2)
	for _, d := range diags {
		assert.Equal(t, diag.Warning, d.Severity)
		assert.Equal(t, "dist/pkg.whl is resolved relative to the sync root, not to the bundle root", d.Summary)
		assert.Equal(t, "Change it to ../dist/pkg.whl. A future release will resolve it only relative to the bundle root.", d.Detail)
	}
	// Translated paths are relative to the sync root.
	assert.Equal(t, "./dist/pkg.whl", b.Config.Resources.Clusters["cluster"].Libraries[0].Whl)
	assert.Equal(t, "./dist/pkg.whl", b.Config.Resources.Jobs["job"].Tasks[0].AiRuntimeTask.CodeSourcePath)
}

func TestLibraryFallbackTreatsCodeSourcePathLiterally(t *testing.T) {
	dir := t.TempDir()
	// Only the old place has the file, and its name is not a glob of itself.
	testutil.Touch(t, dir, "code[1].tgz")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "bundle", "resources"), 0o755))

	b := newLibraryFallbackBundle(dir, "", "code[1].tgz")
	bundletest.SetLocation(b, "resources", []diag.Location{{File: filepath.Join(dir, "bundle", "resources", "resources.yml")}})

	diags := applyLibraryFallback(t, b, mutator.NormalizePaths(), mutator.TranslatePaths())
	require.Len(t, diags, 1)
	assert.Equal(t, "code[1].tgz is resolved relative to the sync root, not to the file where it is defined", diags[0].Summary)
	assert.Equal(t, "./code[1].tgz", b.Config.Resources.Jobs["job"].Tasks[0].AiRuntimeTask.CodeSourcePath)
}

func TestLibraryFallbackRewritesValuesFromJSONIncludes(t *testing.T) {
	dir := t.TempDir()
	testutil.Touch(t, dir, "bundle", "dist", "pkg.whl")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "bundle", "resources"), 0o755))

	// Written for the old resolution, relative to the bundle root, in an included JSON file.
	b := newLibraryFallbackBundle(dir, "./dist/pkg.whl", "./dist/pkg.whl")
	b.SyncRootPath = filepath.Join(dir, "bundle")
	b.SyncRoot = vfs.MustNew(b.SyncRootPath)
	bundletest.SetLocation(b, "resources", []diag.Location{{File: filepath.Join(dir, "bundle", "resources", "resources.json")}})

	diags := applyLibraryFallback(t, b, mutator.NormalizePaths(), mutator.TranslatePaths())
	require.Len(t, diags, 2)
	for _, d := range diags {
		assert.Equal(t, "dist/pkg.whl is resolved relative to the bundle root, not to the file where it is defined", d.Summary)
	}
	assert.Equal(t, "./dist/pkg.whl", b.Config.Resources.Clusters["cluster"].Libraries[0].Whl)
	assert.Equal(t, "./dist/pkg.whl", b.Config.Resources.Jobs["job"].Tasks[0].AiRuntimeTask.CodeSourcePath)
}
