package resourcemutator

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

type setRunAs struct{}

// This mutator does two things:
//
//  1. Sets the run_as field for jobs to the value of the run_as field in the bundle.
//
//  2. Validates that the bundle run_as configuration is valid in the context of the bundle.
//     If the run_as user is different from the current deployment user, DABs only
//     supports a subset of resources.
func SetRunAs() bundle.Mutator {
	return &setRunAs{}
}

func (m *setRunAs) Name() string {
	return "SetRunAs"
}

func reportRunAsNotSupported(resourceType string, location diag.Location, currentUser, runAsUser string) diag.Diagnostics {
	return diag.Diagnostics{{
		Summary: fmt.Sprintf("%s do not support a setting a run_as user that is different from the owner.\n"+
			"Current identity: %s. Run as identity: %s.\n"+
			"See https://docs.databricks.com/dev-tools/bundles/run-as.html to learn more about the run_as property.", resourceType, currentUser, runAsUser),
		Locations: []diag.Location{location},
		Severity:  diag.Error,
	}}
}

// Resource groups (by plural name) whose API does not support a run_as identity
// different from the deploying user. Dashboards are not listed because only those
// with embed_credentials set are affected; validateRunAs checks them individually.
var runAsUnsupportedResources = []string{
	"model_serving_endpoints",
	"quality_monitors",
	"data_quality_monitors",
	"apps",
}

func validateRunAs(b *bundle.Bundle) diag.Diagnostics {
	diags := diag.Diagnostics{}

	identityCount := 0
	runAs := b.Config.RunAs
	if runAs != nil {
		for _, identity := range []string{runAs.UserName, runAs.ServicePrincipalName, runAs.GroupName} {
			if identity != "" {
				identityCount++
			}
		}
	}
	if identityCount != 1 {
		return diag.Diagnostics{{
			Summary:   "run_as section must specify exactly one non-empty identity: user_name, service_principal_name, or group_name",
			Locations: []diag.Location{b.Config.GetLocation("run_as")},
			Severity:  diag.Error,
		}}
	}

	identity := runAs.ServicePrincipalName
	if identity == "" {
		identity = runAs.UserName
	}

	// All resources are supported if the run_as identity is the same as the current deployment identity.
	if runAs.GroupName == "" && identity == b.Config.Workspace.CurrentUser.UserName {
		return diags
	}

	if runAs.GroupName != "" {
		identity = fmt.Sprintf("group %q", runAs.GroupName)
		for _, alert := range b.Config.Resources.Alerts {
			if alert.RunAs == nil {
				return diag.Errorf("alerts do not support run_as.group_name; set run_as.user_name or run_as.service_principal_name on each alert")
			}
		}
	}

	// Errors are reported in AllResources order. Dashboards are checked inside
	// the loop to keep their place in that order.
	for _, group := range b.Config.Resources.AllResources() {
		resourceType := group.Description.PluralName

		// Dashboards only reject run_as when embed_credentials is set, so check each one.
		if resourceType == "dashboards" {
			for key, dashboard := range b.Config.Resources.Dashboards {
				if !dashboard.EmbedCredentials {
					continue
				}
				diags = diags.Extend(reportRunAsNotSupported(
					"dashboards with embed_credentials set to true",
					b.Config.GetLocationOf(structpath.NewPath(nil, "resources", "dashboards", key)),
					b.Config.Workspace.CurrentUser.UserName,
					identity,
				))
			}
			continue
		}

		if len(group.Resources) == 0 || !slices.Contains(runAsUnsupportedResources, resourceType) {
			continue
		}
		diags = diags.Extend(reportRunAsNotSupported(
			resourceType,
			b.Config.GetLocation("resources."+resourceType),
			b.Config.Workspace.CurrentUser.UserName,
			identity,
		))
	}

	return diags
}

func setRunAsForJobs(b *bundle.Bundle) {
	runAs := b.Config.RunAs
	if runAs == nil {
		return
	}

	for i := range b.Config.Resources.Jobs {
		job := b.Config.Resources.Jobs[i]
		if job.RunAs != nil {
			continue
		}
		job.RunAs = &jobs.JobRunAs{
			GroupName:            runAs.GroupName,
			ServicePrincipalName: runAs.ServicePrincipalName,
			UserName:             runAs.UserName,
		}
	}
}

func setRunAsForPipelines(b *bundle.Bundle) {
	runAs := b.Config.RunAs
	if runAs == nil {
		return
	}

	for i := range b.Config.Resources.Pipelines {
		pipeline := b.Config.Resources.Pipelines[i]
		if pipeline.RunAs != nil {
			continue
		}
		pipeline.RunAs = &pipelines.RunAs{
			GroupName:            runAs.GroupName,
			ServicePrincipalName: runAs.ServicePrincipalName,
			UserName:             runAs.UserName,
		}
	}
}

func setRunAsForAlerts(b *bundle.Bundle) {
	runAs := b.Config.RunAs
	if runAs == nil {
		return
	}

	for i := range b.Config.Resources.Alerts {
		alert := b.Config.Resources.Alerts[i]
		if alert.RunAs != nil {
			continue
		}
		alert.RunAs = &sql.AlertV2RunAs{
			ServicePrincipalName: runAs.ServicePrincipalName,
			UserName:             runAs.UserName,
		}
	}
}

func setRunAsForZeroOpsAgents(b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	var inheritsGroup bool
	agents := b.Config.View().Written().Get("resources").Get("zero_ops_agents")
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.ZeroOpsAgents)) {
		agent := b.Config.Resources.ZeroOpsAgents[key]
		if agent == nil {
			continue
		}

		if override := agents.Get(key).Get("run_as"); override.IsValid() {
			if ref, ok := override.AsString(); ok && structvar.IsPureVariableReference(ref) {
				continue
			}
			if agent.RunAs == nil || (agent.RunAs.UserName == "") == (agent.RunAs.ServicePrincipalName == "") {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   "run_as must specify exactly one non-empty identity: user_name or service_principal_name",
					Paths:     structpath.NewPathSlice("resources", "zero_ops_agents", key, "run_as"),
					Locations: b.Config.GetLocationsOf(structpath.NewPath(nil, "resources", "zero_ops_agents", key, "run_as")),
				})
			}
			continue
		}

		runAs := b.Config.RunAs
		switch {
		case runAs == nil:
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "run_as is required for ZeroOps agents",
				Detail:    "Set run_as on the agent, the bundle, or the selected target.",
				Paths:     structpath.NewPathSlice("resources", "zero_ops_agents", key),
				Locations: b.Config.GetLocationsOf(structpath.NewPath(nil, "resources", "zero_ops_agents", key)),
			})
		case runAs.GroupName != "":
			inheritsGroup = true
		default:
			agent.RunAs = &zeroops.ExecutionIdentity{UserName: runAs.UserName, ServicePrincipalName: runAs.ServicePrincipalName}
		}
	}
	if inheritsGroup {
		diags = diags.Extend(diag.Errorf("zero_ops_agents do not support run_as.group_name; set run_as.user_name or run_as.service_principal_name on each agent"))
	}
	return diags
}

// Legacy behavior of run_as for SDP pipelines. Available under the experimental.use_run_as_legacy flag.
// Only available to unblock customers stuck due to breaking changes in https://github.com/databricks/cli/pull/1233
func setPipelineOwnersToRunAsIdentity(b *bundle.Bundle) {
	runAs := b.Config.RunAs
	if runAs == nil {
		return
	}

	me := b.Config.Workspace.CurrentUser.UserName
	// If user deploying the bundle and the one defined in run_as are the same
	// Do not add IS_OWNER permission. Current user is implied to be an owner in this case.
	// Otherwise, it will fail due to this bug https://github.com/databricks/terraform-provider-databricks/issues/2407
	if runAs.UserName == me || runAs.ServicePrincipalName == me {
		return
	}

	for key, pipeline := range b.Config.Resources.Pipelines {
		// Keep the locations of the entries that stay; the added IS_OWNER has none.
		var kept []resources.PipelinePermission
		var sources [][]int
		for i, p := range pipeline.Permissions {
			if (runAs.ServicePrincipalName != "" && p.ServicePrincipalName == runAs.ServicePrincipalName) ||
				(runAs.UserName != "" && p.UserName == runAs.UserName) {
				continue
			}
			kept = append(kept, p)
			sources = append(sources, []int{i})
		}
		pipeline.Permissions = append(kept, resources.PipelinePermission{
			Level:                pipelines.PipelinePermissionLevelIsOwner,
			ServicePrincipalName: runAs.ServicePrincipalName,
			UserName:             runAs.UserName,
		})
		sources = append(sources, nil)
		b.Config.UpdateSequence(structpath.NewPath(nil, "resources", "pipelines", key, "permissions"), sources)
	}
}

func (m *setRunAs) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Track the use of the legacy run_as mode.
	b.Telemetry.UseLegacyRunAs = new(b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.UseLegacyRunAs))

	// Track whether top level run_as is set.
	b.Telemetry.RunAsSet = new(b.Config.RunAs != nil)

	if diags := setRunAsForZeroOpsAgents(b); diags.HasError() {
		return diags
	}

	// Mutator is a no-op if run_as is not specified in the bundle
	if b.Config.RunAs == nil {
		return nil
	}

	// User has opted to use the legacy behavior of run_as with the
	// experimental.use_legacy_run_as flag.
	if b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.UseLegacyRunAs) {
		if b.Config.RunAs.GroupName != "" || slices.Contains(b.Config.RunAs.ForceSendFields, "GroupName") {
			return diag.Errorf("run_as.group_name is not supported with experimental.use_legacy_run_as; disable experimental.use_legacy_run_as to use a group identity")
		}
		setPipelineOwnersToRunAsIdentity(b)
		setRunAsForJobs(b)
		return diag.Diagnostics{
			{
				Severity:  diag.Warning,
				Summary:   "You are using the legacy mode of run_as. The support for this mode is experimental and might be removed in a future release of the CLI. In order to run the pipelines in your DABs project as the run_as user this mode changes the owners of the pipelines to the run_as identity, which requires the user deploying the bundle to be a workspace admin, and also a Metastore admin if the pipeline target is in UC.",
				Paths:     structpath.NewPathSlice("experimental", "use_legacy_run_as"),
				Locations: b.Config.GetLocations("experimental.use_legacy_run_as"),
			},
		}
	}

	// Assert the run_as configuration is valid in the context of the bundle
	diags := validateRunAs(b)
	if diags.HasError() {
		return diags
	}

	setRunAsForJobs(b)
	setRunAsForPipelines(b)
	setRunAsForAlerts(b)
	return nil
}
