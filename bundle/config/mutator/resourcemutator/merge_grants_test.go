package resourcemutator_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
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
		name    string
		grants  string
		other   string
		want    any
		warning string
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
			warning: "resources.model_services.s.grants: the entries for editors cannot be merged, so each is sent as its own change; write one entry per principal",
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
			warning: "resources.model_services.s.grants: the entries for editors cannot be merged, so each is sent as its own change; write one entry per principal",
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
			name: "a list referenced as a whole is merged",
			grants: `
        - principal: editors
          privileges: [SELECT]
        - principal: editors
          privileges: [USE_SCHEMA]`,
			other: `
  mcp_services:
    m:
      mcp_service_id: m
      grants: ${resources.model_services.s.grants}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT", "USE_SCHEMA"}},
			},
		},
		{
			name: "an entry that holds a reference is deduplicated",
			grants: `
        - principal: editors
          privileges:
            - SELECT
            - SELECT
            - ${resources.schemas.s.grants[0].privileges[0]}
            - ${resources.schemas.s.grants[0].privileges[0]}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT", "${resources.schemas.s.grants[0].privileges[0]}"}},
			},
		},
		{
			name: "a list with a referenced entry keeps its entries",
			grants: `
        - principal: editors
          privileges: [SELECT]
        - principal: editors
          privileges: [USE_SCHEMA]`,
			other: `
  mcp_services:
    m:
      mcp_service_id: m
      grants:
        - ${resources.model_services.s.grants[1]}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT"}},
				map[string]any{"principal": "editors", "privileges": []any{"USE_SCHEMA"}},
			},
			warning: "resources.model_services.s.grants: the entries for editors cannot be merged, so each is sent as its own change; write one entry per principal",
		},
		{
			name: "a list that a reference points into keeps its entries",
			grants: `
        - principal: editors
          privileges: [SELECT, SELECT]
        - principal: editors
          privileges: [USE_SCHEMA]`,
			other: `
  jobs:
    j:
      name: ${resources.model_services.s.grants[1].principal}`,
			want: []any{
				map[string]any{"principal": "editors", "privileges": []any{"SELECT"}},
				map[string]any{"principal": "editors", "privileges": []any{"USE_SCHEMA"}},
			},
			warning: "resources.model_services.s.grants: the entries for editors cannot be merged, so each is sent as its own change; write one entry per principal",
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
			var warnings []string
			for _, d := range diags {
				warnings = append(warnings, d.Summary)
			}
			if tc.warning == "" {
				assert.Empty(t, warnings)
			} else {
				assert.Equal(t, []string{tc.warning}, warnings)
			}

			grants, err := dyn.Get(b.Config.Value(), "resources.model_services.s.grants")
			require.NoError(t, err)
			assert.Equal(t, tc.want, grants.AsAny())
		})
	}
}

// The configuration comes from typed structs, so resources of one type are visited in
// Go map order; the warnings must not depend on it.
func TestMergeGrantsWarningsAreSortedByPath(t *testing.T) {
	keys := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	schemas := map[string]*resources.Schema{}
	var want []string
	for _, key := range keys {
		schemas[key] = &resources.Schema{
			CatalogName: "main", Name: key,
			Grants: []catalog.PrivilegeAssignment{
				{Principal: "editors", Privileges: []catalog.Privilege{"SELECT"}},
				{Principal: "editors", Privileges: []catalog.Privilege{"${resources.schemas.a.grants[0].privileges[0]}"}},
			},
		}
		want = append(want, "resources.schemas."+key+".grants: the entries for editors cannot be merged, so each is sent as its own change; write one entry per principal")
	}
	b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{Schemas: schemas}}}

	diags := bundle.Apply(t.Context(), b, resourcemutator.MergeGrants())
	require.NoError(t, diags.Error())

	var got []string
	for _, d := range diags {
		got = append(got, d.Summary)
	}
	assert.Equal(t, want, got)
}
