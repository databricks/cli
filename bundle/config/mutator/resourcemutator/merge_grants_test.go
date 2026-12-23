package resourcemutator_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every resource type with a grants field must have its entries merged by principal: the
// direct engine sends one change per entry, so two entries for one principal each revoke
// the privileges of the other.
func TestMergeGrantsCoversEveryResourceTypeWithGrants(t *testing.T) {
	grantsType := reflect.TypeFor[[]catalog.PrivilegeAssignment]()
	resourcesValue := reflect.ValueOf(&config.Resources{}).Elem()
	fields := map[string]int{}

	for i := range resourcesValue.NumField() {
		field := resourcesValue.Type().Field(i)
		if field.Type.Kind() != reflect.Map {
			continue
		}
		resourceType := field.Type.Elem().Elem()
		grantsField, ok := resourceType.FieldByNameFunc(func(name string) bool {
			f, _ := resourceType.FieldByName(name)
			return strings.Split(f.Tag.Get("json"), ",")[0] == "grants"
		})
		if !ok {
			continue
		}
		// MergeGrants merges entries by principal; a grants field of another shape needs its own handling.
		require.Equal(t, grantsType, grantsField.Type, field.Name)

		resource := reflect.New(resourceType)
		resource.Elem().FieldByIndex(grantsField.Index).Set(reflect.ValueOf([]catalog.PrivilegeAssignment{
			{Principal: "users", Privileges: []catalog.Privilege{"SELECT"}},
			{Principal: "users", Privileges: []catalog.Privilege{"USE_SCHEMA", "SELECT"}},
		}))
		resources := reflect.MakeMap(field.Type)
		resources.SetMapIndex(reflect.ValueOf("foo"), resource)
		resourcesValue.Field(i).Set(resources)
		fields[strings.Split(field.Tag.Get("json"), ",")[0]] = i
	}
	require.Contains(t, fields, "model_services")

	b := &bundle.Bundle{Config: config.Root{Resources: resourcesValue.Interface().(config.Resources)}}
	diags := bundle.Apply(t.Context(), b, resourcemutator.MergeGrants())
	require.NoError(t, diags.Error())

	merged := reflect.ValueOf(b.Config.Resources)
	for name, i := range fields {
		resource := merged.Field(i).MapIndex(reflect.ValueOf("foo")).Elem()
		grants := resource.FieldByName("Grants").Interface().([]catalog.PrivilegeAssignment)
		assert.Equal(t, []catalog.PrivilegeAssignment{
			{Principal: "users", Privileges: []catalog.Privilege{"SELECT", "USE_SCHEMA"}},
		}, grants, name)
	}
}
