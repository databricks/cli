package resourcemutator

import (
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An app that waits for the permissions of the pipeline "load".
func appWaitingOnPermissions() *resources.App {
	app := &resources.App{}
	app.Name = "app"
	app.Lifecycle = &resources.LifecycleWithStarted{}
	app.Lifecycle.DependsOn = []resources.DependsOn{{Resource: "pipelines.load.permissions"}}
	return app
}

func TestCapturePipelineDependencies(t *testing.T) {
	grants := func(principal string) []catalog.PrivilegeAssignment {
		return []catalog.PrivilegeAssignment{{Principal: principal, Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable}}}
	}
	schema := func(grants []catalog.PrivilegeAssignment) *resources.Schema {
		return &resources.Schema{CatalogName: "main", Name: "src", Grants: grants}
	}
	// A pipeline that refers to the schema. A constructor, because the mutator writes to the
	// pipeline and a shared pointer would leak lifecycle.depends_on between cases.
	pipeline := func() *resources.Pipeline {
		return &resources.Pipeline{
			Catalog: "${resources.schemas.src.catalog_name}",
			Schema:  "${resources.schemas.src.name}",
		}
	}
	// A job with permissions, referred to by name.
	job := func(permissions []resources.JobPermission) *resources.Job {
		return &resources.Job{
			Name:        "job",
			Permissions: permissions,
		}
	}

	tests := []struct {
		name      string
		resources config.Resources
		expected  map[string][]resources.DependsOn
	}{
		{
			name: "pipeline that refers to a resource with grants depends on the grants",
			resources: config.Resources{
				Schemas:   map[string]*resources.Schema{"src": schema(grants("sp"))},
				Pipelines: map[string]*resources.Pipeline{"load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "empty grants and permissions add nothing",
			resources: config.Resources{
				Schemas:   map[string]*resources.Schema{"src": schema([]catalog.PrivilegeAssignment{})},
				Jobs:      map[string]*resources.Job{"job": job([]resources.JobPermission{})},
				Pipelines: map[string]*resources.Pipeline{"load": {CreatePipeline: pipelines.CreatePipeline{Name: "${resources.jobs.job.name}", Catalog: "${resources.schemas.src.catalog_name}", Schema: "${resources.schemas.src.name}"}}},
			},
			expected: map[string][]resources.DependsOn{},
		},
		{
			name: "null pipeline entry does not panic and other pipelines are still processed",
			resources: config.Resources{
				Schemas:   map[string]*resources.Schema{"src": schema(grants("sp"))},
				Pipelines: map[string]*resources.Pipeline{"empty": nil, "load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "pipeline whose key does not parse as a path is skipped and other pipelines are still processed",
			resources: config.Resources{
				Schemas:   map[string]*resources.Schema{"src": schema(grants("sp"))},
				Pipelines: map[string]*resources.Pipeline{"p[x]": pipeline(), "load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "pipeline waits for the grants of the schema and of its catalog",
			resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{"main": {CreateCatalog: catalog.CreateCatalog{Name: "main"}, Grants: grants("sp")}},
				Schemas: map[string]*resources.Schema{"src": {
					CreateSchema: catalog.CreateSchema{CatalogName: "${resources.catalogs.main.name}", Name: "src"},
					Grants:       grants("sp"),
				}},
				Pipelines: map[string]*resources.Pipeline{"load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}, {Resource: "catalogs.main.grants"}},
			},
		},
		{
			name: "schema whose comment refers to another schema does not bring in that schema's grants",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{
					"src":   {CatalogName: "main", Name: "src", Comment: "copy of ${resources.schemas.audit.name}", Grants: grants("sp")},
					"audit": {CatalogName: "main", Name: "audit", Grants: grants("sp")},
				},
				Pipelines: map[string]*resources.Pipeline{"load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}},
			},
		},
		{
			// A property key with a space is not a parent field, so the reference under it is not a parent
			// reference and the pipeline still waits for the schema's grants.
			name: "schema with a property key that contains a space and refers to a job",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{"src": {
					CreateSchema: catalog.CreateSchema{
						CatalogName: "main",
						Name:        "src",
						Properties:  map[string]string{"owner name": "${resources.jobs.job.name}"},
					},
					Grants: grants("sp"),
				}},
				Jobs:      map[string]*resources.Job{"job": job(nil)},
				Pipelines: map[string]*resources.Pipeline{"load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "pipeline that refers to a volume waits for the grants of the volume, its schema and its catalog",
			resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{"main": {CreateCatalog: catalog.CreateCatalog{Name: "main"}, Grants: grants("sp")}},
				Schemas: map[string]*resources.Schema{"src": {
					CreateSchema: catalog.CreateSchema{CatalogName: "${resources.catalogs.main.name}", Name: "src"},
					Grants:       grants("sp"),
				}},
				Volumes: map[string]*resources.Volume{"raw": {
					CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{
						CatalogName: "${resources.catalogs.main.name}",
						SchemaName:  "${resources.schemas.src.name}",
						Name:        "raw",
					},
					Grants: grants("sp"),
				}},
				Pipelines: map[string]*resources.Pipeline{"load": {
					CreatePipeline: pipelines.CreatePipeline{Catalog: "${resources.volumes.raw.catalog_name}", Schema: "${resources.volumes.raw.schema_name}"},
				}},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "volumes.raw.grants"}, {Resource: "catalogs.main.grants"}, {Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "non-pipeline resource that refers to a resource with grants gets nothing",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{"src": schema(grants("sp"))},
				Jobs:    map[string]*resources.Job{"job": {JobSettings: jobs.JobSettings{Name: "${resources.schemas.src.name}"}}},
			},
			expected: map[string][]resources.DependsOn{},
		},
		{
			name: "grants that refer to an app that does not refer to the pipeline are added",
			resources: config.Resources{
				Schemas:   map[string]*resources.Schema{"src": schema(grants("${resources.apps.app.service_principal_client_id}"))},
				Apps:      map[string]*resources.App{"app": {Name: "app", Description: "${resources.schemas.src.name}"}},
				Pipelines: map[string]*resources.Pipeline{"load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "grants that depend on an app that refers to the pipeline are skipped",
			resources: config.Resources{
				Schemas:   map[string]*resources.Schema{"src": schema(grants("${resources.apps.app.service_principal_client_id}"))},
				Apps:      map[string]*resources.App{"app": {Name: "app", Description: "${resources.pipelines.load.name}"}},
				Pipelines: map[string]*resources.Pipeline{"load": pipeline()},
			},
			expected: map[string][]resources.DependsOn{},
		},
		{
			name: "lifecycle.depends_on on a pipeline implies the grants of the resource",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{"src": schema(grants("sp"))},
				Pipelines: map[string]*resources.Pipeline{"load": {
					BaseResource:   resources.BaseResource{Lifecycle: resources.Lifecycle{DependsOn: []resources.DependsOn{{Resource: "schemas.src"}}}},
					CreatePipeline: pipeline().CreatePipeline,
				}},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src"}, {Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "grants already in lifecycle.depends_on",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{"src": schema(grants("sp"))},
				Pipelines: map[string]*resources.Pipeline{"load": {
					BaseResource:   resources.BaseResource{Lifecycle: resources.Lifecycle{DependsOn: []resources.DependsOn{{Resource: "schemas.src.grants"}}}},
					CreatePipeline: pipeline().CreatePipeline,
				}},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.src.grants"}},
			},
		},
		{
			name: "lifecycle.depends_on on a resource whose key does not parse as a path adds nothing",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{"s[x]": schema(grants("sp"))},
				Pipelines: map[string]*resources.Pipeline{"load": {
					BaseResource: resources.BaseResource{Lifecycle: resources.Lifecycle{DependsOn: []resources.DependsOn{{Resource: "schemas.s[x]"}}}},
				}},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "schemas.s[x]"}},
			},
		},
		{
			name: "pipeline depends on the permissions of a resource it refers to",
			resources: config.Resources{
				Jobs: map[string]*resources.Job{"job": job([]resources.JobPermission{{Level: "CAN_VIEW", GroupName: "users"}})},
				Pipelines: map[string]*resources.Pipeline{"load": {
					CreatePipeline: pipelines.CreatePipeline{Name: "${resources.jobs.job.name}"},
				}},
			},
			expected: map[string][]resources.DependsOn{
				"pipelines.load": {{Resource: "jobs.job.permissions"}},
			},
		},
		{
			name: "non-pipeline resource that refers to a resource with permissions gets nothing",
			resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job":    job([]resources.JobPermission{{Level: "CAN_VIEW", GroupName: "users"}}),
					"reader": {JobSettings: jobs.JobSettings{Name: "${resources.jobs.job.name}"}},
				},
			},
			expected: map[string][]resources.DependsOn{},
		},
		{
			name: "volume whose comment refers back to the pipeline is not a wait for the pipeline",
			resources: config.Resources{
				Volumes: map[string]*resources.Volume{"v": {
					CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{Name: "v", Comment: "${resources.pipelines.load.name}"},
					Grants:                     grants("sp"),
				}},
				Pipelines: map[string]*resources.Pipeline{"load": {
					CreatePipeline: pipelines.CreatePipeline{Configuration: map[string]string{"landing": "${resources.volumes.v.volume_path}"}},
				}},
			},
			expected: map[string][]resources.DependsOn{},
		},
		{
			name: "grants that depend on an app which waits for the permissions of the referring pipeline are skipped",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{"src": schema(grants("${resources.apps.app.service_principal_client_id}"))},
				Apps:    map[string]*resources.App{"app": appWaitingOnPermissions()},
				Pipelines: map[string]*resources.Pipeline{"load": {
					CreatePipeline: pipeline().CreatePipeline,
					Permissions:    []resources.PipelinePermission{{Level: "CAN_VIEW", GroupName: "users"}},
				}},
			},
			expected: map[string][]resources.DependsOn{
				"apps.app": {{Resource: "pipelines.load.permissions"}},
			},
		},
		{
			name: "permissions that depend on the referring pipeline are skipped",
			resources: config.Resources{
				Jobs: map[string]*resources.Job{"job": job([]resources.JobPermission{{Level: "CAN_VIEW", UserName: "${resources.pipelines.load.name}"}})},
				Pipelines: map[string]*resources.Pipeline{"load": {
					CreatePipeline: pipelines.CreatePipeline{Name: "${resources.jobs.job.name}"},
				}},
			},
			expected: map[string][]resources.DependsOn{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{Config: config.Root{Resources: tc.resources}}

			// Applying the mutator a second time is an idempotence check: it must not duplicate entries.
			for range 2 {
				diags := bundle.Apply(t.Context(), b, CapturePipelineDependencies())
				require.NoError(t, diags.Error())

				actual := make(map[string][]resources.DependsOn)
				for _, group := range b.Config.Resources.AllResources() {
					for key, resource := range group.Resources {
						if reflect.ValueOf(resource).IsNil() {
							continue
						}
						if deps := resource.GetLifecycle().GetDependsOn(); len(deps) > 0 {
							actual[group.Description.PluralName+"."+key] = deps
						}
					}
				}
				assert.Equal(t, tc.expected, actual)
			}
		})
	}
}

// A schema whose catalog refers to itself, or to another schema's catalog that refers back, must not
// send the walk over its catalogs and schemas into a loop.
func TestCapturePipelineDependenciesCyclicSchemas(t *testing.T) {
	grants := func() []catalog.PrivilegeAssignment {
		return []catalog.PrivilegeAssignment{{Principal: "sp", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}}}
	}
	schema := func(name, catalogName string) *resources.Schema {
		return &resources.Schema{CatalogName: catalogName, Name: name, Grants: grants()}
	}
	load := func() *resources.Pipeline {
		return &resources.Pipeline{Catalog: "main", Schema: "${resources.schemas.src.name}"}
	}

	tests := []struct {
		name      string
		resources config.Resources
		expected  []string
	}{
		{
			name: "schema whose catalog refers to itself",
			resources: config.Resources{
				Schemas:   map[string]*resources.Schema{"src": schema("src", "${resources.schemas.src.catalog_name}")},
				Pipelines: map[string]*resources.Pipeline{"load": load()},
			},
			expected: []string{"schemas.src.grants"},
		},
		{
			name: "two schemas whose catalogs refer to each other",
			resources: config.Resources{
				Schemas: map[string]*resources.Schema{
					"src":   schema("src", "${resources.schemas.other.catalog_name}"),
					"other": schema("other", "${resources.schemas.src.catalog_name}"),
				},
				Pipelines: map[string]*resources.Pipeline{"load": load()},
			},
			expected: []string{"schemas.other.grants", "schemas.src.grants"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{Config: config.Root{Resources: tc.resources}}

			// Applying the mutator again must not duplicate entries.
			for range 2 {
				diags := bundle.Apply(t.Context(), b, CapturePipelineDependencies())
				require.NoError(t, diags.Error())

				var actual []string
				for _, d := range b.Config.Resources.Pipelines["load"].Lifecycle.DependsOn {
					actual = append(actual, d.Resource)
				}
				slices.Sort(actual)
				assert.Equal(t, tc.expected, actual)
			}
		})
	}
}
