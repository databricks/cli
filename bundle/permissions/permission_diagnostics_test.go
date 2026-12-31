package permissions_test

import (
	"fmt"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/require"
)

func TestPermissionDiagnosticsApplySuccess(t *testing.T) {
	b := mockBundle([]resources.Permission{
		{Level: "CAN_MANAGE", UserName: "testuser@databricks.com"},
	})

	diags := bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics())
	require.NoError(t, diags.Error())
}

func TestPermissionDiagnosticsEmpty(t *testing.T) {
	b := mockBundle(nil)

	diags := bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics())
	require.NoError(t, diags.Error())
}

func TestPermissionDiagnosticsApplyFail(t *testing.T) {
	b := mockBundle([]resources.Permission{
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

func TestPermissionDiagnosticsReferencedDeployer(t *testing.T) {
	const deployer = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	const reference = "${resources.service_principals.sp.application_id}"
	for _, tc := range []struct {
		name          string
		principalID   string
		noPrincipal   bool
		humanDeployer bool
		level         iam.PermissionLevel
		value         string
		wantAdvice    bool
		wantError     bool
	}{
		{
			name:        "matching application ID",
			principalID: deployer,
			level:       "CAN_MANAGE",
			value:       reference,
		},
		{
			name:        "different application ID",
			principalID: "bbbbbbbb-bbbb-4ccc-dddd-eeeeeeeeeeee",
			level:       "CAN_MANAGE",
			value:       reference,
			wantAdvice:  true,
		},
		{
			name:  "service principal application ID not set",
			level: "CAN_MANAGE",
			value: reference,
		},
		{
			name:          "human deployer with application ID not set",
			humanDeployer: true,
			level:         "CAN_MANAGE",
			value:         reference,
			wantAdvice:    true,
		},
		{
			name:        "application ID is a reference",
			principalID: "${var.application_id}",
			level:       "CAN_MANAGE",
			value:       reference,
		},
		{
			name:        "application ID is partially interpolated",
			principalID: "prefix-${var.application_id}",
			level:       "CAN_MANAGE",
			value:       reference,
			wantAdvice:  true,
		},
		{
			name:        "principal missing",
			noPrincipal: true,
			level:       "CAN_MANAGE",
			value:       reference,
			wantError:   true,
		},
		{
			name:       "insufficient level",
			level:      "CAN_VIEW",
			value:      reference,
			wantAdvice: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := mockBundle([]resources.Permission{{Level: tc.level, ServicePrincipalName: tc.value}})
			currentUser := deployer
			if tc.humanDeployer {
				currentUser = "testuser@databricks.com"
			}
			b.Config.Workspace.CurrentUser.UserName = currentUser
			if !tc.noPrincipal {
				principal := &resources.ServicePrincipal{}
				principal.ApplicationId = tc.principalID
				b.Config.Resources.ServicePrincipals = map[string]*resources.ServicePrincipal{"sp": principal}
			}
			diags := bundle.Apply(t.Context(), b, permissions.PermissionDiagnostics())
			if tc.wantError {
				require.Error(t, diags.Error())
				require.Contains(t, diags[0].Summary, "undefined service principal")
				return
			}
			if tc.wantAdvice {
				require.Len(t, diags, 1)
				require.Equal(t, diag.Recommendation, diags[0].Severity)
			} else {
				require.Empty(t, diags)
			}
		})
	}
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
			name:           "bundle-created service principal without permissions",
			runAs:          jobs.JobRunAs{ServicePrincipalName: "${resources.service_principals.sp1.application_id}"},
			wantSummary:    "is not in bundle top-level permissions",
			wantSuggestion: "service_principal_name: ${resources.service_principals.sp1.application_id}",
		},
		{
			name:        "bundle-created service principal in permissions",
			runAs:       jobs.JobRunAs{ServicePrincipalName: "${resources.service_principals.sp1.application_id}"},
			permissions: []resources.Permission{deployerPermission, {Level: "CAN_VIEW", ServicePrincipalName: "${resources.service_principals.sp1.application_id}"}},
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
			deployment := mockBundle(testCase.permissions)
			deployment.Config.Resources.ServicePrincipals = map[string]*resources.ServicePrincipal{
				"sp1": {},
			}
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
	deployment := mockBundle(nil)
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
	deployment := mockBundle([]resources.Permission{{Level: "CAN_VIEW", GroupName: "other_group"}})
	deployment.Config.RunAs = &jobs.JobRunAs{UserName: "runner@example.test"}

	diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
	require.Len(t, diags, 2)
	require.Equal(t, diag.Warning, diags[0].Severity)
	require.Equal(t, diag.Recommendation, diags[1].Severity)
}

func mockBundle(permissions []resources.Permission) *bundle.Bundle {
	return &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				CurrentUser: &config.User{
					User: &iam.User{
						UserName:    "testuser@databricks.com",
						DisplayName: "Test User",
						Groups: []iam.ComplexValue{
							{Display: "testgroup"},
						},
					},
				},
			},
			Permissions: permissions,
		},
	}
}

func mockBundleFromYAML(t *testing.T, source string) *bundle.Bundle {
	t.Helper()
	root, diags := config.LoadFromBytes("bundle.yml", []byte(source))
	require.NoError(t, diags.Error())
	deployment := mockBundle(nil)
	require.NoError(t, root.MarkMutatorEntry(t.Context()))
	root.Workspace.CurrentUser = deployment.Config.Workspace.CurrentUser
	require.NoError(t, root.MarkMutatorExit(t.Context()))
	deployment.Config = *root
	return deployment
}

func TestImmutablePrincipalPermissionError(t *testing.T) {
	deployment := mockBundleFromYAML(t, `permissions:
  - user_name: testuser@databricks.com
    level: CAN_MANAGE
  - service_principal_name: ${resources.service_principals.sp1.application_id}
    level: CAN_VIEW
workspace:
  sync_mode: immutable
resources:
  service_principals:
    sp1:
      display_name: principal
`)
	diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
	require.Len(t, diags, 1)
	require.Equal(t, diag.Error, diags[0].Severity)
	require.Equal(t, "top-level permissions cannot reference a service principal defined in this bundle when immutable sync is enabled", diags[0].Summary)
	require.Equal(t, "Use an existing service principal's application ID, or grant folder access outside the bundle.", diags[0].Detail)
	require.Equal(t, []diag.Location{{File: "bundle.yml", Line: 4, Column: 5}}, diags[0].Locations)
}

func TestServicePrincipalPermissionFieldDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name    string
		field   string
		value   string
		wantErr bool
	}{
		{
			name:    "user reference",
			field:   "user_name",
			value:   "${resources.service_principals.sp1.application_id}",
			wantErr: true,
		},
		{
			name:    "group reference",
			field:   "group_name",
			value:   "${resources.service_principals.sp1.application_id}",
			wantErr: true,
		},
		{
			name:  "service principal reference",
			field: "service_principal_name",
			value: "${resources.service_principals.sp1.application_id}",
		},
		{
			name:  "literal user",
			field: "user_name",
			value: "user@example.test",
		},
		{
			name:  "interpolated user",
			field: "user_name",
			value: "prefix-${resources.service_principals.sp1.application_id}",
		},
		{
			name:  "other resource reference",
			field: "user_name",
			value: "${resources.jobs.job1.name}",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deployment := mockBundleFromYAML(t, fmt.Sprintf(`permissions:
  - user_name: testuser@databricks.com
    level: CAN_MANAGE
  - %s: %s
    level: CAN_VIEW
resources:
  service_principals:
    sp1:
      display_name: principal
`, tc.field, tc.value))
			diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
			if tc.wantErr {
				require.Len(t, diags, 1)
				require.Equal(t, diag.Error, diags[0].Severity)
				require.Contains(t, diags[0].Summary, tc.field)
				require.Contains(t, diags[0].Detail, "Use service_principal_name")
				require.Equal(t, []diag.Location{{File: "bundle.yml", Line: 4, Column: 5}}, diags[0].Locations)
				require.Equal(t, structpath.NewPathSlice("permissions", 1), diags[0].Paths)
			} else {
				require.Empty(t, diags)
			}
		})
	}
}

func TestServicePrincipalPermissionDiagnosticsResourcePaths(t *testing.T) {
	deployment := mockBundleFromYAML(t, `permissions:
  - user_name: testuser@databricks.com
    level: CAN_MANAGE
resources:
  jobs:
    job.key:
      permissions:
        - user_name: ${resources.service_principals.sp.application_id}
          level: CAN_VIEW
  service_principals:
    sp:
      permissions:
        - group_name: ${resources.service_principals.sp.application_id}
          level: CAN_USE
`)
	diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
	require.Len(t, diags, 2)
	require.Equal(t, structpath.NewPathSlice("resources", "jobs", "job.key", "permissions", 0), diags[0].Paths)
	require.Equal(t, []diag.Location{{File: "bundle.yml", Line: 8, Column: 11}}, diags[0].Locations)
	require.Equal(t, structpath.NewPathSlice("resources", "service_principals", "sp", "permissions", 0), diags[1].Paths)
	require.Equal(t, []diag.Location{{File: "bundle.yml", Line: 13, Column: 11}}, diags[1].Locations)
}

func TestServicePrincipalPermissionDiagnosticsBundleCopies(t *testing.T) {
	const reference = "${resources.service_principals.sp1.application_id}"
	for _, tc := range []struct {
		name       string
		top        resources.Permission
		resource   resources.JobPermission
		wantErrors int
	}{
		{
			name:       "copied user",
			top:        resources.Permission{Level: "CAN_VIEW", UserName: reference},
			resource:   resources.JobPermission{Level: "CAN_VIEW", UserName: reference},
			wantErrors: 1,
		},
		{
			name:       "copied group with converted level",
			top:        resources.Permission{Level: "CAN_RUN", GroupName: reference},
			resource:   resources.JobPermission{Level: "CAN_MANAGE_RUN", GroupName: reference},
			wantErrors: 1,
		},
		{
			// A repeat of a top-level entry is recognized as its copy by principal alone,
			// whatever level the resource gives it, so the repeat is not reported here;
			// the report stays at the top-level entry.
			name:       "different level without a location",
			top:        resources.Permission{Level: "CAN_VIEW", UserName: reference},
			resource:   resources.JobPermission{Level: "CAN_MANAGE", UserName: reference},
			wantErrors: 1,
		},
		{
			name:       "different principal without a location",
			top:        resources.Permission{Level: "CAN_VIEW", UserName: reference},
			resource:   resources.JobPermission{Level: "CAN_VIEW", UserName: "${resources.service_principals.sp2.application_id}"},
			wantErrors: 2,
		},
		{
			name:       "different field without a location",
			top:        resources.Permission{Level: "CAN_VIEW", UserName: reference},
			resource:   resources.JobPermission{Level: "CAN_VIEW", GroupName: reference},
			wantErrors: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deployment := mockBundle([]resources.Permission{
				{Level: "CAN_MANAGE", UserName: "testuser@databricks.com"},
				tc.top,
			})
			deployment.Config.Resources.Jobs = map[string]*resources.Job{
				"job1": {Permissions: []resources.JobPermission{tc.resource}},
			}
			diags := bundle.Apply(t.Context(), deployment, permissions.PermissionDiagnostics())
			require.Len(t, diags, tc.wantErrors)
			for _, diagnostic := range diags {
				require.Equal(t, diag.Error, diagnostic.Severity)
				require.Empty(t, diagnostic.Locations)
			}
		})
	}
}
