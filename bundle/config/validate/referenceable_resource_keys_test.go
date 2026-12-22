package validate

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReferenceableResourceKeys(t *testing.T) {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
resources:
  jobs:
    good:
      permissions:
        - level: CAN_VIEW
          group_name: users
    -bad:
      permissions:
        - level: CAN_VIEW
          group_name: users
    -plain:
      name: no permissions
    in-catalog_:
      name: uses ${resources.catalogs.cat_.name}
    escaped_:
      name: uses $${resources.schemas.sch_.name}
  cluster_policies:
    empty_:
      permissions: []
    none_:
      name: policy
  secret_scopes:
    scope_:
      name: scope
    empty-scope_:
      permissions: []
    acl-scope_:
      permissions:
        - level: READ
          group_name: users
  catalogs:
    cat_:
      name: cat
  schemas:
    sch_:
      name: sch
      catalog_name: main
      grants: []
    granted_:
      name: granted
      catalog_name: main
      grants:
        - principal: someone
          privileges: [USE_SCHEMA]
`))
	require.NoError(t, diags.Error())
	b := &bundle.Bundle{Config: *root}

	diags = bundle.Apply(t.Context(), b, ReferenceableResourceKeys())

	var got []string
	for _, d := range diags {
		require.Len(t, d.Paths, 1)
		require.Len(t, d.Locations, 1)
		assert.NotZero(t, d.Locations[0].Line)
		got = append(got, d.Paths[0].String()+": "+d.Summary)
	}
	assert.Equal(t, []string{
		// The reference written into another resource counts where it is escaped too.
		`resources.catalogs.cat_: resource key "cat_" cannot be referenced, so resources.jobs.in-catalog_ cannot be deployed`,
		// A list of permissions written without items is still planned.
		`resources.cluster_policies.empty_: resource key "empty_" cannot be referenced, so its permissions cannot be deployed`,
		`resources.jobs.-bad: resource key "-bad" cannot be referenced, so its permissions cannot be deployed`,
		// A list of grants written without items is not.
		`resources.schemas.granted_: resource key "granted_" cannot be referenced, so its grants cannot be deployed`,
		`resources.schemas.sch_: resource key "sch_" cannot be referenced, so resources.jobs.escaped_ cannot be deployed`,
		// A secret scope gets an ACL node only for permissions with items.
		`resources.secret_scopes.acl-scope_: resource key "acl-scope_" cannot be referenced, so its permissions cannot be deployed`,
	}, got)
}
