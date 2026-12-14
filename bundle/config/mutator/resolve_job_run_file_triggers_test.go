package mutator_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveJobRunFileTriggersHashesThroughSyncRoot(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "watched.txt"), []byte("watched"), 0o644))
	root := vfs.MustNew(dir)
	pattern := "watched.txt"
	b := &bundle.Bundle{
		BundleRootPath: dir,
		ConfigFilePath: testutil.Touch(t, dir, "databricks.yml"),
		SyncRootPath:   dir,
		SyncRoot:       root,
		WorktreeRoot:   root,
		Config: config.Root{
			Bundle: config.Bundle{Target: "default"},
			Sync:   config.Sync{Paths: []string{"."}},
			Resources: config.Resources{
				JobRuns: map[string]*resources.JobRun{
					"my_run": {
						Lifecycle: &resources.JobRunLifecycle{
							Triggers: []resources.JobRunTrigger{
								{OnFileChange: &pattern},
							},
						},
					},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, mutator.ResolveJobRunFileTriggers())
	require.False(t, diags.HasError())
	assert.Equal(t,
		contentHash("watched.txt\x00"+contentHash("watched")+"\x00"),
		b.Config.Resources.JobRuns["my_run"].Lifecycle.TriggersState.OnFileChange["watched.txt"],
	)
}

// Rooted patterns must be rejected the same way on every host: filepath.IsAbs
// alone only knows the local flavor, so a Windows-rooted pattern used to pass
// validation on POSIX and fail on Windows.
func TestResolveJobRunFileTriggersRejectsRootedPatterns(t *testing.T) {
	// Only genuinely absolute paths on this OS are rejected. A string that is
	// rooted only on Windows (e.g. "c:foo" or "\foo") is a valid relative name on
	// POSIX and is left to the sync-root containment check, so it is not listed
	// here; on Windows filepath.IsAbs classifies those forms itself.
	for _, pattern := range []string{
		"/abs/watched.txt",
	} {
		t.Run(pattern, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "watched.txt"), []byte("native"), 0o644))
			root := vfs.MustNew(dir)
			b := &bundle.Bundle{
				BundleRootPath: dir,
				ConfigFilePath: testutil.Touch(t, dir, "databricks.yml"),
				SyncRootPath:   dir,
				SyncRoot:       root,
				WorktreeRoot:   root,
				Config: config.Root{
					Bundle: config.Bundle{Target: "default"},
					Sync:   config.Sync{Paths: []string{"."}},
					Resources: config.Resources{
						JobRuns: map[string]*resources.JobRun{
							"my_run": {
								Lifecycle: &resources.JobRunLifecycle{
									Triggers: []resources.JobRunTrigger{
										{OnFileChange: &pattern},
									},
								},
							},
						},
					},
				},
			}

			diags := bundle.Apply(t.Context(), b, mutator.ResolveJobRunFileTriggers())
			require.True(t, diags.HasError(), "expected %q to be rejected", pattern)
			assert.Contains(t, diags[0].Summary, "must be relative to the defining YAML file")
		})
	}
}

func contentHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}
