package cmd

import (
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// commandSurface is what a user of a command sees of it without running it.
type commandSurface struct {
	Use, Short, Long, Example, GroupID string
	Aliases, SuggestFor, ValidArgs     []string
	Hidden, HasValidArgsFunction       bool
	Annotations                        map[string]string
	HasArgs                            bool
	ArgsErrors                         []string
	Usage                              string
	Flags, PersistentFlags             []flagSurface
}

type flagSurface struct {
	Name, Shorthand, Type, Usage, DefValue, NoOptDefVal, Deprecated string
	Hidden                                                          bool
	Annotations                                                     map[string][]string
}

// buildCommands builds every command with sdk as DATABRICKS_CLI_GO_SDK, and returns
// them keyed by their path.
func buildCommands(t *testing.T, sdk string) map[string]*cobra.Command {
	ctx := env.Set(t.Context(), sdkgo.EnvVar, sdk)
	commands := map[string]*cobra.Command{}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		commands[cmd.CommandPath()] = cmd
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	for _, spec := range topLevelSpecs() {
		walk(root.NewCommand(ctx, spec))
	}
	return commands
}

func surfaceOf(cmd *cobra.Command) commandSurface {
	return commandSurface{
		Use:                  cmd.Use,
		Short:                cmd.Short,
		Long:                 cmd.Long,
		Example:              cmd.Example,
		GroupID:              cmd.GroupID,
		Aliases:              cmd.Aliases,
		SuggestFor:           cmd.SuggestFor,
		ValidArgs:            cmd.ValidArgs,
		Hidden:               cmd.Hidden,
		HasValidArgsFunction: cmd.ValidArgsFunction != nil,
		Annotations:          cmd.Annotations,
		HasArgs:              cmd.Args != nil,
		Usage:                cmd.UsageString(),
		Flags:                flagSurfaces(cmd.Flags()),
		PersistentFlags:      flagSurfaces(cmd.PersistentFlags()),
		ArgsErrors:           argsErrors(cmd),
	}
}

// argsErrors returns the error of the Args check of cmd on zero, one and two arguments.
func argsErrors(cmd *cobra.Command) []string {
	var errs []string
	for _, args := range [][]string{{}, {"a"}, {"a", "b"}} {
		errs = append(errs, errorText(cmd.ValidateArgs(args)))
	}
	return errs
}

// jsonArgsErrors builds every command with sdk as DATABRICKS_CLI_GO_SDK, sets the request
// body flag --json of each command that has one, and returns the argsErrors of these
// commands, keyed by their path.
func jsonArgsErrors(t *testing.T, sdk string) map[string][]string {
	errs := map[string][]string{}
	for path, cmd := range buildCommands(t, sdk) {
		// Some hand-written commands have a --json of another type, such as a bool.
		if f := cmd.Flags().Lookup("json"); f == nil || f.Value.Type() != "JSON" {
			continue
		}
		require.NoError(t, cmd.Flags().Set("json", "{}"), path)
		errs[path] = argsErrors(cmd)
	}
	return errs
}

func flagSurfaces(flags *pflag.FlagSet) []flagSurface {
	var surfaces []flagSurface
	flags.VisitAll(func(f *pflag.Flag) {
		surfaces = append(surfaces, flagSurface{
			Name:        f.Name,
			Shorthand:   f.Shorthand,
			Type:        f.Value.Type(),
			Usage:       f.Usage,
			DefValue:    f.DefValue,
			NoOptDefVal: f.NoOptDefVal,
			Deprecated:  f.Deprecated,
			Hidden:      f.Hidden,
			Annotations: f.Annotations,
		})
	})
	return surfaces
}

// preRunError runs only the PreRunE of cmd, with no arguments and no parent hooks, and
// returns the text of its error.
func preRunError(t *testing.T, cmd *cobra.Command) string {
	testIO := cmdio.NewTestIOWith(nil, io.Discard, io.Discard, cmdio.TestOptions{})
	ctx := cmdio.InContext(t.Context(), testIO)
	// A bundle found above the working directory would configure the client.
	cmd.SetContext(root.SkipLoadBundle(ctx))
	return errorText(cmd.PreRunE(cmd, nil))
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// TestModularCommandsMatchLegacy checks that the constructor of each command on the
// modular Go SDK gives it the surface, the Args check and the PreRunE of its legacy
// constructor, and that these commands are the only ones that
// DATABRICKS_CLI_GO_SDK=modular builds differently.
func TestModularCommandsMatchLegacy(t *testing.T) {
	// PreRunE resolves credentials from the process environment, which must hold none,
	// so that it fails the same way on every machine. With an account host,
	// MustWorkspaceClient, MustAccountClient and no PreRunE each give a different result.
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_HOST", "https://accounts.cloud.databricks.test")

	legacy := buildCommands(t, "legacy")
	modular := buildCommands(t, "modular")
	require.ElementsMatch(t, slices.Collect(maps.Keys(legacy)), slices.Collect(maps.Keys(modular)))

	var built []string
	for path, cmd := range legacy {
		want := surfaceOf(cmd)
		if path == "jobs list" {
			// Only the two value calls for sdk-go's pointer fields may differ.
			require.NotEmpty(t, want.Annotations["template"])
			want.Annotations = maps.Clone(want.Annotations)
			want.Annotations["template"] = strings.NewReplacer(
				".JobId", "(value .JobId)",
				".Settings.Name", "value .Settings.Name",
			).Replace(want.Annotations["template"])
		}
		assert.Equal(t, want, surfaceOf(modular[path]), path)
		// Each constructor's RunE is its own function literal.
		legacyRunE := reflect.ValueOf(cmd.RunE).Pointer()
		modularRunE := reflect.ValueOf(modular[path].RunE).Pointer()
		if legacyRunE != modularRunE {
			built = append(built, path)
			assert.Equal(t, preRunError(t, cmd), preRunError(t, modular[path]), path)
		}
	}
	// Some generated commands, such as delete, check their arguments only once --json
	// is set.
	assert.Equal(t, jsonArgsErrors(t, "legacy"), jsonArgsErrors(t, "modular"))
	assert.ElementsMatch(t, []string{
		"access-control check-policy",
		"account access-control get-assignable-roles-for-resource",
		"account access-control get-rule-set",
		"account access-control update-rule-set",
		"account budget-policy create",
		"account budget-policy delete",
		"account budget-policy get",
		"account budget-policy list",
		"account budget-policy update",
		"account budgets create",
		"account budgets delete",
		"account budgets get",
		"account budgets get-budget-spend-status",
		"account budgets list",
		"account budgets list-budget-spend-statuses",
		"account budgets update",
		"account credentials create",
		"account credentials delete",
		"account credentials get",
		"account custom-app-integration create",
		"account custom-app-integration delete",
		"account custom-app-integration get",
		"account custom-app-integration list",
		"account custom-app-integration update",
		"account encryption-keys create",
		"account encryption-keys delete",
		"account encryption-keys get",
		"account endpoints create-endpoint",
		"account endpoints delete-endpoint",
		"account endpoints get-endpoint",
		"account endpoints list-endpoints",
		"account federation-policy create",
		"account federation-policy delete",
		"account federation-policy get",
		"account federation-policy list",
		"account groups-v2 create",
		"account groups-v2 delete",
		"account groups-v2 get",
		"account groups-v2 list",
		"account groups-v2 patch",
		"account groups-v2 update",
		"account ip-access-lists create",
		"account ip-access-lists delete",
		"account ip-access-lists get",
		"account ip-access-lists list",
		"account ip-access-lists replace",
		"account ip-access-lists update",
		"account log-delivery create",
		"account log-delivery get",
		"account log-delivery list",
		"account log-delivery patch-status",
		"account metastore-assignments create",
		"account metastore-assignments delete",
		"account metastore-assignments get",
		"account metastore-assignments update",
		"account metastores create",
		"account metastores delete",
		"account metastores get",
		"account metastores list",
		"account metastores update",
		"account network-connectivity create-network-connectivity-configuration",
		"account network-connectivity create-private-endpoint-rule",
		"account network-connectivity delete-network-connectivity-configuration",
		"account network-connectivity delete-private-endpoint-rule",
		"account network-connectivity get-network-connectivity-configuration",
		"account network-connectivity get-private-endpoint-rule",
		"account network-connectivity list-network-connectivity-configurations",
		"account network-connectivity list-private-endpoint-rules",
		"account network-policies create-network-policy-rpc",
		"account network-policies delete-network-policy-rpc",
		"account network-policies get-network-policy-rpc",
		"account network-policies list-network-policies-rpc",
		"account network-policies update-network-policy-rpc",
		"account networks create",
		"account networks delete",
		"account networks get",
		"account o-auth-published-apps list",
		"account private-access create",
		"account private-access delete",
		"account private-access get",
		"account private-access replace",
		"account private-network-gateways create-private-network-gateway",
		"account private-network-gateways delete-private-network-gateway",
		"account private-network-gateways get-private-network-gateway",
		"account private-network-gateways get-private-network-gateway-operation",
		"account private-network-gateways list-private-network-gateways",
		"account published-app-integration create",
		"account published-app-integration delete",
		"account published-app-integration get",
		"account published-app-integration list",
		"account published-app-integration update",
		"account service-principal-federation-policy create",
		"account service-principal-federation-policy delete",
		"account service-principal-federation-policy get",
		"account service-principal-federation-policy list",
		"account service-principal-secrets delete",
		"account service-principal-secrets list",
		"account service-principals-v2 create",
		"account service-principals-v2 delete",
		"account service-principals-v2 get",
		"account service-principals-v2 list",
		"account service-principals-v2 patch",
		"account service-principals-v2 update",
		"account settings-v2 get-public-account-setting",
		"account settings-v2 get-public-account-user-preference",
		"account settings-v2 list-account-settings-metadata",
		"account settings-v2 list-account-user-preferences-metadata",
		"account settings-v2 patch-public-account-setting",
		"account settings-v2 patch-public-account-user-preference",
		"account storage create",
		"account storage delete",
		"account storage get",
		"account storage-credentials create",
		"account storage-credentials delete",
		"account storage-credentials get",
		"account storage-credentials list",
		"account storage-credentials update",
		"account usage-dashboards create",
		"account usage-dashboards get",
		"account users-v2 create",
		"account users-v2 delete",
		"account users-v2 get",
		"account users-v2 list",
		"account users-v2 patch",
		"account users-v2 update",
		"account vpc-endpoints create",
		"account vpc-endpoints delete",
		"account vpc-endpoints get",
		"account workspace-assignment delete",
		"account workspace-assignment get",
		"account workspace-assignment list",
		"account workspace-assignment update",
		"account workspace-network-configuration get-workspace-network-option-rpc",
		"account workspace-network-configuration update-workspace-network-option-rpc",
		"account workspaces delete",
		"account workspaces get",
		"agent-bricks cancel-optimize",
		"agent-bricks create-custom-llm",
		"agent-bricks delete-custom-llm",
		"agent-bricks get-custom-llm",
		"agent-bricks start-optimize",
		"agent-bricks update-custom-llm",
		"ai-functions ai-classify",
		"ai-functions ai-decide",
		"ai-functions ai-extract",
		"ai-functions ai-parse-document",
		"ai-functions cancel-batch",
		"ai-functions create-batch",
		"ai-functions get-batch",
		"ai-functions list-batches",
		"artifact-allowlists get",
		"artifact-allowlists update",
		"assume-group create-restricted-sharing-group",
		"assume-group delete-restricted-sharing-group",
		"assume-group get-restricted-sharing-group",
		"assume-group list-restricted-sharing-groups",
		"catalogs create",
		"catalogs delete",
		"catalogs get",
		"clean-room-asset-revisions get",
		"clean-room-asset-revisions list",
		"clean-room-task-runs list",
		"clean-room-task-runs list-clean-room-task-runs-handler",
		"cluster-policies create",
		"cluster-policies delete",
		"cluster-policies edit",
		"cluster-policies get",
		"cluster-policies list",
		"compute-migrations approve-migration-execution",
		"compute-migrations approve-migration-translation",
		"compute-migrations cancel-migration",
		"compute-migrations create",
		"compute-migrations delete",
		"compute-migrations get",
		"compute-migrations list",
		"compute-migrations reject-migration-execution",
		"compute-migrations reject-migration-translation",
		"connections create",
		"connections delete",
		"connections get",
		"connections list",
		"connections update",
		"consumer-fulfillments get",
		"consumer-fulfillments list",
		"consumer-installations create",
		"consumer-installations delete",
		"consumer-installations list",
		"consumer-installations list-listing-installations",
		"consumer-installations update",
		"consumer-listings batch-get",
		"consumer-listings get",
		"consumer-listings list",
		"consumer-listings search",
		"consumer-personalization-requests create",
		"consumer-personalization-requests get",
		"consumer-personalization-requests list",
		"consumer-providers batch-get",
		"consumer-providers get",
		"consumer-providers list",
		"credentials delete-credential",
		"credentials generate-temporary-service-credential",
		"credentials-manager exchange-token",
		"current-user me",
		"experiments cancel-issue-detection-run",
		"experiments create-experiment",
		"experiments create-issue",
		"experiments create-logged-model",
		"experiments create-run",
		"experiments delete-experiment",
		"experiments delete-issue",
		"experiments delete-logged-model",
		"experiments delete-logged-model-tag",
		"experiments delete-run",
		"experiments delete-runs",
		"experiments delete-tag",
		"experiments detect-issues",
		"experiments finalize-logged-model",
		"experiments get-by-name",
		"experiments get-experiment",
		"experiments get-history",
		"experiments get-issue",
		"experiments get-issue-detection-run",
		"experiments get-logged-model",
		"experiments get-run",
		"experiments list-artifacts",
		"experiments list-experiments",
		"experiments log-batch",
		"experiments log-inputs",
		"experiments log-logged-model-params",
		"experiments log-metric",
		"experiments log-model",
		"experiments log-outputs",
		"experiments log-param",
		"experiments restore-experiment",
		"experiments restore-run",
		"experiments restore-runs",
		"experiments search-experiments",
		"experiments search-issues",
		"experiments search-logged-models",
		"experiments search-runs",
		"experiments set-experiment-tag",
		"experiments set-logged-model-tags",
		"experiments set-tag",
		"experiments update-experiment",
		"experiments update-run",
		"external-locations create",
		"external-locations delete",
		"external-locations get",
		"external-locations update",
		"functions create",
		"functions delete",
		"functions get",
		"functions list",
		"functions update",
		"grants get",
		"grants get-effective",
		"grants list",
		"grants list-effective",
		"grants update",
		"groups-v2 create",
		"groups-v2 delete",
		"groups-v2 get",
		"groups-v2 list",
		"groups-v2 patch",
		"groups-v2 update",
		"jobs cancel-all-runs",
		"jobs create",
		"jobs delete",
		"jobs delete-run",
		"jobs export-run",
		"jobs list",
		"jobs reset",
		"jobs update",
		"lakeview-embedded get-published-dashboard-token-info",
		"metastores assign",
		"metastores create",
		"metastores current",
		"metastores delete",
		"metastores get",
		"metastores summary",
		"metastores unassign",
		"metastores undrop-metastore-by-id",
		"metastores update",
		"metastores update-assignment",
		"model-versions delete",
		"model-versions get",
		"model-versions get-by-alias",
		"model-versions list",
		"model-versions update",
		"notification-destinations create",
		"notification-destinations delete",
		"notification-destinations get",
		"notification-destinations list",
		"notification-destinations update",
		"online-tables delete",
		"online-tables get",
		"permission-migration migrate-permissions",
		"permissions get",
		"permissions get-permission-levels",
		"permissions set",
		"permissions update",
		"pipelines apply-environment",
		"pipelines delete",
		"pipelines list-graph-elements",
		"pipelines list-pipeline-events",
		"pipelines list-pipelines",
		"policy-compliance-for-clusters cancel-pending-cluster-enforcement",
		"policy-compliance-for-clusters enforce-compliance",
		"policy-compliance-for-clusters get-compliance",
		"policy-compliance-for-clusters list-compliance",
		"policy-compliance-for-jobs enforce-compliance",
		"policy-compliance-for-jobs get-compliance",
		"policy-compliance-for-jobs list-compliance",
		"policy-families get",
		"policy-families list",
		"postgres acknowledge-assessment-warnings",
		"postgres assess-migration",
		"postgres create-catalog",
		"postgres create-cdf-config",
		"postgres create-data-api",
		"postgres create-database",
		"postgres create-endpoint",
		"postgres create-migration",
		"postgres create-project",
		"postgres create-snapshot",
		"postgres create-synced-table",
		"postgres delete-branch",
		"postgres delete-catalog",
		"postgres delete-cdf-config",
		"postgres delete-data-api",
		"postgres delete-database",
		"postgres delete-endpoint",
		"postgres delete-migration",
		"postgres delete-project",
		"postgres delete-role",
		"postgres delete-snapshot",
		"postgres delete-synced-table",
		"postgres get-assessment",
		"postgres get-branch",
		"postgres get-catalog",
		"postgres get-cdf-config",
		"postgres get-cdf-status",
		"postgres get-data-api",
		"postgres get-database",
		"postgres get-endpoint",
		"postgres get-migration",
		"postgres get-operation",
		"postgres get-project",
		"postgres get-role",
		"postgres get-snapshot",
		"postgres get-snapshot-schedule",
		"postgres get-synced-table",
		"postgres list-assessments",
		"postgres list-branches",
		"postgres list-cdf-configs",
		"postgres list-cdf-statuses",
		"postgres list-databases",
		"postgres list-endpoints",
		"postgres list-migrations",
		"postgres list-projects",
		"postgres list-roles",
		"postgres list-snapshots",
		"postgres reveal-role-password",
		"postgres start-migration",
		"postgres undelete-branch",
		"postgres undelete-migration",
		"postgres undelete-project",
		"provider-exchange-filters create",
		"provider-exchange-filters delete",
		"provider-exchange-filters list",
		"provider-exchange-filters update",
		"provider-exchanges add-listing-to-exchange",
		"provider-exchanges create",
		"provider-exchanges delete",
		"provider-exchanges delete-listing-from-exchange",
		"provider-exchanges get",
		"provider-exchanges list",
		"provider-exchanges list-exchanges-for-listing",
		"provider-exchanges list-listings-for-exchange",
		"provider-exchanges update",
		"provider-files create",
		"provider-files delete",
		"provider-files get",
		"provider-files list",
		"provider-listings create",
		"provider-listings delete",
		"provider-listings get",
		"provider-listings list",
		"provider-listings update",
		"provider-personalization-requests list",
		"provider-personalization-requests update",
		"provider-provider-analytics-dashboards create",
		"provider-provider-analytics-dashboards get",
		"provider-provider-analytics-dashboards get-latest-version",
		"provider-provider-analytics-dashboards update",
		"provider-providers create",
		"provider-providers delete",
		"provider-providers get",
		"provider-providers list",
		"provider-providers update",
		"recipient-activation get-activation-url-info",
		"recipient-activation retrieve-token",
		"recipient-federation-policies create",
		"recipient-federation-policies delete",
		"recipient-federation-policies get-federation-policy",
		"recipient-federation-policies list",
		"resource-quotas get-quota",
		"resource-quotas list-quotas",
		"schemas create",
		"schemas delete",
		"schemas get",
		"service-principals-v2 create",
		"service-principals-v2 delete",
		"service-principals-v2 get",
		"service-principals-v2 list",
		"service-principals-v2 patch",
		"service-principals-v2 update",
		"statement-execution-v2 cancel-statement",
		"statement-execution-v2 execute-statement",
		"statement-execution-v2 get-result-data",
		"statement-execution-v2 get-statement-result",
		"storage-credentials create",
		"storage-credentials delete",
		"storage-credentials get",
		"storage-credentials update",
		"system-schemas disable",
		"system-schemas enable",
		"system-schemas list",
		"table-constraints create",
		"table-constraints delete",
		"tables create",
		"tables delete",
		"tables exists",
		"tables get",
		"tables list-summaries",
		"tables update",
		"temporary-path-credentials generate-temporary-path-credentials",
		"temporary-table-credentials generate-temporary-table-credentials",
		"temporary-volume-credentials generate-temporary-volume-credentials",
		"users-v2 create",
		"users-v2 delete",
		"users-v2 get",
		"users-v2 get-permission-levels",
		"users-v2 get-permissions",
		"users-v2 list",
		"users-v2 patch",
		"users-v2 set-permissions",
		"users-v2 update",
		"users-v2 update-permissions",
		"volumes create",
		"volumes delete",
		"volumes list",
		"volumes read",
		"volumes update",
		"workspace-bindings get",
		"workspace-bindings get-bindings",
		"workspace-bindings update",
		"workspace-bindings update-bindings",
		"workspace-settings-v2 get-public-workspace-setting",
		"workspace-settings-v2 list-workspace-settings-metadata",
		"workspace-settings-v2 patch-public-workspace-setting",
	}, built)
}
