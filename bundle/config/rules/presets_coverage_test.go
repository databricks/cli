package rules_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These run the presets over a bundle with every resource type, so that a new resource type
// gets a decision about the name prefix: no acceptance test covers all types.

// applyPresets runs the development defaults and the presets, in the order the initialize phase
// runs them.
func applyPresets(t *testing.T, b *bundle.Bundle) {
	t.Helper()
	require.NoError(t, rules.TargetMode(t.Context(), b).Error())
	require.NoError(t, rules.Presets(t.Context(), b).Error())
	require.NoError(t, rules.PresetTitles(t.Context(), b).Error())
}

func TestAllResourcesMocked(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	resources := reflect.ValueOf(b.Config.Resources)

	for i := range resources.NumField() {
		field := resources.Field(i)
		if field.Kind() == reflect.Map {
			assert.True(
				t,
				!field.IsNil() && field.Len() > 0,
				"the presets rules should support '%s' (please add it to presets.go and extend the test suite)",
				resources.Type().Field(i).Name,
			)
		}
	}
}

// TestAppropriateResourcesAreRenamed checks that every resource with a user-facing
// Name field is renamed by dev-mode / presets.name_prefix, except for an
// explicit carve-out list. The carve-out applies to resources whose Name is
// the API primary key / object id (not a display name) — prefixing those
// would change the resource's identity rather than its label.
func TestAppropriateResourcesAreRenamed(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)

	notRenamedFields := []reflect.Type{
		reflect.TypeFor[*resources.Catalog](),
		reflect.TypeFor[*resources.ExternalLocation](),
		reflect.TypeFor[*resources.Volume](),
		reflect.TypeFor[*resources.VectorSearchEndpoint](),
		reflect.TypeFor[*resources.VectorSearchIndex](),
	}

	// Resources whose Name is server-generated or otherwise not a user-facing
	// label, so the rename matrix doesn't apply. Reflection still finds a
	// Name field on these via embedded SDK types, hence the explicit skip.
	notUserNamed := []string{
		"Apps",
		"Features",
		"GenieAgents",
		"FeatureSpecs",
		"SecretScopes",
		"Secrets",
		"DatabaseInstances",
		"DatabaseCatalogs",
		"SyncedDatabaseTables",
		"PostgresProjects",
		"PostgresBranches",
		"PostgresEndpoints",
		"PostgresCatalogs",
		"PostgresDatabases",
		"PostgresSyncedTables",
		"ZeroOpsAgents",
	}

	applyPresets(t, b)

	resources := reflect.ValueOf(b.Config.Resources)
	for i := range resources.NumField() {
		field := resources.Field(i)
		if field.Kind() != reflect.Map {
			continue
		}
		resourceType := resources.Type().Field(i).Name
		if slices.Contains(notUserNamed, resourceType) {
			continue
		}
		for _, key := range field.MapKeys() {
			resource := field.MapIndex(key)
			nameField := resource.Elem().FieldByName("Name")
			if !nameField.IsValid() || nameField.Kind() != reflect.String {
				continue
			}

			if slices.Contains(notRenamedFields, resource.Type()) {
				assert.NotContains(t, nameField.String(), "dev", "process_target_mode should not rename '%s' in '%s'", key, resourceType)
			} else {
				assert.Contains(t, nameField.String(), "dev", "process_target_mode should rename '%s' in '%s'", key, resourceType)
			}
		}
	}
}
