package permissions_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermissionDiagnosticsApplySuccess(t *testing.T) {
	b := mockBundle(t, []resources.Permission{
		{Level: "CAN_MANAGE", UserName: "testuser@databricks.com"},
	})

	diags := bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics())
	require.NoError(t, diags.Error())
}

// No CAN_MANAGE entry names a group, so unknown groups cannot change the answer and the
// recommendation to add the identity is still shown.
func TestPermissionDiagnosticsShowsRecommendationWhenGroupsUnknownWithoutGroupEntries(t *testing.T) {
	b := mockBundle(t, []resources.Permission{
		{Level: "CAN_VIEW", UserName: "testuser@databricks.com"},
	})
	require.NotEmpty(t, bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics()))

	b.CurrentUserGroupsUnknown = true
	require.NotEmpty(t, bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics()))
}

func TestPermissionDiagnosticsEmpty(t *testing.T) {
	b := mockBundle(t, nil)

	diags := bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics())
	require.NoError(t, diags.Error())
}

func TestPermissionDiagnosticsApplyFail(t *testing.T) {
	b := mockBundle(t, []resources.Permission{
		{Level: "CAN_VIEW", UserName: "testuser@databricks.com"},
	})

	diags := bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics())
	require.Equal(t, diag.Recommendation, diags[0].Severity)

	expectedMsg := "permissions section should explicitly include the current deployment identity " +
		"'testuser@databricks.com' or one of its groups\n" +
		"If it is not included, CAN_MANAGE permissions are only applied if the present identity is used to deploy.\n\n" +
		"Consider using a adding a top-level permissions section such as the following:\n\n" +
		"  permissions:\n" +
		"    - user_name: testuser@databricks.com\n" +
		"      level: CAN_MANAGE\n\n" +
		"See https://docs.databricks.com/dev-tools/bundles/permissions.html to learn more about permission configuration."

	require.Contains(t, diags[0].Summary, expectedMsg)
}

// mockBundle returns a bundle whose current user belongs to testgroup.
func mockBundle(t *testing.T, permissions []resources.Permission) *bundle.Bundle {
	return mockBundleWithGroups(t, permissions, "testgroup")
}

// mockBundleWithGroups returns a bundle whose current user carries the groups named by
// memberOf, as the populate mutator sets them. Permission matching compares names only, so
// the bundle needs no workspace.
func mockBundleWithGroups(t *testing.T, permissions []resources.Permission, memberOf ...string) *bundle.Bundle {
	t.Helper()
	var groups []iam.ComplexValue
	for _, name := range memberOf {
		groups = append(groups, iam.ComplexValue{Value: "id-" + name, Display: name})
	}
	return &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				CurrentUser: &config.User{
					User: &iam.User{
						UserName:    "testuser@databricks.com",
						DisplayName: "Test User",
						Groups:      groups,
					},
				},
			},
			Permissions: permissions,
		},
	}
}

// A group permission the current user cannot match is reported as not manageable and names
// the group as a contact.
func TestPermissionDiagnosticsNoGroupMembership(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", GroupName: "testgroup"},
	})

	diags := permissions.ReportPossiblePermissionDenied(t.Context(), b, "testpath")
	require.ErrorContains(t, diags.Error(), "may include: testgroup.")
}

// A configured group the current user is not a member of does not grant CAN_MANAGE, and is
// still named as a contact.
func TestPermissionDiagnosticsGroupNotMember(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", GroupName: "otherteam"},
	})

	diags := permissions.ReportPossiblePermissionDenied(t.Context(), b, "testpath")
	require.ErrorContains(t, diags.Error(), "may include: otherteam.")
}

// A group the current user belongs to, matched by name, grants CAN_MANAGE. The report is
// then a stale permission set, not a missing grant.
func TestPermissionDiagnosticsGroupMember(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", GroupName: "testgroup"},
	}, "testgroup")

	diags := permissions.ReportPossiblePermissionDenied(t.Context(), b, "testpath")
	require.Equal(t, diag.CannotChangePathPermissions, diags[0].ID)
}

// Workspace-local groups are matched by name like account groups: a CAN_MANAGE grant to
// admins or users that the current user belongs to counts as manageable.
func TestPermissionDiagnosticsWorkspaceLocalGroupGrantsCanManage(t *testing.T) {
	for _, name := range []string{"admins", "users"} {
		t.Run(name, func(t *testing.T) {
			b := mockBundleWithGroups(t, []resources.Permission{
				{Level: "CAN_MANAGE", GroupName: name},
			}, name)

			require.Empty(t, bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics()))
			diags := permissions.ReportPossiblePermissionDenied(t.Context(), b, "testpath")
			require.Equal(t, diag.CannotChangePathPermissions, diags[0].ID)
		})
	}
}

// A user whose groups were not read has no group matches, so the configured group is named
// as a contact.
func TestPermissionDiagnosticsNoGroupsMatchesNothing(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", GroupName: "testgroup"},
	})
	b.Config.Workspace.CurrentUser.Groups = nil

	diags := permissions.ReportPossiblePermissionDenied(t.Context(), b, "testpath")
	require.ErrorContains(t, diags.Error(), "may include: testgroup.")
}

// Without the groups, a CAN_MANAGE entry for a user only says nothing about the current user, so
// the recommendation to list the current user is still shown.
func TestPermissionDiagnosticsUserEntryWithUnknownGroupsRecommends(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", UserName: "someone-else@databricks.com"},
	})
	b.CurrentUserGroupsUnknown = true
	b.Config.Workspace.CurrentUser.Groups = nil

	diags := bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics())
	require.Len(t, diags, 1)
	assert.Equal(t, diag.PermissionNotIncluded, diags[0].ID)
}

// A CAN_MANAGE entry for a group could be granted through a group that was not read, so the
// recommendation is withheld.
func TestPermissionDiagnosticsGroupEntryWithUnknownGroupsWithheld(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", GroupName: "testgroup"},
	})
	b.CurrentUserGroupsUnknown = true
	b.Config.Workspace.CurrentUser.Groups = nil

	assert.Empty(t, bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics()))
}

// The run_as warning does not depend on the groups, so it is kept when the groups are unknown.
// Only the CAN_MANAGE recommendation is withheld.
func TestPermissionDiagnosticsRunAsWarningKeptWhenGroupsUnknown(t *testing.T) {
	permissionsConfig := []resources.Permission{{Level: "CAN_MANAGE", GroupName: "devs"}}
	runAs := &jobs.JobRunAs{ServicePrincipalName: "sp-app-id"}

	known := mockBundleWithGroups(t, permissionsConfig)
	known.Config.RunAs = runAs
	knownDiags := bundle.Apply(t.Context(), known, permissions.PermissionDiagnostics())
	require.Len(t, knownDiags, 2)
	assert.Equal(t, diag.Warning, knownDiags[0].Severity)
	assert.Contains(t, knownDiags[0].Summary, `run_as identity "sp-app-id" is not in bundle top-level permissions`)
	assert.Equal(t, diag.Recommendation, knownDiags[1].Severity)

	unknown := mockBundleWithGroups(t, permissionsConfig)
	unknown.Config.RunAs = runAs
	unknown.CurrentUserGroupsUnknown = true
	unknownDiags := bundle.Apply(t.Context(), unknown, permissions.PermissionDiagnostics())
	require.Len(t, unknownDiags, 1)
	assert.Equal(t, diag.Warning, unknownDiags[0].Severity)
	assert.Contains(t, unknownDiags[0].Summary, `run_as identity "sp-app-id" is not in bundle top-level permissions`)
}

// A member of a CAN_MANAGE group is not told to make sure they are listed.
func TestPermissionDiagnosticsMemberOfGroupNoListedMessage(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", GroupName: "testgroup"},
	}, "testgroup")

	diags := permissions.ReportPossiblePermissionDenied(t.Context(), b, "testpath")
	require.Len(t, diags, 1)
	assert.Equal(t, diag.CannotChangePathPermissions, diags[0].ID)
	assert.NotContains(t, diags[0].Summary, "make sure the current user")
}

// With unknown groups and a group entry, the failure says the groups could not be read, and does
// not claim that the current user is not listed.
func TestReportPossiblePermissionDeniedGroupsUnknownDoesNotClaimNotListed(t *testing.T) {
	b := mockBundleWithGroups(t, []resources.Permission{
		{Level: "CAN_MANAGE", GroupName: "testgroup"},
	})
	b.CurrentUserGroupsUnknown = true
	b.Config.Workspace.CurrentUser.Groups = nil

	diags := permissions.ReportPossiblePermissionDenied(t.Context(), b, "testpath")
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "could not be read")
	assert.NotContains(t, diags[0].Summary, "Please make sure")
}

func TestPermissionDiagnosticsRunAsAccess(t *testing.T) {
	deployerPermission := resources.Permission{Level: "CAN_MANAGE", UserName: "testuser@databricks.com"}
	servicePrincipalName := "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	servicePrincipal := jobs.JobRunAs{ServicePrincipalName: servicePrincipalName}

	testCases := []struct {
		name           string
		runAs          jobs.JobRunAs
		permissions    []resources.Permission
		currentUser    string
		syncMode       config.SyncMode
		filePath       string
		wantSummary    string
		wantSuggestion string
	}{
		{
			name:           "service principal without permissions",
			runAs:          servicePrincipal,
			wantSummary:    "is not in bundle top-level permissions",
			wantSuggestion: "service_principal_name: " + servicePrincipalName + "\n      level: CAN_VIEW",
		},
		{
			name:           "user without permissions",
			runAs:          jobs.JobRunAs{UserName: "runner@example.test"},
			wantSummary:    "is not in bundle top-level permissions",
			wantSuggestion: "user_name: runner@example.test\n      level: CAN_VIEW",
		},
		{
			name:           "group without permissions",
			runAs:          jobs.JobRunAs{GroupName: "runners"},
			wantSummary:    "is not in bundle top-level permissions",
			wantSuggestion: "group_name: runners\n      level: CAN_VIEW",
		},
		{
			name:           "unrelated group permission",
			runAs:          servicePrincipal,
			permissions:    []resources.Permission{deployerPermission, {Level: "CAN_VIEW", GroupName: "runners"}},
			wantSummary:    "is not in bundle top-level permissions",
			wantSuggestion: "service_principal_name: " + servicePrincipalName,
		},
		{
			name:        "service principal with view permission",
			runAs:       servicePrincipal,
			permissions: []resources.Permission{deployerPermission, {Level: "CAN_VIEW", ServicePrincipalName: servicePrincipalName}},
		},
		{
			name:        "service principal declared as user",
			runAs:       servicePrincipal,
			permissions: []resources.Permission{deployerPermission, {Level: "CAN_VIEW", UserName: servicePrincipalName}},
		},
		{
			name:        "service principal with run permission",
			runAs:       servicePrincipal,
			permissions: []resources.Permission{deployerPermission, {Level: "CAN_RUN", ServicePrincipalName: servicePrincipalName}},
		},
		{
			name:        "service principal with manage permission",
			runAs:       servicePrincipal,
			permissions: []resources.Permission{deployerPermission, {Level: "CAN_MANAGE", ServicePrincipalName: servicePrincipalName}},
		},
		{
			name:        "group with view permission",
			runAs:       jobs.JobRunAs{GroupName: "runners"},
			permissions: []resources.Permission{deployerPermission, {Level: "CAN_VIEW", GroupName: "runners"}},
		},
		{
			name:  "run as deployment user",
			runAs: jobs.JobRunAs{UserName: "testuser@databricks.com"},
		},
		{
			name:        "run as deployment service principal",
			runAs:       servicePrincipal,
			currentUser: servicePrincipal.ServicePrincipalName,
		},
		{
			name:           "source-linked files",
			runAs:          servicePrincipal,
			syncMode:       config.SyncModeInPlace,
			wantSummary:    "may not be able to read source-linked files",
			wantSuggestion: "CAN_READ access to that folder; top-level bundle permissions do not manage source-linked files",
		},
		{
			name:           "source-linked files with top-level permissions",
			runAs:          servicePrincipal,
			permissions:    []resources.Permission{deployerPermission, {Level: "CAN_VIEW", ServicePrincipalName: servicePrincipalName}},
			syncMode:       config.SyncModeInPlace,
			wantSummary:    "may not be able to read source-linked files",
			wantSuggestion: "CAN_READ access to that folder",
		},
		{
			name:           "immutable bundle without permissions",
			runAs:          servicePrincipal,
			syncMode:       config.SyncModeImmutable,
			wantSummary:    "is not in bundle top-level permissions",
			wantSuggestion: "level: CAN_VIEW",
		},
		{
			name:           "files under Shared",
			runAs:          servicePrincipal,
			filePath:       "/Workspace/Shared/team/files",
			wantSummary:    "may not be able to read files in /Workspace/Shared",
			wantSuggestion: "Check that the run_as identity has CAN_READ access to /Workspace/Shared/team/files. Top-level bundle permissions do not manage files in /Workspace/Shared.",
		},
		{
			name:           "files under Shared with top-level permissions",
			runAs:          servicePrincipal,
			permissions:    []resources.Permission{deployerPermission, {Level: "CAN_VIEW", ServicePrincipalName: servicePrincipalName}},
			filePath:       "/Workspace/Shared/team/files",
			wantSummary:    "may not be able to read files in /Workspace/Shared",
			wantSuggestion: "Top-level bundle permissions do not manage files in /Workspace/Shared.",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			deployment := mockBundle(t, testCase.permissions)
			deployment.Config.RunAs = &testCase.runAs
			deployment.Config.Workspace.SyncMode = testCase.syncMode
			deployment.Config.Workspace.FilePath = testCase.filePath
			if testCase.currentUser != "" {
				deployment.Config.Workspace.CurrentUser.UserName = testCase.currentUser
			}

			diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
			if testCase.wantSummary == "" {
				require.Empty(t, diags)
				return
			}

			require.Len(t, diags, 1)
			require.Equal(t, diag.Warning, diags[0].Severity)
			require.Contains(t, diags[0].Summary, testCase.wantSummary)
			require.Contains(t, diags[0].Detail, testCase.wantSuggestion)
			require.NoError(t, diags.Error())
		})
	}
}

func TestPermissionDiagnosticsResourcePermissionDoesNotCoverRunAsFiles(t *testing.T) {
	servicePrincipalName := "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	deployment := mockBundle(t, nil)
	deployment.Config.RunAs = &jobs.JobRunAs{ServicePrincipalName: servicePrincipalName}
	deployment.Config.Resources.Jobs = map[string]*resources.Job{
		"job": {
			Permissions: []resources.JobPermission{{Level: "CAN_VIEW", ServicePrincipalName: servicePrincipalName}},
		},
	}

	diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
	require.Len(t, diags, 1)
	require.Equal(t, diag.Warning, diags[0].Severity)
	require.Contains(t, diags[0].Detail, "level: CAN_VIEW")
}

func TestPermissionDiagnosticsRunAsAndDeployerWarnings(t *testing.T) {
	deployment := mockBundle(t, []resources.Permission{{Level: "CAN_VIEW", GroupName: "other_group"}})
	deployment.Config.RunAs = &jobs.JobRunAs{UserName: "runner@example.test"}

	diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
	require.Len(t, diags, 2)
	require.Equal(t, diag.Warning, diags[0].Severity)
	require.Equal(t, diag.Recommendation, diags[1].Severity)
}
