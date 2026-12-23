package resourcemutator_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/dyn"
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

// MergeGrants runs after ${var...} references resolve and before ${resources...} ones do.
func TestMergeGrantsReferences(t *testing.T) {
	tests := []struct {
		name   string
		grants string
		other  string
		want   any
	}{
		{
			name: "literal entries are merged",
			grants: `
        - principal: editors
          privileges: [SELECT, SELECT]
        - principal: editors
          privileges: [USE_SCHEMA]`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT", "USE_SCHEMA"}},
			},
		},
		{
			name:   "whole list is a reference",
			grants: ` ${resources.schemas.s.grants}`,
			want:   "${resources.schemas.s.grants}",
		},
		{
			name: "privileges are a reference and a literal",
			grants: `
        - principal: editors
          privileges: [SELECT]
        - principal: editors
          privileges: ${resources.schemas.s.grants[0].privileges}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT"}},
				map[string]any{"principal": "editors", "privileges": "${resources.schemas.s.grants[0].privileges}"},
			},
		},
		{
			name: "privileges are two references",
			grants: `
        - principal: editors
          privileges: ${resources.schemas.s.grants[0].privileges}
        - principal: editors
          privileges: ${resources.schemas.s.grants[1].privileges}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": "${resources.schemas.s.grants[0].privileges}"},
				map[string]any{"principal": "editors", "privileges": "${resources.schemas.s.grants[1].privileges}"},
			},
		},
		{
			name: "a privilege is a reference",
			grants: `
        - principal: editors
          privileges: [SELECT]
        - principal: editors
          privileges:
            - ${resources.schemas.s.grants[0].privileges[0]}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT"}},
				map[string]any{"principal": "editors", "privileges": []any{"${resources.schemas.s.grants[0].privileges[0]}"}},
			},
		},
		{
			name: "literal entries are merged next to a referenced one",
			grants: `
        - principal: editors
          privileges: [SELECT]
        - principal: viewers
          privileges: ${resources.schemas.s.grants[0].privileges}
        - principal: editors
          privileges: [USE_SCHEMA, SELECT]`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT", "USE_SCHEMA"}},
				map[string]any{"principal": "viewers", "privileges": "${resources.schemas.s.grants[0].privileges}"},
			},
		},
		{
			name: "entries with the same principal reference are merged",
			grants: `
        - principal: ${resources.apps.a.service_principal_client_id}
          privileges: [SELECT]
        - principal: ${resources.apps.a.service_principal_client_id}
          privileges: [USE_SCHEMA]`,
			want: []any{
				map[string]any{"principal": "${resources.apps.a.service_principal_client_id}", "privileges": []any{"SELECT", "USE_SCHEMA"}},
			},
		},
		{
			name: "an entry is referenced by index",
			grants: `
        - principal: editors
          privileges: [SELECT]
        - principal: editors
          privileges: [USE_SCHEMA]
        - principal: viewers
          privileges: [SELECT]`,
			other: `
  jobs:
    j:
      name: ${resources.model_services.s.grants[2].principal}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT"}},
				map[string]any{"principal": "editors", "privileges": []any{"USE_SCHEMA"}},
				map[string]any{"principal": "viewers", "privileges": []any{"SELECT"}},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, diags := config.LoadFromBytes("databricks.yml", []byte(`resources:
  model_services:
    s:
      model_service_id: s
      grants:`+tc.grants+tc.other+"\n"))
			require.NoError(t, diags.Error())
			b := &bundle.Bundle{Config: *root}

			diags = bundle.Apply(t.Context(), b, resourcemutator.MergeGrants())
			require.NoError(t, diags.Error())

			grants, err := dyn.Get(b.Config.Value(), "resources.model_services.s.grants")
			require.NoError(t, err)
			assert.Equal(t, tc.want, grants.AsAny())
		})
	}
}
