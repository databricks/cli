package phases

import (
	"runtime"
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

func TestPlanEntryChangesLeavesOutWhatTheServiceCannotTakeOrDeployDoesNotApply(t *testing.T) {
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.foo": {Action: deployplan.Update, Changes: deployplan.Changes{
			"name":        {Action: deployplan.Update, Old: "a", New: "b"},
			"description": {Action: deployplan.Update, Old: "a", New: "b", StateOnly: true, Reason: deployplan.ReasonRemoteAlreadySet},
			"tags":        {Action: deployplan.Skip, Old: "a", New: "b", Reason: deployplan.ReasonBackendDefault},
		}},
		"resources.jobs.rekeyed": {Action: deployplan.Update, StateOnly: true, ChangesID: true, Changes: deployplan.Changes{
			"name": {Action: deployplan.Update, Old: "a", New: "b", ChangesID: true, Reason: deployplan.ReasonParentRenamed},
		}},
		"resources.secrets.token": {Action: deployplan.Update, Changes: deployplan.Changes{
			"string_value": {Action: deployplan.Update, Old: "a", New: "b"},
		}},
	}}

	changed, err := planEntryChanges(plan)
	require.NoError(t, err)

	assert.Equal(t, []dms.ResourceChanges{{
		Key:     "jobs.foo",
		Changes: []dms.FieldChange{{Path: "name", Action: dms.FieldChangeUpdate, OldValue: new(`"a"`), NewValue: new(`"b"`)}},
	}}, changed)
}

func TestPlanEntryChangesSendsAFieldWithChangedFieldsBelowWithoutValues(t *testing.T) {
	// The plan prints such a field as a group of the changed fields below it, without values of
	// its own: "~ schedule:", then "~ timezone_id: ..." below it.
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.foo": {Action: deployplan.Update, Changes: deployplan.Changes{
			"schedule":             {Action: deployplan.Update, New: map[string]any{"quartz_cron_expression": "0 0 * * * ?", "timezone_id": "UTC"}},
			"schedule.timezone_id": {Action: deployplan.Update, Old: "PST", New: "UTC"},
		}},
	}}

	changed, err := planEntryChanges(plan)
	require.NoError(t, err)

	assert.Equal(t, []dms.ResourceChanges{{
		Key: "jobs.foo",
		Changes: []dms.FieldChange{
			{Path: "schedule", Action: dms.FieldChangeUpdate},
			{Path: "schedule.timezone_id", Action: dms.FieldChangeUpdate, OldValue: new(`"PST"`), NewValue: new(`"UTC"`)},
		},
	}}, changed)
}

func TestPlanEntryChangesListsFieldsInPlanOrder(t *testing.T) {
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.foo": {Action: deployplan.Update, Changes: deployplan.Changes{
			"libraries[10].whl": {Action: deployplan.Update, Old: "a", New: "b"},
			"libraries[2].whl":  {Action: deployplan.Update, Old: "a", New: "b"},
		}},
	}}

	changed, err := planEntryChanges(plan)
	require.NoError(t, err)

	require.Len(t, changed, 1)
	var paths []string
	for _, change := range changed[0].Changes {
		paths = append(paths, change.Path)
	}
	assert.Equal(t, []string{"libraries[2].whl", "libraries[10].whl"}, paths)
}
