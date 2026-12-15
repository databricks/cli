package dresources

import (
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/stretchr/testify/require"
)

// knownMissingInRemoteType lists fields that exist in StateType but not in RemoteType.
// These are known issues that should be fixed. If a field listed here is found in RemoteType,
// the test fails to ensure the entry is removed from this map.
var knownMissingInRemoteType = map[string][]string{
	"apps": {
		// The Apps API can't return the thumbnail image, only its thumbnail_url.
		"thumbnail",
		// Local-only digest of the app's source files.
		"source_code_digest",
	},
	"external_locations": {
		"skip_validation",
	},
	"metric_views": {
		// DESCRIBE TABLE EXTENDED does not return the name or warehouse_id.
		// DoReadWithState finds the view by its ID on warehouse_id (see metric_views.yml).
		"catalog_name",
		"schema_name",
		"name",
		"warehouse_id",
	},
	"model_serving_endpoints": {
		"rate_limits",
	},
	"pipelines": {
		// Note that this is a deliberate omission: cascade_on_destroy is a client-side-only field.
		// It has no remote counterpart, so it is never expected in RemoteType.
		"cascade_on_destroy",
	},
	"quality_monitors": {
		"skip_builtin_dashboard",
		"warehouse_id",
	},
	"views": {
		// DESCRIBE TABLE EXTENDED does not return the name or warehouse_id.
		// DoReadWithState finds the view by its ID on warehouse_id (see views.yml).
		"catalog_name",
		"schema_name",
		"name",
		"warehouse_id",
	},
	"secret_scopes": {
		"initial_manage_principal",
	},
	"postgres_branches": {
		"replace_existing",
		"purge_on_delete",
	},
	"postgres_databases": {
		"replace_existing",
	},
	"postgres_endpoints": {
		"replace_existing",
	},
	"postgres_roles": {
		"replace_existing",
	},
	"postgres_projects": {
		"purge_on_delete",
	},
	"vector_search_endpoints": {
		"usage_policy_id",
	},
	"internal_immutable_snapshots": {
		"bundle_id",
		"acl",
		"can_manage",
		"zip_path",
	},
	"job_runs": {
		// Local-only trigger fingerprints under lifecycle.
		"lifecycle",
	},
}

// commonMissingInStateType lists fields that are commonly missing across all resource types.
// These are bundle-specific fields that exist in InputType but not in StateType.
var commonMissingInStateType = []string{
	"grants",
	"lifecycle",
	"permissions",
}

// knownMissingInStateType lists resource-specific fields that exist in InputType but not in StateType.
// Fields in commonMissingInStateType are automatically included for all types.
// Note: Fields with bundle:"internal" or bundle:"readonly" tags are automatically skipped.
var knownMissingInStateType = map[string][]string{
	"alerts": {
		"file_path",
	},
	"apps": {
		"lifecycle.prevent_destroy",
		"lifecycle.depends_on",
		// The image read from thumbnail_path is kept in state as thumbnail.
		"thumbnail_path",
	},
	"clusters": {
		"lifecycle.prevent_destroy",
		"lifecycle.depends_on",
	},
	"sql_warehouses": {
		"lifecycle.prevent_destroy",
		"lifecycle.depends_on",
	},
	"job_runs": {
		// State stores trigger fingerprints, not the config trigger list / prevent_destroy.
		"lifecycle.prevent_destroy",
		"lifecycle.depends_on",
		"lifecycle.triggers",
	},
	"dashboards": {
		"file_path",
	},
	"genie_spaces": {
		"file_path",
	},
	"metric_views": {
		"file_path",
	},
	"views": {
		"file_path",
	},
	"secret_scopes": {
		"backend_type",
		"keyvault_metadata",
		"name",
	},
	"internal_immutable_snapshots": {
		// RemoteRoot is only the input used to compose FullPath; the state persists
		// the composed FullPath (and RelativePath), so it isn't kept in state.
		"remote_root",
	},
}

// TestInputSubset validates that all fields in InputType exist in StateType.
//
// This is important because the "changes" block in JSON plan contains paths that work on StateType.
// If that does not align with config, we cannot use the path to relate changes back to input config.
//
// We also resolve pre-deploy references against state, not input.
func TestInputSubset(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)

		t.Run(resourceType, func(t *testing.T) {
			inputType := adapter.InputConfigType()
			stateType := adapter.StateType()

			// Validate that all fields in InputType exist in StateType
			var missingFields []string
			err := structwalk.WalkType(inputType, func(path *structpath.PatternNode, typ reflect.Type, field *reflect.StructField) bool {
				if path.IsRoot() {
					return true
				}
				// Skip fields marked as internal or readonly in bundle tags
				if field != nil {
					btag := structtag.BundleTag(field.Tag.Get("bundle"))
					if btag.Internal() || btag.ReadOnly() {
						return false // don't recurse into internal/readonly fields
					}
				}
				if structaccess.ValidatePattern(stateType, path) != nil {
					missingFields = append(missingFields, path.String())
					return false // don't recurse into missing field
				}
				return true
			})
			require.NoError(t, err)

			known := append(commonMissingInStateType, knownMissingInStateType[resourceType]...)

			// Check that resource-specific known missing fields are actually missing
			for _, f := range knownMissingInStateType[resourceType] {
				if !slices.Contains(missingFields, f) {
					t.Errorf("field %q is listed in knownMissingInStateType but exists in StateType; remove it from the list", f)
				}
			}

			// Filter out known missing fields
			var unexpectedMissing []string
			for _, f := range missingFields {
				if !slices.Contains(known, f) {
					unexpectedMissing = append(unexpectedMissing, f)
				}
			}

			if len(unexpectedMissing) > 0 {
				t.Errorf("fields in InputType not found in StateType: %v", unexpectedMissing)
			}
		})
	}
}

// TestRemoteSuperset validates that all fields in StateType exist in RemoteType.
//
// This is important because:
// 1. The JSON plan contains paths that work on StateType.
// 2. We include the raw (not remapped) remote value in the "remote_state" field.
// 3. To find a remote value corresponding to a given change, paths must work on RemoteType as well.
//
// Why not include result of RemapState(RemoteType) as remote_state? Because remote_state is also used
// to resolve remote references, which may have more fields than state by design. It's useful
// for debugging to see those values in the detailed plan.
func TestRemoteSuperset(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)

		t.Run(resourceType, func(t *testing.T) {
			stateType := adapter.StateType()
			remoteType := adapter.RemoteType()

			// Validate that all fields in StateType exist in RemoteType
			var missingFields []string
			err := structwalk.WalkType(stateType, func(path *structpath.PatternNode, typ reflect.Type, field *reflect.StructField) bool {
				if path.IsRoot() {
					return true
				}
				if structaccess.ValidatePattern(remoteType, path) != nil {
					missingFields = append(missingFields, path.String())
					return false // don't recurse into missing field
				}
				return true
			})
			require.NoError(t, err)

			known := knownMissingInRemoteType[resourceType]

			// Check that known missing fields are actually missing
			for _, f := range known {
				if !slices.Contains(missingFields, f) {
					t.Errorf("field %q is listed in knownMissingInRemoteType but exists in RemoteType; remove it from the list", f)
				}
			}

			// Filter out known missing fields
			var unexpectedMissing []string
			for _, f := range missingFields {
				if !slices.Contains(known, f) {
					unexpectedMissing = append(unexpectedMissing, f)
				}
			}

			if len(unexpectedMissing) > 0 {
				t.Errorf("fields in StateType not found in RemoteType: %v", unexpectedMissing)
			}
		})
	}
}
