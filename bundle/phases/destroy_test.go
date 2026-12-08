package phases

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// -qq hides the listing of resources about to be deleted only because --auto-approve
// makes it informational. Without --auto-approve the user is about to consent to the
// deletion and must see it, at any -q level. Prompting requires a TTY, which acceptance
// tests do not have (destroy errors out before this point), so it is covered here; the
// --auto-approve levels are covered by acceptance/bundle/deploy/quiet-levels.
func TestApprovalForDestroyQuietWhilePrompting(t *testing.T) {
	plan := &deployplan.Plan{
		Plan: map[string]*deployplan.PlanEntry{
			"resources.jobs.my_job": {ID: "1", Action: deployplan.Delete},
		},
	}

	stderr := &bytes.Buffer{}
	// "y" answers the prompt; cmdio panics reading from a nil stdin.
	ctx := cmdio.InContext(t.Context(),
		cmdio.NewIO(t.Context(), flags.OutputText, strings.NewReader("y\n"), io.Discard, stderr, "", ""))

	b := &bundle.Bundle{Quiet: bundle.QuietAll}
	b.Config.Workspace.RootPath = "/Workspace/Users/me/.bundle/x"

	approved, err := approvalForDestroy(ctx, b, plan)
	require.NoError(t, err)
	assert.True(t, approved)

	assert.Contains(t, stderr.String(), "The following resources will be deleted:")
	assert.Contains(t, stderr.String(), "resources.jobs.my_job")
	assert.Contains(t, stderr.String(), b.Config.Workspace.RootPath)
}

func TestDestroySummaryDeleteOutcomes(testingT *testing.T) {
	for _, test := range []struct {
		name  string
		entry deployplan.PlanEntry
		want  string
	}{
		{
			name: "deleted",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Applied:   true,
				Deleted:   true,
			},
			want: "Destroy: 1 deleted\n",
		},
		{
			name: "already missing",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Applied:   true,
			},
			want: "Destroy: 0 deleted\n",
		},
		{
			name: "uncounted recovery is neither unbound nor failed",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Applied:   true,
			},
			want: "Destroy: 0 deleted\n",
		},
		{
			name: "unbound is not also deleted",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Applied:   true,
				Deleted:   true,
				Unbound:   true,
			},
			want: "Destroy: 0 deleted, 1 removed from state\n",
		},
		{
			name: "failed is not also unbound or deleted",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Deleted:   true,
				Unbound:   true,
			},
			want: "Destroy: 0 deleted, 1 failed\n",
		},
		{
			name: "unattempted is not unbound or deleted",
			entry: deployplan.PlanEntry{
				Action:  deployplan.Delete,
				Deleted: true,
				Unbound: true,
			},
			want: "Destroy: 0 deleted\n",
		},
	} {
		testingT.Run(test.name, func(testingT *testing.T) {
			var output bytes.Buffer
			ctx := logdiag.InitContext(testingT.Context())
			ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, io.Discard, &output, cmdio.TestOptions{}))
			plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.jobs.my_job": &test.entry}}

			logDestroySummary(ctx, &bundle.Bundle{}, plan)

			assert.Equal(testingT, test.want, output.String())
		})
	}
}

func TestDestroySummaryErrorGate(t *testing.T) {
	tests := []struct {
		name     string
		entries  map[string]*deployplan.PlanEntry
		hasError bool
		quiet    bundle.QuietLevel
		want     string
	}{
		{
			name: "empty successful destroy",
			want: "Destroy: 0 deleted\n",
		},
		{
			name:     "empty destroy cleanup error",
			hasError: true,
			want:     "Destroy: 0 deleted\n",
		},
		{
			name: "nonempty pregraph error",
			entries: map[string]*deployplan.PlanEntry{
				"resources.jobs.foo": {Action: deployplan.Delete},
			},
			hasError: true,
		},
		{
			name: "attempted failure",
			entries: map[string]*deployplan.PlanEntry{
				"resources.jobs.foo": {Action: deployplan.Delete, Attempted: true},
			},
			hasError: true,
			want:     "Destroy: 0 deleted, 1 failed\n",
		},
		{
			name: "partial success",
			entries: map[string]*deployplan.PlanEntry{
				"resources.jobs.foo": {Action: deployplan.Delete, Attempted: true},
				"resources.jobs.bar": {Action: deployplan.Delete, Attempted: true, Applied: true, Deleted: true},
			},
			hasError: true,
			want:     "Destroy: 1 deleted, 1 failed\n",
		},
		{
			name:     "quiet empty cleanup error",
			hasError: true,
			quiet:    bundle.QuietAll,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &output, cmdio.TestOptions{}))
			ctx = logdiag.InitContext(ctx)
			logdiag.SetCollect(ctx, true)
			if test.hasError {
				logdiag.LogError(ctx, errors.New("cleanup failed"))
			}
			logDestroySummary(ctx, &bundle.Bundle{Quiet: test.quiet}, &deployplan.Plan{Plan: test.entries})
			assert.Equal(t, test.want, output.String())
			assert.Equal(t, test.hasError, logdiag.HasError(ctx))
		})
	}
}

func TestRemoveEmptyDirs(t *testing.T) {
	root := t.TempDir()
	// empty/nested/ is pruned bottom-up; keep/ holds a file, so it and root survive.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "empty", "nested"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "keep"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "keep", "state.json"), nil, 0o600))

	removed, err := removeEmptyDirs(root, 0)
	require.NoError(t, err)
	assert.False(t, removed)

	assert.NoDirExists(t, filepath.Join(root, "empty"))
	assert.FileExists(t, filepath.Join(root, "keep", "state.json"))
}

func TestRemoveEmptyDirsDepthLimit(t *testing.T) {
	// Entering past the cap trips the guard without building a pathological tree.
	_, err := removeEmptyDirs(t.TempDir(), maxStateDirDepth+1)
	assert.ErrorContains(t, err, "nesting exceeds")
}
