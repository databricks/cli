package generate

import (
	"slices"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
)

func generationState(state, remote any) any {
	switch remote := remote.(type) {
	case *compute.Policy:
		if remote.PolicyFamilyId == "" {
			return state
		}
		result := *state.(*compute.CreatePolicy)
		result.Definition = ""
		result.ForceSendFields = slices.DeleteFunc(slices.Clone(result.ForceSendFields), func(field string) bool {
			return field == "Definition"
		})
		return &result
	case *database.DatabaseInstance:
		result := *remote
		result.EnablePgNativeLogin = remote.EffectiveEnablePgNativeLogin
		result.EnableReadableSecondaries = remote.EffectiveEnableReadableSecondaries
		result.NodeCount = remote.EffectiveNodeCount
		result.RetentionWindowInDays = remote.EffectiveRetentionWindowInDays
		result.Stopped = remote.EffectiveStopped
		result.ForceSendFields = slices.Concat(remote.ForceSendFields, []string{"EnablePgNativeLogin", "EnableReadableSecondaries", "Stopped"})
		if remote.ParentInstanceRef == nil {
			result.CustomTags = remote.EffectiveCustomTags
			result.UsagePolicyId = remote.EffectiveUsagePolicyId
		} else {
			parent := *remote.ParentInstanceRef
			parent.Lsn = parent.EffectiveLsn
			result.ParentInstanceRef = &parent
			result.CustomTags = nil
			result.UsagePolicyId = ""
		}
		return &result
	case *database.SyncedDatabaseTable:
		result := *remote
		result.DatabaseInstanceName = remote.EffectiveDatabaseInstanceName
		result.LogicalDatabaseName = remote.EffectiveLogicalDatabaseName
		return &result
	case *dataquality.Monitor:
		result := *remote
		if remote.DataProfilingConfig != nil {
			profiling := *remote.DataProfilingConfig
			profiling.WarehouseId = profiling.EffectiveWarehouseId
			result.DataProfilingConfig = &profiling
		}
		return &result
	case *dresources.PostgresCatalogRemote:
		result := *state.(*resources.PostgresCatalogConfig)
		if remote.Status != nil {
			result.Branch = remote.Status.Branch
			result.PostgresDatabase = remote.Status.PostgresDatabase
		}
		return &result
	case *dresources.PostgresRoleRemote:
		result := *state.(*dresources.PostgresRoleState)
		if remote.Status != nil {
			result.Attributes = remote.Status.Attributes
			result.AuthMethod = remote.Status.AuthMethod
			result.IdentityType = remote.Status.IdentityType
			result.MembershipRoles = remote.Status.MembershipRoles
			result.PostgresRole = remote.Status.PostgresRole
		}
		return &result
	default:
		return state
	}
}
