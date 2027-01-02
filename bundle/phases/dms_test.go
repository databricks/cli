package phases

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckAutoEnrollmentGivesUpAfterTheTimeout(t *testing.T) {
	server := testserver.New(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	server.Handle("GET", "/api/2.0/bundle/enrollments:check", func(testserver.Request) any {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return map[string]any{"enrollments": map[string]bool{dms.FeatureRecordHistoryAuto: true}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	result := checkAutoEnrollment(t.Context(), w, time.Second)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the check never reached the server")
	}
	// The handler is still blocked, so only the timeout can have produced an answer.
	decision := <-result
	assert.False(t, decision.Records)
	assert.Error(t, decision.Err)
}

func TestDeploymentMetadataForBindWithoutDeployedFiles(t *testing.T) {
	for _, mode := range []config.SyncMode{config.SyncModeImmutable, config.SyncModeInPlace} {
		t.Run(string(mode), func(t *testing.T) {
			b := &bundle.Bundle{
				Config: config.Root{
					Bundle: config.Bundle{Name: "test", Target: "prod", Mode: config.Production},
					Workspace: config.Workspace{
						RootPath: "/Workspace/bundle",
						FilePath: "${resources.snapshots.files.full_path}/files",
						SyncMode: mode,
					},
				},
				SyncRootPath: "/Workspace/source",
			}

			assert.Equal(t, bundledeployments.Deployment{
				DisplayName:    "test",
				TargetName:     "prod",
				DeploymentMode: bundledeployments.DeploymentModeDeploymentModeProduction,
				WorkspaceInfo:  &bundledeployments.WorkspaceInfo{RootPath: "/Workspace/bundle"},
			}, deploymentMetadataForBind(b).Deployment())
		})
	}
}

func TestDeploymentMetadataForBindGitFolder(t *testing.T) {
	// The native path of a worktree root never has the /Workspace prefix on Windows.
	if runtime.GOOS == "windows" {
		t.Skip("this test is not applicable on Windows")
	}
	gitFolderPath := "/Workspace/Users/test.user@databricks.com/git_folder"
	b := &bundle.Bundle{
		Config: config.Root{
			Bundle: config.Bundle{
				Name: "test",
				Git:  config.Git{BundleRootPath: "bundle"},
			},
			Workspace: config.Workspace{RootPath: "/Workspace/bundle"},
		},
		WorktreeRoot: vfs.MustNew(gitFolderPath),
	}

	assert.Equal(t, &bundledeployments.WorkspaceInfo{
		RootPath:       "/Workspace/bundle",
		GitFolderPath:  gitFolderPath,
		BundleRootPath: "bundle",
	}, deploymentMetadataForBind(b).Deployment().WorkspaceInfo)
}

func TestVersionGitInfo(t *testing.T) {
	inRepo, notInRepo := true, false
	cases := []struct {
		name      string
		git       config.Git
		inGitRepo *bool
		want      *bundledeployments.GitInfo
	}{
		{
			name:      "git repository",
			git:       config.Git{Branch: "main", Commit: "abc", OriginURL: "https://example.test/repo.git", BundleRootPath: "bundles/a"},
			inGitRepo: &inRepo,
			want:      &bundledeployments.GitInfo{Branch: "main", Commit: "abc", OriginUrl: "https://example.test/repo.git", BundleRootPath: "bundles/a"},
		},
		{
			name:      "no git provenance",
			git:       config.Git{BundleRootPath: "."},
			inGitRepo: &notInRepo,
		},
		{
			// Outside Git the path is relative to the sync root.
			name:      "branch set outside git",
			git:       config.Git{Branch: "main", BundleRootPath: "bundle"},
			inGitRepo: &notInRepo,
			want:      &bundledeployments.GitInfo{Branch: "main"},
		},
		{
			name: "repository unknown",
			git:  config.Git{Branch: "main", BundleRootPath: "bundle"},
			want: &bundledeployments.GitInfo{Branch: "main"},
		},
		{
			// The path alone does not make a git_info.
			name:      "path alone in a repository",
			git:       config.Git{BundleRootPath: "."},
			inGitRepo: &inRepo,
		},
		{
			name:      "path at the limit",
			git:       config.Git{Branch: "main", BundleRootPath: strings.Repeat("a", maxGitBundleRootPathBytes)},
			inGitRepo: &inRepo,
			want:      &bundledeployments.GitInfo{Branch: "main", BundleRootPath: strings.Repeat("a", maxGitBundleRootPathBytes)},
		},
		{
			// Fewer characters than the limit, but more bytes.
			name:      "path over the limit",
			git:       config.Git{Branch: "main", BundleRootPath: strings.Repeat("é", maxGitBundleRootPathBytes/2+1)},
			inGitRepo: &inRepo,
			want:      &bundledeployments.GitInfo{Branch: "main"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := &bundle.Bundle{
				Config:    config.Root{Bundle: config.Bundle{Git: c.git}},
				InGitRepo: c.inGitRepo,
			}
			assert.Equal(t, c.want, versionGitInfo(t.Context(), b))
		})
	}
}

func TestStagedOperationsCoversEveryTouchedResource(t *testing.T) {
	// The version fixes its operation set, so anything the apply will write has to appear
	// here. Keys go out in the service's form, without the CLI's "resources." prefix.
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.foo":       {Action: deployplan.Create},
		"resources.pipelines.bar":  {Action: deployplan.Recreate},
		"resources.schemas.baz":    {Action: deployplan.Delete},
		"resources.clusters.small": {Action: deployplan.Update},
		"resources.volumes.moved":  {Action: deployplan.Update, ChangesID: true},
	}}

	staged, err := stagedOperations(plan)
	require.NoError(t, err)

	assert.ElementsMatch(t, []bundledeployments.StagedOperation{
		{ResourceKey: "jobs.foo", ActionType: bundledeployments.OperationActionTypeOperationActionTypeCreate},
		{ResourceKey: "pipelines.bar", ActionType: bundledeployments.OperationActionTypeOperationActionTypeRecreate},
		{ResourceKey: "schemas.baz", ActionType: bundledeployments.OperationActionTypeOperationActionTypeDelete},
		{ResourceKey: "clusters.small", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdate},
		{ResourceKey: "volumes.moved", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdateWithId},
	}, staged)
}

func TestStagedOperationsLeavesOutUntouchedResources(t *testing.T) {
	// A skipped resource is never applied, so staging it would leave an operation pending for
	// the life of the version. Undefined is not a real action either.
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.touched":   {Action: deployplan.Update},
		"resources.jobs.unchanged": {Action: deployplan.Skip},
		"resources.jobs.unknown":   {Action: deployplan.Undefined},
	}}

	staged, err := stagedOperations(plan)
	require.NoError(t, err)

	assert.Equal(t, []bundledeployments.StagedOperation{
		{ResourceKey: "jobs.touched", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdate},
	}, staged)
}

func TestStagedOperationsEmptyPlan(t *testing.T) {
	staged, err := stagedOperations(&deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{}})
	require.NoError(t, err)
	assert.Empty(t, staged)
}

func TestActionToSDK(t *testing.T) {
	cases := []struct {
		action deployplan.Action
		want   bundledeployments.OperationActionType
	}{
		{
			action: deployplan.Action{ActionType: deployplan.Create},
			want:   bundledeployments.OperationActionTypeOperationActionTypeCreate,
		},
		{
			action: deployplan.Action{ActionType: deployplan.Update},
			want:   bundledeployments.OperationActionTypeOperationActionTypeUpdate,
		},
		{
			action: deployplan.Action{ActionType: deployplan.Update, ChangesID: true},
			want:   bundledeployments.OperationActionTypeOperationActionTypeUpdateWithId,
		},
		{
			action: deployplan.Action{ActionType: deployplan.Recreate},
			want:   bundledeployments.OperationActionTypeOperationActionTypeRecreate,
		},
		{
			action: deployplan.Action{ActionType: deployplan.Delete},
			want:   bundledeployments.OperationActionTypeOperationActionTypeDelete,
		},
	}
	for _, c := range cases {
		got, err := actionToSDK(c.action)
		require.NoError(t, err)
		assert.Equal(t, c.want, got)
	}

	// Nothing is applied for these, so stagedOperations leaves them out rather than
	// mapping them; the guard is here in case a new action type arrives without a mapping.
	_, err := actionToSDK(deployplan.Action{ActionType: deployplan.Skip})
	assert.Error(t, err)
	_, err = actionToSDK(deployplan.Action{ActionType: deployplan.Undefined})
	assert.Error(t, err)
}
